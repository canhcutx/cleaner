# Mole Desktop - Optimize JSON Bridge
# Runs non-interactive system optimization & health checks with structured NDJSON output.

#Requires -Version 5.1
[CmdletBinding()]
param(
    [string]$Tasks = "health,disk_health,disk_optimize,dns,network,startup,windows_update,dism",
    [switch]$DryRun,
    [string]$CancelFile = "",
    [string]$EngineDir = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$env:MOLE_LIBRARY_MODE = "1"

$script:BridgeTasks = $Tasks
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
            (Test-Path -LiteralPath (Join-Path $dir "bin\optimize.ps1"))) {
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

function Get-StartupEnabledState {
    param([string]$ApprovedPath, [string]$EntryName)
    try {
        if (-not (Test-Path -LiteralPath $ApprovedPath)) { return $true }
        $props = Get-ItemProperty -LiteralPath $ApprovedPath -ErrorAction Stop
        $p = $props.PSObject.Properties[$EntryName]
        if ($null -eq $p) { return $true }
        $bytes = [byte[]]$p.Value
        if ($null -ne $bytes -and $bytes.Length -gt 0) {
            return (($bytes[0] -band 1) -eq 0)
        }
    }
    catch { }
    return $true
}

function Get-StructuredStartupPrograms {
    $items = New-Object System.Collections.Generic.List[object]
    $regSources = @(
        @{ Path = "HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Run"; Approved = "HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run"; Label = "HKCU" },
        @{ Path = "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Run"; Approved = "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run"; Label = "HKLM" },
        @{ Path = "HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Run"; Approved = "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run32"; Label = "HKLM32" }
    )
    $ignoreProps = @("PSPath", "PSParentPath", "PSChildName", "PSDrive", "PSProvider")

    foreach ($src in $regSources) {
        if (-not (Test-Path -LiteralPath $src.Path)) { continue }
        try {
            $props = Get-ItemProperty -LiteralPath $src.Path -ErrorAction Stop
            foreach ($prop in $props.PSObject.Properties) {
                if ($ignoreProps -contains $prop.Name) { continue }
                $items.Add([ordered]@{
                    name     = [string]$prop.Name
                    command  = [string]$prop.Value
                    location = $src.Label
                    enabled  = (Get-StartupEnabledState -ApprovedPath $src.Approved -EntryName $prop.Name)
                })
            }
        }
        catch { }
    }

    $startupFolder = "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Startup"
    $approvedFolder = "HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\StartupFolder"
    if (Test-Path -LiteralPath $startupFolder) {
        foreach ($file in @(Get-ChildItem -LiteralPath $startupFolder -File -ErrorAction SilentlyContinue)) {
            $items.Add([ordered]@{
                name     = [string]$file.Name
                command  = [string]$file.FullName
                location = "StartupFolder"
                enabled  = (Get-StartupEnabledState -ApprovedPath $approvedFolder -EntryName $file.Name)
            })
        }
    }
    return $items.ToArray()
}

$resolvedEngine = Resolve-MoleEngineDir -Hint $script:BridgeEngineDirHint -BridgeDir $script:BridgeRoot
. "$resolvedEngine\bin\optimize.ps1"

# Restore bridge dry-run flag after dot-sourcing bin/optimize.ps1.
$script:DryRun = $script:BridgeDryRun
$env:MOLE_DRY_RUN = if ($script:BridgeDryRun) { "1" } else { "0" }
Set-DryRunMode -Enabled $script:BridgeDryRun
$script:OptimizationsApplied = 0
$script:IssuesFound = 0
$script:IssuesFixed = 0

$validTasks = @("health", "disk_health", "disk_optimize", "dns", "network", "startup", "windows_update", "dism", "sfc")
$requestedTasks = New-Object System.Collections.Generic.List[string]
foreach ($rawTask in ($script:BridgeTasks -split ",")) {
    $t = $rawTask.Trim().ToLowerInvariant()
    if ([string]::IsNullOrWhiteSpace($t)) { continue }
    if ($validTasks -notcontains $t) {
        throw "Unsupported optimize task: $t"
    }
    if (-not $requestedTasks.Contains($t)) {
        $requestedTasks.Add($t)
    }
}
if ($requestedTasks.Count -eq 0) {
    throw "No optimize tasks specified."
}

$taskResults = New-Object System.Collections.Generic.List[object]
$healthInfo = $null
$startupList = @()
$diskHealthChecked = $false
$diskAllowsOptimization = $true
$cancelled = $false
$isAdmin = Test-IsAdmin

for ($idx = 0; $idx -lt $requestedTasks.Count; $idx++) {
    $taskId = $requestedTasks[$idx]

    if (Test-BridgeCancelled -Path $script:BridgeCancelFile) {
        $cancelled = $true
        Write-BridgeEvent -Type "cancelled" -Message "Cancelled before $taskId" -Data ([ordered]@{ task = $taskId })
        for ($j = $idx; $j -lt $requestedTasks.Count; $j++) {
            $taskResults.Add([ordered]@{
                id     = $requestedTasks[$j]
                status = "cancelled_remaining"
                detail = "Skipped due to user cancellation"
            })
        }
        break
    }

    Write-BridgeEvent -Type "task_start" -Message "Running $taskId" -Data ([ordered]@{
        task  = $taskId
        index = $idx + 1
        total = $requestedTasks.Count
    })

    $status = if ($script:BridgeDryRun) { "dry_run" } else { "completed" }
    $detail = ""

    try {
        switch ($taskId) {
            "health" {
                $rawHealth = Get-SystemHealth
                $healthInfo = [ordered]@{
                    memory_total_gb     = [double]$rawHealth.MemoryTotalGB
                    memory_used_gb      = [double]$rawHealth.MemoryUsedGB
                    memory_used_percent = [double]$rawHealth.MemoryUsedPercent
                    disk_total_gb       = [double]$rawHealth.DiskTotalGB
                    disk_used_gb        = [double]$rawHealth.DiskUsedGB
                    disk_used_percent   = [double]$rawHealth.DiskUsedPercent
                    uptime_days         = [double]$rawHealth.UptimeDays
                    cpu_name            = [string]$rawHealth.CPUName
                    cpu_cores           = [int]$rawHealth.CPUCores
                }
                $status = "completed"
                $detail = "$($healthInfo.memory_used_gb)/$($healthInfo.memory_total_gb) GB RAM, $($healthInfo.disk_used_gb)/$($healthInfo.disk_total_gb) GB Disk"
            }
            "disk_health" {
                $beforeIssues = $script:IssuesFound
                $diskAllowsOptimization = [bool](Test-DiskHealth)
                $diskHealthChecked = $true
                $diskSummary = @()
                try {
                    foreach ($d in @(Get-PhysicalDisk -ErrorAction Stop)) {
                        $diskSummary += "$($d.FriendlyName): $($d.HealthStatus)"
                    }
                }
                catch { }
                if (-not $diskAllowsOptimization -or $script:IssuesFound -gt $beforeIssues) {
                    $status = "warning"
                    $detail = if ($diskSummary.Count -gt 0) { $diskSummary -join "; " } else { "Target disk reported health warning or error" }
                }
                else {
                    $status = "completed"
                    $detail = if ($diskSummary.Count -gt 0) { $diskSummary -join "; " } else { "Disk health check passed" }
                }
            }
            "disk_optimize" {
                if (-not $isAdmin) {
                    $status = "admin_required"
                    $detail = "Requires administrator privileges"
                }
                else {
                    if (-not $diskHealthChecked) {
                        $diskAllowsOptimization = [bool](Test-DiskHealth)
                        $diskHealthChecked = $true
                    }
                    if (-not $diskAllowsOptimization) {
                        $status = "skipped"
                        $detail = "Skipped: target disk reports a health problem"
                    }
                    elseif (-not (Test-MoleDiskPowerReady)) {
                        $status = "skipped"
                        $detail = "Skipped: external AC power could not be confirmed"
                    }
                    else {
                        $beforeApplied = $script:OptimizationsApplied
                        Optimize-DiskDrive
                        if ($script:OptimizationsApplied -gt $beforeApplied) {
                            $status = if ($script:BridgeDryRun) { "dry_run" } else { "completed" }
                            $detail = if ($script:BridgeDryRun) { "Would optimize system drive ($env:SystemDrive)" } else { "Drive optimization completed ($env:SystemDrive)" }
                        }
                        else {
                            $status = "skipped"
                            $detail = "Drive optimization skipped or unavailable"
                        }
                    }
                }
            }
            "dns" {
                $beforeApplied = $script:OptimizationsApplied
                Clear-DnsCache
                if ($script:OptimizationsApplied -gt $beforeApplied) {
                    $status = if ($script:BridgeDryRun) { "dry_run" } else { "completed" }
                    $detail = if ($script:BridgeDryRun) { "Would flush DNS resolver cache" } else { "DNS resolver cache flushed" }
                }
                else {
                    $status = "failed"
                    $detail = "Failed to flush DNS cache"
                }
            }
            "network" {
                if (-not $isAdmin) {
                    $status = "admin_required"
                    $detail = "Requires administrator privileges"
                }
                else {
                    $beforeApplied = $script:OptimizationsApplied
                    Optimize-Network
                    if ($script:OptimizationsApplied -gt $beforeApplied) {
                        $status = if ($script:BridgeDryRun) { "dry_run" } else { "completed" }
                        $detail = if ($script:BridgeDryRun) { "Would clear ARP cache" } else { "ARP cache cleared" }
                    }
                    else {
                        $status = "failed"
                        $detail = "ARP cache clear failed"
                    }
                }
            }
            "startup" {
                Get-StartupPrograms
                $startupList = @(Get-StructuredStartupPrograms)
                $status = "completed"
                $detail = "$($startupList.Count) startup entries found"
            }
            "windows_update" {
                $beforeIssues = $script:IssuesFound
                Test-WindowsUpdate
                if ($script:IssuesFound -gt $beforeIssues) {
                    $status = "warning"
                    $detail = "Important Windows updates available"
                }
                else {
                    $status = "completed"
                    $detail = "Windows Update check completed"
                }
            }
            "dism" {
                if (-not $isAdmin) {
                    $status = "admin_required"
                    $detail = "Requires administrator privileges"
                }
                elseif ($script:BridgeDryRun) {
                    Test-SystemImage
                    $status = "dry_run"
                    $detail = "Would run DISM CheckHealth on system image"
                }
                else {
                    $beforeIssues = $script:IssuesFound
                    Test-SystemImage
                    if ($script:IssuesFound -gt $beforeIssues) {
                        $status = "warning"
                        $detail = "System image reported repairable or non-repairable issues"
                    }
                    else {
                        $status = "completed"
                        $detail = "System image check completed"
                    }
                }
            }
            "sfc" {
                if (-not $isAdmin) {
                    $status = "admin_required"
                    $detail = "Requires administrator privileges"
                }
                elseif ($script:BridgeDryRun) {
                    Test-SystemFiles
                    $status = "dry_run"
                    $detail = "Would run sfc /scannow"
                }
                else {
                    $beforeFixed = $script:IssuesFixed
                    $beforeFound = $script:IssuesFound
                    Test-SystemFiles
                    if ($script:IssuesFound -gt $beforeFound) {
                        $status = "warning"
                        $detail = "SFC found corrupt files that could not be repaired"
                    }
                    elseif ($script:IssuesFixed -gt $beforeFixed) {
                        $status = "completed"
                        $detail = "SFC repaired corrupt system files"
                    }
                    else {
                        $status = "completed"
                        $detail = "System File Checker completed"
                    }
                }
            }
        }
    }
    catch {
        $status = "failed"
        $detail = $_.Exception.Message
    }
    finally {
        Stop-Spinner
    }

    $taskObj = [ordered]@{
        id     = $taskId
        status = $status
        detail = $detail
    }
    $taskResults.Add($taskObj)
    Write-BridgeEvent -Type "task_done" -Message "$taskId`: $status" -Data $taskObj
}

$result = [ordered]@{
    dry_run               = $script:BridgeDryRun
    cancelled             = $cancelled
    optimizations_applied = [int]$script:OptimizationsApplied
    issues_found          = [int]$script:IssuesFound
    issues_fixed          = [int]$script:IssuesFixed
    health                = $healthInfo
    startup_programs      = @($startupList)
    tasks                 = @($taskResults.ToArray())
}

Write-BridgeResult -Result $result
exit 0
