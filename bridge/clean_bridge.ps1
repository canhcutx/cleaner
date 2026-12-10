# Mole Desktop - Clean JSON Bridge
# Executes Mole clean categories safely and streams UTF-8/ASCII-escaped NDJSON.

#Requires -Version 5.1
[CmdletBinding()]
param(
    [string]$Categories = "user,browsers,apps_cache,dev,apps",
    [switch]$DryRun,
    [string]$CancelFile = "",
    [string]$EngineDir = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$env:MOLE_LIBRARY_MODE = "1"

# Save bridge parameters before dot-sourcing bin/clean.ps1 (which declares its own param block).
$script:BridgeCategories = $Categories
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
            (Test-Path -LiteralPath (Join-Path $dir "bin\clean.ps1"))) {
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

function Read-CleanListDelta {
    param(
        [string]$ListFile,
        [int]$StartLine
    )
    $items = New-Object System.Collections.Generic.List[object]
    $truncated = $false
    $nextLine = $StartLine
    if (-not $ListFile -or -not (Test-Path -LiteralPath $ListFile)) {
        return @{ Items = @(); NextLine = $nextLine; Truncated = $false }
    }
    $lines = [System.IO.File]::ReadAllLines($ListFile, [System.Text.Encoding]::UTF8)
    $nextLine = $lines.Length
    $currentDesc = ""
    $maxPreviewItems = 5000
    for ($i = $StartLine; $i -lt $lines.Length; $i++) {
        $line = $lines[$i]
        if ([string]::IsNullOrWhiteSpace($line)) { continue }
        if ($line.StartsWith("# ")) {
            $currentDesc = $line.Substring(2).Trim()
            continue
        }
        if ($line.StartsWith("#")) { continue }
        if ($items.Count -ge $maxPreviewItems) {
            $truncated = $true
            continue
        }
        $items.Add([ordered]@{
            description = $currentDesc
            path        = $line
        })
    }
    return @{
        Items     = $items.ToArray()
        NextLine  = $nextLine
        Truncated = $truncated
    }
}

$resolvedEngine = Resolve-MoleEngineDir -Hint $script:BridgeEngineDirHint -BridgeDir $script:BridgeRoot
. "$resolvedEngine\bin\clean.ps1"

# Enforce Clean path guard and bridge dry-run flag after dot-sourcing upstream clean.ps1.
$script:MoleCleanPathGuard = $true
$env:MOLE_DRY_RUN = if ($script:BridgeDryRun) { "1" } else { "0" }
Set-DryRunMode -Enabled $script:BridgeDryRun

$categoryMeta = [ordered]@{
    "user"        = @{ Name = "User essentials" }
    "browsers"    = @{ Name = "Browser caches" }
    "apps_cache"  = @{ Name = "Application caches" }
    "dev"         = @{ Name = "Developer tools" }
    "apps"        = @{ Name = "Applications" }
    "game_media"  = @{ Name = "Game media" }
    "gpu_shaders" = @{ Name = "GPU shader caches" }
    "system"      = @{ Name = "System cleanup" }
}

$requestedCategories = New-Object System.Collections.Generic.List[string]
foreach ($rawCat in ($script:BridgeCategories -split ",")) {
    $cat = $rawCat.Trim().ToLowerInvariant()
    if ([string]::IsNullOrWhiteSpace($cat)) { continue }
    if (-not $categoryMeta.Contains($cat)) {
        throw "Unsupported clean category: $cat"
    }
    if (-not $requestedCategories.Contains($cat)) {
        $requestedCategories.Add($cat)
    }
}
if ($requestedCategories.Count -eq 0) {
    throw "No clean categories specified."
}

if (-not $script:BridgeDryRun -and -not (Test-CleanCanWrite -Folders @($env:LOCALAPPDATA, $env:APPDATA))) {
    throw "Cleanup write check refused on LOCALAPPDATA and APPDATA."
}

$script:ExportListWritten = $false
$listLineCursor = 0
if ($script:BridgeDryRun) {
    $header = @(
        "# Mole Cleanup Preview - $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss')",
        "#",
        "# How to protect files:",
        "# 1. Copy any path below to $($script:Config.WhitelistFile)",
        "# 2. Run: mo clean --whitelist",
        "",
        ""
    ) -join "`r`n"
    try {
        $exportDir = Split-Path -Parent $script:ExportListFile
        if (-not (Test-Path -LiteralPath $exportDir)) {
            New-Item -ItemType Directory -Path $exportDir -Force | Out-Null
        }
        [System.IO.File]::WriteAllText($script:ExportListFile, $header, (New-Object System.Text.UTF8Encoding $true))
        $script:ExportListWritten = $true
        $listLineCursor = ([System.IO.File]::ReadAllLines($script:ExportListFile, [System.Text.Encoding]::UTF8)).Length
    }
    catch {
        Write-Debug "Preview list not written: $($_.Exception.Message)"
    }
}

$categoryResults = New-Object System.Collections.Generic.List[object]
[int]$totalItems = 0
[int64]$totalBytes = 0
$cancelled = $false
$isAdmin = Test-IsAdmin

for ($idx = 0; $idx -lt $requestedCategories.Count; $idx++) {
    $catId = $requestedCategories[$idx]
    $catName = $categoryMeta[$catId].Name

    if (Test-BridgeCancelled -Path $script:BridgeCancelFile) {
        $cancelled = $true
        Write-BridgeEvent -Type "cancelled" -Message "Cancelled before $catName" -Data ([ordered]@{ category = $catId })
        for ($j = $idx; $j -lt $requestedCategories.Count; $j++) {
            $remId = $requestedCategories[$j]
            $categoryResults.Add([ordered]@{
                id         = $remId
                name       = $categoryMeta[$remId].Name
                status     = "cancelled_remaining"
                items      = 0
                bytes      = [int64]0
                size_human = "0B"
                paths      = @()
            })
        }
        break
    }

    Write-BridgeEvent -Type "category_start" -Message "Scanning $catName" -Data ([ordered]@{
        category = $catId
        name     = $catName
        index    = $idx + 1
        total    = $requestedCategories.Count
    })

    if ($catId -eq "system" -and -not $isAdmin) {
        $catRes = [ordered]@{
            id         = $catId
            name       = $catName
            status     = "admin_required"
            items      = 0
            bytes      = [int64]0
            size_human = "0B"
            paths      = @()
            error      = "Administrator privileges required for System cleanup"
        }
        $categoryResults.Add($catRes)
        Write-BridgeEvent -Type "category_done" -Message "$catName requires Administrator privileges" -Data $catRes
        continue
    }

    Reset-CleanupStats
    $catStatus = if ($script:BridgeDryRun) { "dry_run" } else { "completed" }
    $catError = ""

    try {
        switch ($catId) {
            "user"        { Invoke-UserCleanup -TempDaysOld 7 -LogDaysOld 7 }
            "browsers"    { Clear-BrowserCaches }
            "apps_cache"  { Clear-AppCaches }
            "dev"         { Invoke-DevToolsCleanup }
            "apps"        { Invoke-AppCleanup }
            "game_media"  { Clear-GameMediaFiles -DaysOld 90 }
            "gpu_shaders" { Clear-GPUShaderCaches }
            "system"      { Invoke-SystemCleanup }
        }
    }
    catch {
        $catStatus = "failed"
        $catError = $_.Exception.Message
    }
    finally {
        $script:CurrentSection.Active = $false
        Stop-Spinner
    }

    $stats = Get-CleanupStats
    [int]$catItems = [int]$stats.FilesCleaned
    [int64]$catBytes = [int64]$stats.TotalSizeKB * 1024
    [int]$ownerCleanups = [int]$stats.OwnerCleanups
    $catHuman = Format-ByteSize -Bytes $catBytes

    $delta = @{ Items = @(); NextLine = $listLineCursor; Truncated = $false }
    if ($script:BridgeDryRun -and $script:ExportListWritten) {
        $delta = Read-CleanListDelta -ListFile $script:ExportListFile -StartLine $listLineCursor
        $listLineCursor = $delta.NextLine
    }

    $totalItems += $catItems
    $totalBytes += $catBytes

    $catObj = [ordered]@{
        id             = $catId
        name           = $catName
        status         = $catStatus
        items          = $catItems
        bytes          = $catBytes
        size_human     = $catHuman
        owner_cleanups = $ownerCleanups
        paths          = @($delta.Items)
    }
    if ($delta.Truncated) {
        $catObj["paths_truncated"] = $true
    }
    if ($catError) {
        $catObj["error"] = $catError
    }

    $categoryResults.Add($catObj)
    $doneEventData = [ordered]@{
        category   = $catId
        name       = $catName
        status     = $catStatus
        items      = $catItems
        bytes      = $catBytes
        size_human = $catHuman
    }
    if ($catError) {
        $doneEventData["error"] = $catError
    }
    Write-BridgeEvent -Type "category_done" -Message "$catName ($catHuman)" -Data $doneEventData
}

$freeSpaceStr = "Unknown"
try { $freeSpaceStr = Get-FreeSpace } catch { $freeSpaceStr = "Unknown" }

$result = [ordered]@{
    dry_run         = $script:BridgeDryRun
    cancelled       = $cancelled
    total_items     = $totalItems
    total_bytes     = $totalBytes
    total_human     = (Format-ByteSize -Bytes $totalBytes)
    free_space      = $freeSpaceStr
    clean_list_file = $(if ($script:BridgeDryRun -and $script:ExportListWritten) { $script:ExportListFile } else { "" })
    categories      = @($categoryResults.ToArray())
}

Write-BridgeResult -Result $result
exit 0
