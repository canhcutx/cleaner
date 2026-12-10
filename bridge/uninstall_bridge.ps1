# Mole Desktop - Uninstall JSON Bridge
# Lists installed apps and runs sequential uninstall with leftover admin diagnostics.

#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [ValidateSet("list", "uninstall")]
    [string]$Action,

    [switch]$Rescan,
    [switch]$DryRun,
    [string]$KeysFile = "",
    [string]$CancelFile = "",
    [string]$EngineDir = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$env:MOLE_LIBRARY_MODE = "1"

$script:BridgeAction = $Action
$script:BridgeRescan = [bool]$Rescan
$script:BridgeDryRun = [bool]$DryRun
$script:BridgeKeysFile = $KeysFile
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
            (Test-Path -LiteralPath (Join-Path $dir "bin\uninstall.ps1"))) {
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

function Get-OpsLogSize {
    param([string]$LogPath)
    try {
        if (Test-Path -LiteralPath $LogPath) {
            return (New-Object System.IO.FileInfo $LogPath).Length
        }
    }
    catch { }
    return [int64]0
}

function Read-OpsLogTail {
    param([string]$LogPath, [int64]$StartOffset)
    $lines = New-Object System.Collections.Generic.List[string]
    try {
        if (-not (Test-Path -LiteralPath $LogPath)) { return @() }
        $info = New-Object System.IO.FileInfo $LogPath
        if ($info.Length -le $StartOffset) { return @() }
        $stream = [System.IO.File]::Open($LogPath, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::ReadWrite)
        try {
            $null = $stream.Seek($StartOffset, [System.IO.SeekOrigin]::Begin)
            $reader = New-Object System.IO.StreamReader($stream, [System.Text.Encoding]::UTF8)
            while ($null -ne ($line = $reader.ReadLine())) {
                if (-not [string]::IsNullOrWhiteSpace($line)) {
                    $lines.Add($line)
                }
            }
        }
        finally { $stream.Dispose() }
    }
    catch { }
    return $lines.ToArray()
}

function Test-PathRequiresAdminToRecycle {
    param([string]$Folder)
    if ([string]::IsNullOrWhiteSpace($Folder)) { return $false }
    $norm = $Folder.TrimEnd('\')
    foreach ($root in @($env:ProgramFiles, ${env:ProgramFiles(x86)}, $env:ProgramW6432, $env:ProgramData)) {
        if ([string]::IsNullOrWhiteSpace($root)) { continue }
        $r = $root.TrimEnd('\')
        if ([string]::Equals($norm, $r, [StringComparison]::OrdinalIgnoreCase) -or
            $norm.StartsWith($r + '\', [StringComparison]::OrdinalIgnoreCase)) {
            return $true
        }
    }
    return $false
}

function Get-SafeUninstallMethodDescription {
    param($App)
    try {
        return (Get-UninstallMethodDescription -App $App)
    }
    catch {
        $quietStr = [string](Get-MoleProperty $App "QuietUninstallString")
        $uninstStr = [string](Get-MoleProperty $App "UninstallString")
        if ($quietStr) {
            return "registered: $quietStr"
        }
        if ($uninstStr) {
            return "registered: $uninstStr"
        }
        return "no uninstall command registered"
    }
}

$resolvedEngine = Resolve-MoleEngineDir -Hint $script:BridgeEngineDirHint -BridgeDir $script:BridgeRoot
. "$resolvedEngine\bin\uninstall.ps1"

$env:MOLE_DRY_RUN = if ($script:BridgeDryRun) { "1" } else { "0" }
Set-DryRunMode -Enabled $script:BridgeDryRun

if ($script:BridgeAction -eq "list") {
    Write-BridgeEvent -Type "scan_start" -Message "Scanning installed applications"
    $apps = @(Get-InstalledApplications -ForceRescan:$script:BridgeRescan -Quiet)

    $records = New-Object System.Collections.Generic.List[object]
    foreach ($app in $apps) {
        if ($null -eq $app) { continue }
        $base = ConvertTo-UninstallListRecord $app
        $key = [string]$base["id"]
        $method = Get-SafeUninstallMethodDescription -App $app
        $records.Add([ordered]@{
            key              = $key
            id               = $key
            name             = $base["name"]
            source           = $base["source"]
            version          = $base["version"]
            publisher        = $base["publisher"]
            path             = $base["path"]
            size             = $base["size"]
            size_bytes       = $base["size_bytes"]
            uninstall_method = $method
        })
    }

    Write-BridgeEvent -Type "scan_done" -Message "Found $($records.Count) installed applications" -Data ([ordered]@{
        count = $records.Count
    })
    Write-BridgeResult -Result ([ordered]@{
        apps  = @($records.ToArray())
        count = $records.Count
    })
    exit 0
}

# -Action uninstall
if ([string]::IsNullOrWhiteSpace($script:BridgeKeysFile) -or -not (Test-Path -LiteralPath $script:BridgeKeysFile)) {
    throw "KeysFile is required for uninstall action."
}

$rawKeysJson = [System.IO.File]::ReadAllText($script:BridgeKeysFile, [System.Text.Encoding]::UTF8)
$parsedKeys = ConvertFrom-Json -InputObject $rawKeysJson
$targetKeys = New-Object System.Collections.Generic.List[string]
if ($parsedKeys -is [System.Array]) {
    foreach ($k in $parsedKeys) {
        $ks = [string]$k
        if (-not [string]::IsNullOrWhiteSpace($ks)) { $targetKeys.Add($ks.Trim()) }
    }
}
elseif ($null -ne $parsedKeys -and $parsedKeys.PSObject.Properties["keys"]) {
    foreach ($k in @($parsedKeys.keys)) {
        $ks = [string]$k
        if (-not [string]::IsNullOrWhiteSpace($ks)) { $targetKeys.Add($ks.Trim()) }
    }
}

$allApps = @(Get-InstalledApplications -Quiet)
$byKey = @{}
foreach ($app in $allApps) {
    if ($null -eq $app) { continue }
    $k = Get-AppSelectionKey $app
    if (-not $byKey.ContainsKey($k)) {
        $byKey[$k] = $app
    }
}

$appResults = New-Object System.Collections.Generic.List[object]
[int]$successCount = 0
[int]$partialCount = 0
[int]$remainingCount = 0
[int]$failCount = 0
$cancelled = $false
$isAdmin = Test-IsAdmin

for ($idx = 0; $idx -lt $targetKeys.Count; $idx++) {
    $key = $targetKeys[$idx]

    if (Test-BridgeCancelled -Path $script:BridgeCancelFile) {
        $cancelled = $true
        Write-BridgeEvent -Type "cancelled" -Message "Cancelled before $key" -Data ([ordered]@{ key = $key })
        for ($j = $idx; $j -lt $targetKeys.Count; $j++) {
            $remKey = $targetKeys[$j]
            $remName = if ($byKey.ContainsKey($remKey)) { [string]$byKey[$remKey].Name } else { $remKey }
            $appResults.Add([ordered]@{
                key                     = $remKey
                name                    = $remName
                status                  = "cancelled_remaining"
                app_uninstalled         = $false
                leftover_admin_required = $false
                detail                  = "Skipped due to user cancellation"
            })
        }
        break
    }

    if (-not $byKey.ContainsKey($key)) {
        $failCount++
        $notFoundObj = [ordered]@{
            key                     = $key
            name                    = $key
            status                  = "not_found"
            app_uninstalled         = $false
            leftover_admin_required = $false
            detail                  = "Application key no longer found in inventory"
        }
        $appResults.Add($notFoundObj)
        Write-BridgeEvent -Type "app_done" -Message "Not found: $key" -Data $notFoundObj
        continue
    }

    $app = $byKey[$key]
    $appName = [string]$app.Name
    $source = [string](Get-MoleProperty $app "Source")
    $folder = [string](Get-MoleProperty $app "InstallLocation")

    Write-BridgeEvent -Type "app_start" -Message "Uninstalling $appName" -Data ([ordered]@{
        key   = $key
        name  = $appName
        index = $idx + 1
        total = $targetKeys.Count
    })

    if ($script:BridgeDryRun) {
        try {
            $null = Uninstall-SelectedApps -Apps @($app)
        }
        catch {
            Write-Debug "Uninstall dry-run preview warning for ${appName}: $($_.Exception.Message)"
        }
        $dryObj = [ordered]@{
            key                     = $key
            name                    = $appName
            source                  = $source
            status                  = "dry_run"
            app_uninstalled         = $false
            leftover_path           = $folder
            leftover_admin_required = (-not $isAdmin -and (Test-PathRequiresAdminToRecycle -Folder $folder))
            detail                  = (Get-SafeUninstallMethodDescription -App $app)
        }
        $appResults.Add($dryObj)
        Write-BridgeEvent -Type "app_done" -Message "Preview: $appName" -Data $dryObj
        continue
    }

    $script:MoleUninstallIncomplete = $false
    $logOffset = Get-OpsLogSize -LogPath $script:MoleOperationsLogFile
    $errMsg = ""
    try {
        Uninstall-SelectedApps -Apps @($app)
    }
    catch {
        $errMsg = $_.Exception.Message
        $script:MoleUninstallIncomplete = $true
    }
    finally {
        Stop-Spinner
    }

    $logDelta = @(Read-OpsLogTail -LogPath $script:MoleOperationsLogFile -StartOffset $logOffset)
    $appUninstalled = (-not $script:MoleUninstallIncomplete)
    $status = "uninstalled"
    $leftoverStatus = ""
    $leftoverAdminRequired = $false
    $detail = $errMsg

    if (-not $appUninstalled) {
        $stillThere = $false
        if ($source -eq "Registry") {
            $stillThere = -not (Test-UninstallEntryGone -KeyPath ([string](Get-MoleProperty $app "RegistryKey")))
        }
        elseif ($source -eq "WindowsStore") {
            $pkgName = [string](Get-MoleProperty $app "PackageFullName")
            if ($pkgName) {
                $stillThere = @(Get-AppxPackage -Name ([WildcardPattern]::Escape(($pkgName -split '_', 2)[0])) -ErrorAction SilentlyContinue |
                    Where-Object { [string](Get-MoleProperty $_ "PackageFullName") -eq $pkgName }).Count -gt 0
            }
        }
        if ($stillThere) {
            $status = "still_installed"
            $remainingCount++
        }
        else {
            $status = "failed"
            $failCount++
        }
        if (-not $detail -and $logDelta.Count -gt 0) {
            $detail = $logDelta[$logDelta.Count - 1]
        }
    }
    else {
        # App uninstalled; check whether an eligible leftover folder remains behind.
        if (-not [string]::IsNullOrWhiteSpace($folder) -and (Test-Path -LiteralPath $folder)) {
            $eligibleLeftover = $false
            try {
                $eligibleLeftover = (Test-MoleLeftoverOwnership -Path $folder -App $app)
            }
            catch { $eligibleLeftover = $false }

            if ($eligibleLeftover) {
                $status = "partial_leftover"
                $partialCount++
                $accessDeniedHint = $false
                foreach ($line in $logDelta) {
                    if ($line -match 'Access is denied|UnauthorizedAccess|0x80070005|Could not recycle|permission') {
                        $accessDeniedHint = $true
                    }
                    if ($line -match [regex]::Escape($folder)) {
                        $detail = $line
                    }
                }
                if (-not $isAdmin -and ($accessDeniedHint -or (Test-PathRequiresAdminToRecycle -Folder $folder))) {
                    $leftoverStatus = "admin_required"
                    $leftoverAdminRequired = $true
                    if (-not $detail) {
                        $detail = "App uninstalled, but leftover folder requires Administrator privileges to move to Recycle Bin: $folder"
                    }
                }
                else {
                    $leftoverStatus = "failed"
                    if (-not $detail) {
                        $detail = "App uninstalled, but leftover folder could not be moved to Recycle Bin: $folder"
                    }
                }
            }
            else {
                $leftoverStatus = "retained"
                $successCount++
            }
        }
        else {
            if (-not [string]::IsNullOrWhiteSpace($folder)) {
                $leftoverStatus = "removed"
            }
            $successCount++
        }
    }

    $appObj = [ordered]@{
        key                     = $key
        name                    = $appName
        source                  = $source
        status                  = $status
        app_uninstalled         = $appUninstalled
        leftover_path           = $folder
        leftover_status         = $leftoverStatus
        leftover_admin_required = $leftoverAdminRequired
        detail                  = $detail
    }
    $appResults.Add($appObj)
    Write-BridgeEvent -Type "app_done" -Message "$appName ($status)" -Data $appObj
}

$result = [ordered]@{
    cancelled       = $cancelled
    success_count   = $successCount
    partial_count   = $partialCount
    remaining_count = $remainingCount
    fail_count      = $failCount
    apps            = @($appResults.ToArray())
}

Write-BridgeResult -Result $result
exit 0
