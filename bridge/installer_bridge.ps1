# Mole Desktop - Installer JSON Bridge
# Scans Downloads for old verified .msi installers and recycles selected files.

#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [ValidateSet("scan", "remove")]
    [string]$Action,

    [string]$PathsFile = "",
    [switch]$DryRun,
    [string]$CancelFile = "",
    [string]$EngineDir = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$env:MOLE_LIBRARY_MODE = "1"

$script:BridgeAction = $Action
$script:BridgePathsFile = $PathsFile
$script:BridgeDryRun = [bool]$DryRun
$script:BridgeCancelFile = $CancelFile
$script:BridgeEngineDirHint = $EngineDir
$script:BridgeRoot = $PSScriptRoot

function Resolve-MoleEngineDir {
    param([string]$Hint, [string]$BridgeDir)

    $candidates = New-Object System.Collections.Generic.List[string]
    if (-not [string]::IsNullOrWhiteSpace($Hint)) {
        $candidates.Add($Hint)
        $candidates.Add((Join-Path $Hint "upstream\mole-windows"))
    }
    if (-not [string]::IsNullOrWhiteSpace($BridgeDir)) {
        $parent = Split-Path -Parent $BridgeDir
        if ($parent) {
            $candidates.Add($parent)
            $candidates.Add((Join-Path $parent "upstream\mole-windows"))
            $grandParent = Split-Path -Parent $parent
            if ($grandParent) {
                $candidates.Add((Join-Path $grandParent "upstream\mole-windows"))
            }
        }
    }
    foreach ($dir in $candidates) {
        if ([string]::IsNullOrWhiteSpace($dir)) { continue }
        if ((Test-Path -LiteralPath (Join-Path $dir "lib\core\base.ps1")) -and
            (Test-Path -LiteralPath (Join-Path $dir "bin\installer.ps1"))) {
            return ([IO.Path]::GetFullPath($dir))
        }
    }
    throw "Could not locate Mole engine directory."
}

function ConvertTo-MoleSafeJson {
    param([Parameter(Mandatory)]$Value, [int]$Depth = 10)
    $json = ConvertTo-Json -InputObject $Value -Depth $Depth -Compress
    return [regex]::Replace($json, '[^\x00-\x7F]', { param($m) '\u{0:x4}' -f [int][char]$m.Value })
}

function Write-BridgeEvent {
    param(
        [string]$Type,
        [string]$Message = "",
        $Data = $null
    )
    $payload = [ordered]@{
        type      = $Type
        message   = $Message
        timestamp = (Get-Date).ToUniversalTime().ToString("o")
    }
    if ($null -ne $Data) {
        $payload["data"] = $Data
    }
    [Console]::Out.WriteLine("@@MOLE_EVENT@@" + (ConvertTo-MoleSafeJson -Value $payload))
}

function Write-BridgeResult {
    param([Parameter(Mandatory)]$Result)
    [Console]::Out.WriteLine("@@MOLE_RESULT@@" + (ConvertTo-MoleSafeJson -Value $Result))
}

function Test-BridgeCancelled {
    param([string]$Path)
    if ([string]::IsNullOrWhiteSpace($Path)) { return $false }
    return (Test-Path -LiteralPath $Path)
}

$resolvedEngine = Resolve-MoleEngineDir -Hint $script:BridgeEngineDirHint -BridgeDir $script:BridgeRoot
. "$resolvedEngine\bin\installer.ps1"

$env:MOLE_DRY_RUN = if ($script:BridgeDryRun) { "1" } else { "0" }
Set-DryRunMode -Enabled $script:BridgeDryRun

$downloadsDir = Get-InstallerDownloadsFolder

if ($script:BridgeAction -eq "scan") {
    Write-BridgeEvent -Type "scan_start" -Message "Scanning Downloads for old installers"
    $found = Find-DownloadedInstallers -Downloads $downloadsDir
    $nowUtc = [datetime]::UtcNow
    $itemDtos = New-Object System.Collections.Generic.List[object]
    [int64]$totalBytes = 0

    foreach ($item in @($found.Items)) {
        if ($null -eq $item) { continue }
        $arrival = if ($item.CreationUtc -gt $item.WriteUtc) { $item.CreationUtc } else { $item.WriteUtc }
        $ageDays = [int][Math]::Floor(($nowUtc - $arrival).TotalDays)
        if ($ageDays -lt 0) { $ageDays = 0 }
        $totalBytes += [int64]$item.Size
        $itemDtos.Add([ordered]@{
            path        = [string]$item.Path
            name        = [string]$item.Name
            size_bytes  = [int64]$item.Size
            size_human  = [string]$item.SizeHuman
            age_days    = $ageDays
            arrival_utc = $arrival.ToString("o")
        })
    }

    Write-BridgeEvent -Type "scan_done" -Message "Found $($itemDtos.Count) old installer(s)" -Data ([ordered]@{
        count      = $itemDtos.Count
        held_count = [int]$found.Held
    })
    Write-BridgeResult -Result ([ordered]@{
        downloads_dir = $(if ($downloadsDir) { [string]$downloadsDir } else { "" })
        held_count    = [int]$found.Held
        count         = $itemDtos.Count
        total_bytes   = $totalBytes
        total_human   = (Format-ByteSize -Bytes $totalBytes)
        items         = @($itemDtos.ToArray())
    })
    exit 0
}

# -Action remove
if ([string]::IsNullOrWhiteSpace($script:BridgePathsFile) -or -not (Test-Path -LiteralPath $script:BridgePathsFile)) {
    throw "PathsFile is required for remove action."
}

$rawPathsJson = [System.IO.File]::ReadAllText($script:BridgePathsFile, [System.Text.Encoding]::UTF8)
$parsedPaths = ConvertFrom-Json -InputObject $rawPathsJson
$targetPaths = New-Object System.Collections.Generic.List[string]
if ($parsedPaths -is [System.Array]) {
    foreach ($p in $parsedPaths) {
        $ps = [string]$p
        if (-not [string]::IsNullOrWhiteSpace($ps)) { $targetPaths.Add($ps.Trim()) }
    }
}
elseif ($null -ne $parsedPaths -and $parsedPaths.PSObject.Properties["paths"]) {
    foreach ($p in @($parsedPaths.paths)) {
        $ps = [string]$p
        if (-not [string]::IsNullOrWhiteSpace($ps)) { $targetPaths.Add($ps.Trim()) }
    }
}

$found = Find-DownloadedInstallers -Downloads $downloadsDir
$byPath = @{}
foreach ($item in @($found.Items)) {
    if ($null -eq $item) { continue }
    $norm = [IO.Path]::GetFullPath($item.Path).ToLowerInvariant()
    $byPath[$norm] = $item
}

$results = New-Object System.Collections.Generic.List[object]
$script:InstallerBytesRecycled = 0
$script:InstallerItemsRecycled = 0
$script:InstallerItemsHeld = 0
$script:InstallerItemsKept = 0
$cancelled = $false

for ($idx = 0; $idx -lt $targetPaths.Count; $idx++) {
    $rawPath = $targetPaths[$idx]

    if (Test-BridgeCancelled -Path $script:BridgeCancelFile) {
        $cancelled = $true
        Write-BridgeEvent -Type "cancelled" -Message "Cancelled before $rawPath" -Data ([ordered]@{ path = $rawPath })
        for ($j = $idx; $j -lt $targetPaths.Count; $j++) {
            $remPath = $targetPaths[$j]
            $results.Add([ordered]@{
                path   = $remPath
                name   = (Split-Path -Leaf $remPath)
                status = "cancelled_remaining"
                bytes  = [int64]0
                detail = "Skipped due to user cancellation"
            })
        }
        break
    }

    $normPath = ""
    try { $normPath = [IO.Path]::GetFullPath($rawPath).ToLowerInvariant() } catch { $normPath = $rawPath.ToLowerInvariant() }

    if (-not $byPath.ContainsKey($normPath)) {
        $script:InstallerItemsKept++
        $status = if (Test-Path -LiteralPath $rawPath) { "not_eligible" } else { "not_found" }
        $detail = if ($status -eq "not_found") { "Installer file no longer exists" } else { "File is not an eligible >=14-day-old Downloads .msi or is currently held" }
        $itemRes = [ordered]@{
            path   = $rawPath
            name   = (Split-Path -Leaf $rawPath)
            status = $status
            bytes  = [int64]0
            detail = $detail
        }
        $results.Add($itemRes)
        Write-BridgeEvent -Type "item_done" -Message "$rawPath ($status)" -Data $itemRes
        continue
    }

    $item = $byPath[$normPath]
    Write-BridgeEvent -Type "item_start" -Message "Recycling $($item.Name)" -Data ([ordered]@{
        path  = $item.Path
        name  = $item.Name
        index = $idx + 1
        total = $targetPaths.Count
    })

    $beforeRecycled = $script:InstallerItemsRecycled
    $beforeBytes = $script:InstallerBytesRecycled
    $beforeHeld = $script:InstallerItemsHeld

    try {
        Remove-DownloadedInstallers -Items @($item) -Downloads $downloadsDir
    }
    catch {
        $script:InstallerItemsKept++
    }
    finally {
        Stop-Spinner
    }

    [int64]$deltaBytes = [int64]($script:InstallerBytesRecycled - $beforeBytes)
    if ($script:InstallerItemsRecycled -gt $beforeRecycled) {
        $status = if ($script:BridgeDryRun) { "dry_run" } else { "recycled" }
        $detail = Format-ByteSize -Bytes $deltaBytes
    }
    elseif ($script:InstallerItemsHeld -gt $beforeHeld) {
        $status = "held"
        $detail = "Installer file is currently in use"
        $deltaBytes = 0
    }
    else {
        $status = "kept"
        $detail = "Installer could not be recycled or changed before removal"
        $deltaBytes = 0
    }

    $itemRes = [ordered]@{
        path   = $item.Path
        name   = $item.Name
        status = $status
        bytes  = $deltaBytes
        detail = $detail
    }
    $results.Add($itemRes)
    Write-BridgeEvent -Type "item_done" -Message "$($item.Name) ($status)" -Data $itemRes
}

Write-BridgeResult -Result ([ordered]@{
    cancelled      = $cancelled
    recycled_count = [int]$script:InstallerItemsRecycled
    bytes_recycled = [int64]$script:InstallerBytesRecycled
    total_human    = (Format-ByteSize -Bytes ([int64]$script:InstallerBytesRecycled))
    held_count     = [int]$script:InstallerItemsHeld
    kept_count     = [int]$script:InstallerItemsKept
    results        = @($results.ToArray())
})
exit 0
