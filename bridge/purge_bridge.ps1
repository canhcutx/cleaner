# Mole Desktop - Purge JSON Bridge
# Scans developer project build artifacts and removes user-selected paths safely.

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
            (Test-Path -LiteralPath (Join-Path $dir "bin\purge.ps1"))) {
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

function Get-ArtifactAgeDays {
    param([string]$Path)
    try {
        $item = Get-Item -LiteralPath $Path -Force -ErrorAction Stop
        $days = [int][Math]::Floor(((Get-Date) - $item.LastWriteTime).TotalDays)
        if ($days -lt 0) { return 0 }
        return $days
    }
    catch {
        return 0
    }
}

$resolvedEngine = Resolve-MoleEngineDir -Hint $script:BridgeEngineDirHint -BridgeDir $script:BridgeRoot
. "$resolvedEngine\bin\purge.ps1"

$env:MOLE_DRY_RUN = if ($script:BridgeDryRun) { "1" } else { "0" }
Set-DryRunMode -Enabled $script:BridgeDryRun

if ($script:BridgeAction -eq "scan") {
    $configuredPaths = @()
    if (Test-Path -LiteralPath $script:ConfigFile) {
        $configuredPaths = @(Get-Content -LiteralPath $script:ConfigFile -ErrorAction Stop |
            Where-Object { $_ -and -not $_.TrimStart().StartsWith("#") } |
            ForEach-Object { $_.Trim() })
    }
    $searchPaths = @(Get-SearchPaths)
    $script:ArtifactsHeldAtScan = 0

    $allProjects = New-Object System.Collections.Generic.List[object]
    $seenProjects = @{}
    $cancelled = $false

    for ($i = 0; $i -lt $searchPaths.Count; $i++) {
        $sp = $searchPaths[$i]
        if (Test-BridgeCancelled -Path $script:BridgeCancelFile) {
            $cancelled = $true
            Write-BridgeEvent -Type "cancelled" -Message "Scan cancelled before $sp"
            break
        }
        Write-BridgeEvent -Type "scan_root" -Message "Scanning $sp" -Data ([ordered]@{
            path  = $sp
            index = $i + 1
            total = $searchPaths.Count
        })
        $found = @(Find-Projects -SearchPaths @($sp))
        foreach ($proj in $found) {
            if ($null -eq $proj) { continue }
            if (-not $seenProjects.ContainsKey($proj.Path)) {
                $seenProjects[$proj.Path] = $true
                $allProjects.Add($proj)
            }
        }
    }

    $sortedProjects = @($allProjects.ToArray() | Sort-Object -Property TotalSizeKB -Descending)
    $projectDtos = New-Object System.Collections.Generic.List[object]
    $artifactDtos = New-Object System.Collections.Generic.List[object]
    [int64]$totalBytes = 0

    foreach ($proj in $sortedProjects) {
        $projArtifacts = New-Object System.Collections.Generic.List[object]
        foreach ($art in @($proj.Artifacts)) {
            if ($null -eq $art) { continue }
            [int64]$artBytes = [int64]$art.SizeKB * 1024
            $artDto = [ordered]@{
                path         = [string]$art.Path
                project      = [string]$proj.DisplayPath
                project_path = [string]$proj.Path
                name         = [string]$art.Name
                type         = [string]$art.Type
                language     = [string]$art.Language
                size_bytes   = $artBytes
                size_human   = [string]$art.SizeHuman
                age_days     = (Get-ArtifactAgeDays -Path $art.Path)
                held_by      = ""
            }
            $projArtifacts.Add($artDto)
            $artifactDtos.Add($artDto)
        }
        [int64]$projBytes = [int64]$proj.TotalSizeKB * 1024
        $totalBytes += $projBytes
        $projectDtos.Add([ordered]@{
            path             = [string]$proj.Path
            name             = [string]$proj.Name
            display_path     = [string]$proj.DisplayPath
            marker           = [string]$proj.Marker
            total_size_bytes = $projBytes
            total_size_human = [string]$proj.TotalSizeHuman
            artifacts        = @($projArtifacts.ToArray())
        })
    }

    Write-BridgeResult -Result ([ordered]@{
        cancelled        = $cancelled
        search_paths     = @($searchPaths)
        configured_paths = @($configuredPaths)
        held_count       = [int]$script:ArtifactsHeldAtScan
        total_size_bytes = $totalBytes
        total_size_human = (Format-ByteSize -Bytes $totalBytes)
        projects         = @($projectDtos.ToArray())
        artifacts        = @($artifactDtos.ToArray())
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

$results = New-Object System.Collections.Generic.List[object]
[int]$removedCount = 0
[int]$heldCount = 0
[int]$failedCount = 0
[int64]$bytesFreed = 0
$cancelled = $false

Reset-CleanupStats
$script:ItemsCleaned = 0
$script:ItemsHeld = 0

for ($idx = 0; $idx -lt $targetPaths.Count; $idx++) {
    $artPath = $targetPaths[$idx]

    if (Test-BridgeCancelled -Path $script:BridgeCancelFile) {
        $cancelled = $true
        Write-BridgeEvent -Type "cancelled" -Message "Cancelled before $artPath" -Data ([ordered]@{ path = $artPath })
        for ($j = $idx; $j -lt $targetPaths.Count; $j++) {
            $results.Add([ordered]@{
                path   = $targetPaths[$j]
                status = "cancelled_remaining"
                bytes  = [int64]0
                detail = "Skipped due to user cancellation"
            })
        }
        break
    }

    Write-BridgeEvent -Type "item_start" -Message "Cleaning $artPath" -Data ([ordered]@{
        path  = $artPath
        index = $idx + 1
        total = $targetPaths.Count
    })

    if (-not (Test-Path -LiteralPath $artPath)) {
        $failedCount++
        $itemRes = [ordered]@{
            path   = $artPath
            status = "not_found"
            bytes  = [int64]0
            detail = "Artifact path does not exist"
        }
        $results.Add($itemRes)
        Write-BridgeEvent -Type "item_done" -Message "Not found: $artPath" -Data $itemRes
        continue
    }

    $projectPath = Split-Path -Parent $artPath
    $snapshot = Get-MolePathSnapshot -Path $artPath
    if (-not $snapshot -or -not (Test-SafePath -Path $artPath) -or -not (Test-PurgeArtifactContent -ProjectPath $projectPath -Path $artPath)) {
        $failedCount++
        $itemRes = [ordered]@{
            path   = $artPath
            status = "blocked"
            bytes  = [int64]0
            detail = "Artifact is protected, whitelisted, git-tracked, or ineligible"
        }
        $results.Add($itemRes)
        Write-BridgeEvent -Type "item_done" -Message "Blocked: $artPath" -Data $itemRes
        continue
    }

    Reset-CleanupStats
    $beforeCleaned = $script:ItemsCleaned
    $beforeHeld = $script:ItemsHeld

    $synthProject = [pscustomobject]@{
        Path      = $projectPath
        Artifacts = @(
            [pscustomobject]@{
                Path     = $artPath
                Name     = (Split-Path -Leaf $artPath)
                Snapshot = $snapshot
            }
        )
    }

    $itemErr = ""
    try {
        Remove-ProjectArtifacts -Projects @($synthProject)
    }
    catch {
        $itemErr = $_.Exception.Message
    }
    finally {
        Stop-Spinner
    }

    $stats = Get-CleanupStats
    [int64]$deltaBytes = [int64]$stats.TotalSizeKB * 1024

    if ($script:ItemsCleaned -gt $beforeCleaned) {
        $removedCount++
        $bytesFreed += $deltaBytes
        $status = if ($script:BridgeDryRun) { "dry_run" } else { "removed" }
        $detail = Format-ByteSize -Bytes $deltaBytes
    }
    elseif ($script:ItemsHeld -gt $beforeHeld) {
        $heldCount++
        $status = "held"
        $detail = "Artifact is in use by another process"
        $deltaBytes = 0
    }
    else {
        $failedCount++
        $status = "failed"
        $detail = if ($itemErr) { $itemErr } else { "Failed to remove artifact" }
        $deltaBytes = 0
    }

    $itemRes = [ordered]@{
        path   = $artPath
        status = $status
        bytes  = $deltaBytes
        detail = $detail
    }
    $results.Add($itemRes)
    Write-BridgeEvent -Type "item_done" -Message "$artPath ($status)" -Data $itemRes
}

Write-BridgeResult -Result ([ordered]@{
    cancelled     = $cancelled
    removed_count = $removedCount
    held_count    = $heldCount
    failed_count  = $failedCount
    bytes_freed   = $bytesFreed
    total_human   = (Format-ByteSize -Bytes $bytesFreed)
    results       = @($results.ToArray())
})
exit 0
