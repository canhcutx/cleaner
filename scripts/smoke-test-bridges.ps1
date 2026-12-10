# Mole Desktop - Read-Only Bridge Smoke Test
# Executes all 5 JSON bridges in read-only/DryRun mode + history.ps1 -Json
# and verifies Vietnamese Unicode path round-tripping with zero file mutations.

#Requires -Version 5.1
[CmdletBinding()]
param()

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$repoRoot = Split-Path -Parent $PSScriptRoot
$bridgeDir = Join-Path $repoRoot "bridge"
$engineDir = Join-Path $repoRoot "upstream\mole-windows"
$psExe = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
if (-not (Test-Path -LiteralPath $psExe)) {
    $psExe = "powershell.exe"
}

function Invoke-BridgeCheck {
    param(
        [string]$Name,
        [string]$ScriptPath,
        [string[]]$ScriptArgs,
        [hashtable]$EnvOverrides = $null
    )

    Write-Host "[SMOKE] Running $Name..."
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $psExe
    $allArgs = @("-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", $ScriptPath) + $ScriptArgs
    $quote = {
        param([string]$v)
        '"' + ($v -replace '(\\*)"', '$1$1\"' -replace '(\\+)$', '$1$1') + '"'
    }
    $psi.Arguments = ($allArgs | ForEach-Object { & $quote $_ }) -join " "
    $psi.WorkingDirectory = $repoRoot
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.StandardOutputEncoding = [System.Text.UTF8Encoding]::new($false)
    $psi.StandardErrorEncoding = [System.Text.UTF8Encoding]::new($false)

    if ($null -ne $EnvOverrides) {
        foreach ($entry in $EnvOverrides.GetEnumerator()) {
            $psi.EnvironmentVariables[$entry.Key] = [string]$entry.Value
        }
    }

    $proc = New-Object System.Diagnostics.Process
    $proc.StartInfo = $psi
    $null = $proc.Start()
    $stdoutTask = $proc.StandardOutput.ReadToEndAsync()
    $stderrTask = $proc.StandardError.ReadToEndAsync()
    $proc.WaitForExit()
    $stdout = $stdoutTask.GetAwaiter().GetResult()
    $stderr = $stderrTask.GetAwaiter().GetResult()
    $exitCode = $proc.ExitCode
    $proc.Dispose()

    if ($exitCode -ne 0) {
        throw "$Name exited with code $exitCode. Stderr: $stderr`nStdout: $stdout"
    }
    if (-not [string]::IsNullOrWhiteSpace($stderr)) {
        throw "$Name produced unexpected stderr output: $stderr"
    }
    return $stdout
}

function Extract-BridgeResult {
    param([string]$Name, [string]$Stdout)

    $lines = $Stdout -split "`r?`n"
    $eventCount = 0
    $resultLine = $null
    foreach ($line in $lines) {
        if ($line.StartsWith("@@MOLE_EVENT@@")) {
            $eventJson = $line.Substring("@@MOLE_EVENT@@".Length)
            $null = ConvertFrom-Json -InputObject $eventJson -ErrorAction Stop
            $eventCount++
        }
        elseif ($line.StartsWith("@@MOLE_RESULT@@")) {
            $resultLine = $line.Substring("@@MOLE_RESULT@@".Length)
        }
    }
    if (-not $resultLine) {
        throw "$Name did not emit @@MOLE_RESULT@@ payload.`nStdout: $Stdout"
    }
    $parsed = ConvertFrom-Json -InputObject $resultLine -ErrorAction Stop
    Write-Host "  OK ($eventCount event(s), valid @@MOLE_RESULT@@ JSON)"
    return $parsed
}

# Preserve existing clean-list.txt if present so smoke test leaves user config untouched.
$cleanListPath = Join-Path $env:USERPROFILE ".config\mole\clean-list.txt"
$cleanListExisted = Test-Path -LiteralPath $cleanListPath
$cleanListBackup = $null
if ($cleanListExisted) {
    $cleanListBackup = [System.IO.File]::ReadAllBytes($cleanListPath)
}

try {
    # 1. clean_bridge.ps1 -DryRun
    $outClean = Invoke-BridgeCheck -Name "clean_bridge.ps1 -DryRun" `
        -ScriptPath (Join-Path $bridgeDir "clean_bridge.ps1") `
        -ScriptArgs @("-Categories", "user,browsers,apps_cache,dev,apps", "-DryRun", "-EngineDir", $engineDir)
    $resClean = Extract-BridgeResult -Name "clean_bridge.ps1 -DryRun" -Stdout $outClean
    if (-not $resClean.dry_run) { throw "clean_bridge.ps1 did not report dry_run=true" }
    if (@($resClean.categories).Count -ne 5) { throw "clean_bridge.ps1 expected 5 categories, got $(@($resClean.categories).Count)" }

    # 2. uninstall_bridge.ps1 -Action list
    $outUninstall = Invoke-BridgeCheck -Name "uninstall_bridge.ps1 -Action list" `
        -ScriptPath (Join-Path $bridgeDir "uninstall_bridge.ps1") `
        -ScriptArgs @("-Action", "list", "-EngineDir", $engineDir)
    $resUninstall = Extract-BridgeResult -Name "uninstall_bridge.ps1 -Action list" -Stdout $outUninstall
    if ($null -eq $resUninstall.apps) { throw "uninstall_bridge.ps1 missing apps array" }

    # 3. optimize_bridge.ps1 -DryRun (default tasks must exclude dism & sfc, and explicit 9 tasks)
    $outOptimizeDefault = Invoke-BridgeCheck -Name "optimize_bridge.ps1 -DryRun (defaults)" `
        -ScriptPath (Join-Path $bridgeDir "optimize_bridge.ps1") `
        -ScriptArgs @("-DryRun", "-EngineDir", $engineDir)
    $resOptimizeDefault = Extract-BridgeResult -Name "optimize_bridge.ps1 -DryRun (defaults)" -Stdout $outOptimizeDefault
    if (-not $resOptimizeDefault.dry_run) { throw "optimize_bridge.ps1 (defaults) did not report dry_run=true" }
    $defaultIds = @($resOptimizeDefault.tasks | ForEach-Object { $_.id })
    if ($defaultIds -contains "dism" -or $defaultIds -contains "sfc") {
        throw "optimize_bridge.ps1 default tasks must exclude dism and sfc, got: $($defaultIds -join ',')"
    }
    if ($defaultIds.Count -ne 7) {
        throw "optimize_bridge.ps1 default tasks expected 7 tasks, got $($defaultIds.Count)"
    }

    $outOptimize = Invoke-BridgeCheck -Name "optimize_bridge.ps1 -DryRun (all tasks)" `
        -ScriptPath (Join-Path $bridgeDir "optimize_bridge.ps1") `
        -ScriptArgs @("-Tasks", "health,disk_health,disk_optimize,dns,network,startup,windows_update,dism,sfc", "-DryRun", "-EngineDir", $engineDir)
    $resOptimize = Extract-BridgeResult -Name "optimize_bridge.ps1 -DryRun (all tasks)" -Stdout $outOptimize
    if (-not $resOptimize.dry_run) { throw "optimize_bridge.ps1 did not report dry_run=true" }
    if ($null -eq $resOptimize.health) { throw "optimize_bridge.ps1 missing health summary" }
    if (@($resOptimize.tasks).Count -ne 9) { throw "optimize_bridge.ps1 expected 9 tasks, got $(@($resOptimize.tasks).Count)" }

    # 4. purge_bridge.ps1 -Action scan (use fast temp purge config if real Documents is huge? No, run real scan)
    $outPurge = Invoke-BridgeCheck -Name "purge_bridge.ps1 -Action scan" `
        -ScriptPath (Join-Path $bridgeDir "purge_bridge.ps1") `
        -ScriptArgs @("-Action", "scan", "-EngineDir", $engineDir)
    $resPurge = Extract-BridgeResult -Name "purge_bridge.ps1 -Action scan" -Stdout $outPurge
    if ($null -eq $resPurge.search_paths) { throw "purge_bridge.ps1 missing search_paths" }
    if ($null -eq $resPurge.projects -or $null -eq $resPurge.artifacts) { throw "purge_bridge.ps1 missing projects/artifacts" }

    # 5. installer_bridge.ps1 -Action scan
    $outInstaller = Invoke-BridgeCheck -Name "installer_bridge.ps1 -Action scan" `
        -ScriptPath (Join-Path $bridgeDir "installer_bridge.ps1") `
        -ScriptArgs @("-Action", "scan", "-EngineDir", $engineDir)
    $resInstaller = Extract-BridgeResult -Name "installer_bridge.ps1 -Action scan" -Stdout $outInstaller
    if ($null -eq $resInstaller.items) { throw "installer_bridge.ps1 missing items array" }

    # 6. history.ps1 -Json
    $outHistory = Invoke-BridgeCheck -Name "history.ps1 -Json" `
        -ScriptPath (Join-Path $engineDir "bin\history.ps1") `
        -ScriptArgs @("-Json", "-Limit", "10")
    $resHistory = ConvertFrom-Json -InputObject $outHistory -ErrorAction Stop
    if ($null -eq $resHistory.logs -or $null -eq $resHistory.sessions -or $null -eq $resHistory.operations) {
        throw "history.ps1 -Json missing expected fields"
    }
    Write-Host "  OK (valid history JSON)"

    # 7. Hermetic Vietnamese Unicode round-trip check across purge_bridge.ps1 and clean_bridge.ps1
    $tempProfile = Join-Path ([IO.Path]::GetTempPath()) ("mole-smoke-vn-" + [guid]::NewGuid().ToString("N"))
    try {
        $vnOwner = "Nguy" + [char]0x1EC5 + "n V" + [char]0x0103 + "n A"
        $vnDocs = "T" + [char]0x00E0 + "i li" + [char]0x1EC7 + "u"
        $vnProj = "D" + [char]0x1EF1 + " " + [char]0x00E1 + "n"
        $vnRoot = Join-Path $tempProfile (Join-Path $vnOwner $vnDocs)
        $vnProjectDir = Join-Path $vnRoot $vnProj
        $vnNodeModules = Join-Path $vnProjectDir "node_modules"
        $vnConfigDir = Join-Path $tempProfile ".config\mole"
        $vnTempDir = Join-Path $tempProfile "Temp"
        $vnProtectedDir = Join-Path $vnTempDir $vnOwner
        $vnLocalAppData = Join-Path $tempProfile "AppData\Local"
        $vnAppData = Join-Path $tempProfile "AppData\Roaming"
        New-Item -ItemType Directory -Path $vnNodeModules -Force | Out-Null
        New-Item -ItemType Directory -Path $vnConfigDir -Force | Out-Null
        New-Item -ItemType Directory -Path $vnProtectedDir -Force | Out-Null
        New-Item -ItemType Directory -Path $vnLocalAppData -Force | Out-Null
        New-Item -ItemType Directory -Path $vnAppData -Force | Out-Null

        [System.IO.File]::WriteAllText((Join-Path $vnProjectDir "package.json"), '{"name":"vn-smoke","scripts":{"build":"vite build"}}', [System.Text.UTF8Encoding]::new($false))
        [System.IO.File]::WriteAllText((Join-Path $vnNodeModules "dummy.js"), "console.log('ok');", [System.Text.UTF8Encoding]::new($false))
        [System.IO.File]::WriteAllText((Join-Path $vnConfigDir "purge_paths.txt"), "$vnRoot`r`n", [System.Text.UTF8Encoding]::new($true))

        $oldDate = (Get-Date).AddDays(-10)
        $vnTempFile = Join-Path $vnTempDir ("rac_" + $vnProj + ".tmp")
        $vnProtectedFile = Join-Path $vnTempDir ("bao_ve_" + $vnOwner + ".tmp")
        [System.IO.File]::WriteAllText($vnTempFile, "old temp", [System.Text.UTF8Encoding]::new($false))
        [System.IO.File]::WriteAllText($vnProtectedFile, "keep me", [System.Text.UTF8Encoding]::new($false))
        [System.IO.File]::SetCreationTime($vnTempFile, $oldDate)
        [System.IO.File]::SetLastWriteTime($vnTempFile, $oldDate)
        [System.IO.File]::SetCreationTime($vnProtectedFile, $oldDate)
        [System.IO.File]::SetLastWriteTime($vnProtectedFile, $oldDate)
        [System.IO.File]::WriteAllText((Join-Path $vnConfigDir "whitelist.txt"), "$vnProtectedFile`r`n", [System.Text.UTF8Encoding]::new($true))

        $outVnPurge = Invoke-BridgeCheck -Name "purge_bridge.ps1 (Vietnamese Unicode path)" `
            -ScriptPath (Join-Path $bridgeDir "purge_bridge.ps1") `
            -ScriptArgs @("-Action", "scan", "-EngineDir", $engineDir) `
            -EnvOverrides @{ USERPROFILE = $tempProfile }
        $resVnPurge = Extract-BridgeResult -Name "purge_bridge.ps1 (Vietnamese Unicode path)" -Stdout $outVnPurge
        $matchedArt = @($resVnPurge.artifacts | Where-Object { $_.path -eq $vnNodeModules })
        if ($matchedArt.Count -ne 1) {
            throw "Vietnamese Unicode path did not round-trip cleanly in purge_bridge.ps1. Expected: $vnNodeModules"
        }
        Write-Host "  OK (Vietnamese path preserved: $vnNodeModules)"

        $outVnClean = Invoke-BridgeCheck -Name "clean_bridge.ps1 (Vietnamese Unicode + whitelist)" `
            -ScriptPath (Join-Path $bridgeDir "clean_bridge.ps1") `
            -ScriptArgs @("-Categories", "user", "-DryRun", "-EngineDir", $engineDir) `
            -EnvOverrides @{
                USERPROFILE  = $tempProfile
                TEMP         = $vnTempDir
                TMP          = $vnTempDir
                LOCALAPPDATA = $vnLocalAppData
                APPDATA      = $vnAppData
            }
        $resVnClean = Extract-BridgeResult -Name "clean_bridge.ps1 (Vietnamese Unicode + whitelist)" -Stdout $outVnClean
        $userCat = @($resVnClean.categories | Where-Object { $_.id -eq "user" })[0]
        $seenTemp = @($userCat.paths | Where-Object { $_.path -eq $vnTempFile })
        $seenProtected = @($userCat.paths | Where-Object { $_.path -eq $vnProtectedFile })
        if ($seenTemp.Count -ne 1) {
            throw "Vietnamese clean preview path missing or corrupted: $vnTempFile"
        }
        if ($seenProtected.Count -ne 0) {
            throw "Whitelisted Vietnamese path was not protected in clean_bridge.ps1: $vnProtectedFile"
        }
        Write-Host "  OK (Vietnamese clean preview & whitelist honored: $vnTempFile)"
    }
    finally {
        if (Test-Path -LiteralPath $tempProfile) {
            Remove-Item -LiteralPath $tempProfile -Recurse -Force -ErrorAction SilentlyContinue
        }
    }
}
finally {
    if ($cleanListExisted -and $null -ne $cleanListBackup) {
        [System.IO.File]::WriteAllBytes($cleanListPath, $cleanListBackup)
    }
    elseif (-not $cleanListExisted -and (Test-Path -LiteralPath $cleanListPath)) {
        Remove-Item -LiteralPath $cleanListPath -Force -ErrorAction SilentlyContinue
    }
}

# Verify PowerShell 5.1 parser accepts all bridge scripts cleanly (including GUI pick_folder.ps1).
foreach ($scriptFile in @(Get-ChildItem -LiteralPath $bridgeDir -Filter "*.ps1" -File)) {
    $tokens = $null
    $parseErrors = $null
    $null = [System.Management.Automation.Language.Parser]::ParseFile($scriptFile.FullName, [ref]$tokens, [ref]$parseErrors)
    if ($parseErrors -and $parseErrors.Count -gt 0) {
        throw "Syntax error in $($scriptFile.Name): $($parseErrors[0].Message)"
    }
}
Write-Host "[SMOKE] Syntax check passed for all bridge/*.ps1 files"
Write-Host ""
Write-Host "ALL BRIDGE SMOKE TESTS PASSED"
exit 0
