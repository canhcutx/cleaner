# Mole Desktop for Windows - Release Build Pipeline
# Two-phase release build:
#   Phase 1: Build upstream analyze.exe & status.exe + stage engine/ + compute SHA-256 manifest.json
#   Phase 2: Embed winres icon/manifest + manifest.json into MoleDesktop.exe (garble or -Dev go build)
#   Phase 3: Package dist/MoleDesktop-win64.zip, compile dist/MoleDesktop-Setup.exe, write dist/checksums.txt

#Requires -Version 5.1
[CmdletBinding()]
param(
    [switch]$Dev
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$repoRoot = Split-Path -Parent $PSScriptRoot
$configPath = Join-Path $repoRoot "build-config.json"
$upstreamRoot = Join-Path $repoRoot "upstream\mole-windows"
$bridgeSrc = Join-Path $repoRoot "bridge"
$licenseSrc = Join-Path $repoRoot "LICENSE"
$winresJson = Join-Path $repoRoot "cmd\mole-desktop\winres\winres.json"
$iconSrc = Join-Path $repoRoot "cmd\mole-desktop\app_icon.ico"
$manifestPath = Join-Path $repoRoot "internal\security\manifest.json"
$distDir = Join-Path $repoRoot "dist"
$stageDir = Join-Path $distDir "MoleDesktop"
$binStageDir = Join-Path $stageDir "bin"
$engineStageDir = Join-Path $stageDir "engine"

function Ensure-DirOnPath {
    param(
        [string]$Dir,
        [switch]$Prepend
    )
    if ([string]::IsNullOrWhiteSpace($Dir) -or -not (Test-Path -LiteralPath $Dir -PathType Container)) {
        return
    }
    $parts = @($env:PATH -split ';')
    foreach ($p in $parts) {
        if ($p.TrimEnd('\') -ieq $Dir.TrimEnd('\')) {
            return
        }
    }
    if ($Prepend) {
        $env:PATH = "$Dir;$env:PATH"
    }
    else {
        $env:PATH = "$env:PATH;$Dir"
    }
}

function Resolve-ToolPath {
    param(
        [Parameter(Mandatory)][string]$Name,
        [string[]]$FallbackPaths = @()
    )
    $cmd = Get-Command $Name -ErrorAction SilentlyContinue
    if ($cmd) {
        return $cmd.Source
    }
    foreach ($candidate in $FallbackPaths) {
        if (-not [string]::IsNullOrWhiteSpace($candidate) -and (Test-Path -LiteralPath $candidate -PathType Leaf)) {
            return $candidate
        }
    }
    throw "Required tool '$Name' was not found on PATH or standard install locations."
}

function Invoke-NativeTool {
    param(
        [Parameter(Mandatory)][string]$Exe,
        [Parameter(Mandatory)][string[]]$Arguments,
        [Parameter(Mandatory)][string]$WorkingDirectory,
        [Parameter(Mandatory)][string]$Label
    )
    Write-Host "[BUILD] $Label"
    Push-Location $WorkingDirectory
    try {
        & $Exe @Arguments
        if ($LASTEXITCODE -ne 0) {
            throw "$Label failed with exit code $LASTEXITCODE"
        }
    }
    finally {
        Pop-Location
    }
}

function Get-FileSha256LowerHex {
    param([Parameter(Mandatory)][string]$FilePath)
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $stream = [System.IO.File]::OpenRead($FilePath)
        try {
            $hashBytes = $sha.ComputeHash($stream)
        }
        finally {
            $stream.Dispose()
        }
        $sb = New-Object System.Text.StringBuilder ($hashBytes.Length * 2)
        foreach ($b in $hashBytes) {
            $null = $sb.Append($b.ToString("x2"))
        }
        return $sb.ToString()
    }
    finally {
        $sha.Dispose()
    }
}

# Resolve active Go first (preserving CI setup-go on PATH) and append fallback tool dirs without shadowing it.
$goExe = Resolve-ToolPath -Name "go" -FallbackPaths @("C:\Program Files\Go\bin\go.exe")
Ensure-DirOnPath -Dir (Split-Path -Parent $goExe) -Prepend
$env:GOTOOLCHAIN = "local"

$userGoBin = Join-Path $env:USERPROFILE "go\bin"
Ensure-DirOnPath -Dir $userGoBin
Ensure-DirOnPath -Dir "C:\Program Files\Git\cmd"

$goPath = (& $goExe env GOPATH).Trim()
if (-not [string]::IsNullOrWhiteSpace($goPath)) {
    Ensure-DirOnPath -Dir (Join-Path $goPath "bin")
}

Write-Host "[TOOL] go: $goExe ($((& $goExe version).Trim()))"

$garbleExe = $null
if (-not $Dev) {
    $gitExe = Resolve-ToolPath -Name "git" -FallbackPaths @("C:\Program Files\Git\cmd\git.exe", "${env:ProgramFiles(x86)}\Git\cmd\git.exe")
    Ensure-DirOnPath -Dir (Split-Path -Parent $gitExe)
    $garbleExe = Resolve-ToolPath -Name "garble" -FallbackPaths @(
        (Join-Path $userGoBin "garble.exe"),
        (Join-Path $goPath "bin\garble.exe")
    )
}

$winresExe = Resolve-ToolPath -Name "go-winres" -FallbackPaths @(
    (Join-Path $userGoBin "go-winres.exe"),
    (Join-Path $goPath "bin\go-winres.exe")
)

$isccExe = Resolve-ToolPath -Name "ISCC.exe" -FallbackPaths @(
    (Join-Path $env:LOCALAPPDATA "Programs\Inno Setup 6\ISCC.exe"),
    "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe",
    "$env:ProgramFiles\Inno Setup 6\ISCC.exe"
)

# Force pure Go build (zero CGO) while preserving caller's GOPROXY/GOSUMDB if configured.
$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"

if (-not (Test-Path -LiteralPath $configPath -PathType Leaf)) {
    throw "build-config.json not found at $configPath"
}
$buildCfg = Get-Content -LiteralPath $configPath -Raw -Encoding UTF8 | ConvertFrom-Json
$appVersion = [string]$buildCfg.app_version
if ([string]::IsNullOrWhiteSpace($appVersion)) {
    $appVersion = "1.0.0"
}
$appVersion = $appVersion.Trim()
$numericVersion = ($appVersion -split '[-+]')[0]
if ($numericVersion -notmatch '^\d+(\.\d+){0,3}$') {
    $numericVersion = "1.0.0"
}
$githubRepo = if ($null -ne $buildCfg.github_repo) { ([string]$buildCfg.github_repo).Trim() } else { "" }
$webhookUrl = if ($null -ne $buildCfg.telemetry_webhook_url) { ([string]$buildCfg.telemetry_webhook_url).Trim() } else { "" }

foreach ($val in @($appVersion, $githubRepo, $webhookUrl)) {
    if ($val -match '[\s"''`]') {
        throw "Invalid whitespace or quote character in build-config.json value: '$val'"
    }
}

$modeLabel = if ($Dev) { "DEV (go build)" } else { "RELEASE (garble -literals -tiny)" }
Write-Host "=== Mole Desktop Build ($modeLabel) v$appVersion ==="

# Clean staging and distributables
if (Test-Path -LiteralPath $stageDir) {
    Remove-Item -LiteralPath $stageDir -Recurse -Force
}
foreach ($artifact in @("MoleDesktop-win64.zip", "MoleDesktop-Setup.exe", "checksums.txt")) {
    $p = Join-Path $distDir $artifact
    if (Test-Path -LiteralPath $p) {
        Remove-Item -LiteralPath $p -Force
    }
}
New-Item -ItemType Directory -Path $binStageDir -Force | Out-Null
New-Item -ItemType Directory -Path $engineStageDir -Force | Out-Null

# Phase 1: Compile upstream Go binaries (analyze.exe, status.exe)
$upstreamCompiler = if ($Dev) { $goExe } else { $garbleExe }
$upstreamPrefixArgs = if ($Dev) { @("build") } else { @("-literals", "-tiny", "build") }
$upstreamLdFlags = "-s -w"

$analyzeOut = Join-Path $binStageDir "analyze.exe"
$statusOut = Join-Path $binStageDir "status.exe"

Invoke-NativeTool -Exe $upstreamCompiler `
    -Arguments ($upstreamPrefixArgs + @("-trimpath", "-ldflags=$upstreamLdFlags", "-o", $analyzeOut, "./cmd/analyze")) `
    -WorkingDirectory $upstreamRoot `
    -Label "Compile bin/analyze.exe"

Invoke-NativeTool -Exe $upstreamCompiler `
    -Arguments ($upstreamPrefixArgs + @("-trimpath", "-ldflags=$upstreamLdFlags", "-o", $statusOut, "./cmd/status")) `
    -WorkingDirectory $upstreamRoot `
    -Label "Compile bin/status.exe"

# Stage engine/ (upstream bin/, upstream lib/, bridge/) + LICENSE + README.txt
Copy-Item -LiteralPath (Join-Path $upstreamRoot "bin") -Destination (Join-Path $engineStageDir "bin") -Recurse -Force
Copy-Item -LiteralPath (Join-Path $upstreamRoot "lib") -Destination (Join-Path $engineStageDir "lib") -Recurse -Force
Copy-Item -LiteralPath $bridgeSrc -Destination (Join-Path $engineStageDir "bridge") -Recurse -Force
Copy-Item -LiteralPath $licenseSrc -Destination (Join-Path $stageDir "LICENSE") -Force

$readmeTxt = @"
Mole Desktop v$appVersion for Windows (x64)
=========================================

[Tiếng Việt - Hướng dẫn nhanh]
1. Chạy ứng dụng:
   - Bản cài đặt (MoleDesktop-Setup.exe): mở Mole Desktop từ Desktop hoặc Start Menu.
   - Bản di động (MoleDesktop-win64.zip): giải nén toàn bộ thư mục MoleDesktop và chạy MoleDesktop.exe (không di chuyển rời rạc các thư mục bin\ và engine\).
2. Cảnh báo Windows SmartScreen ("Windows protected your PC"):
   - Vì đây là phần mềm mã nguồn mở tự biên dịch (chưa mua chứng chỉ ký số thương mại), Windows có thể hiện màn hình xanh cảnh báo lần đầu.
   - Nhấn "More info" (Thông tin thêm) -> "Run anyway" (Vẫn chạy).
3. An toàn & Mã nguồn:
   - Không tự động xóa khi chưa xem trước; tôn trọng %USERPROFILE%\.config\mole\whitelist.txt.
   - Bản quyền GNU GPL-3.0 (xem tệp LICENSE), phát triển dựa trên mã nguồn mở tw93/Mole (https://github.com/tw93/Mole).

[English - Quick Guide]
1. Running Mole Desktop:
   - Installer (MoleDesktop-Setup.exe): launch Mole Desktop from the Desktop or Start Menu shortcut.
   - Portable (MoleDesktop-win64.zip): extract the entire MoleDesktop folder and run MoleDesktop.exe (keep bin\ and engine\ alongside the executable).
2. Windows SmartScreen Notice:
   - Personal open-source builds are unsigned and may trigger Windows SmartScreen on first launch.
   - Click "More info" -> "Run anyway".
3. Safety & License:
   - Manual cleanups require preview confirmation and honor %USERPROFILE%\.config\mole\whitelist.txt.
   - Licensed under GNU GPL-3.0 (see LICENSE), built upon upstream tw93/Mole (https://github.com/tw93/Mole).
"@
[System.IO.File]::WriteAllText((Join-Path $stageDir "README.txt"), $readmeTxt, [System.Text.UTF8Encoding]::new($true))

# Phase 1b -> Phase 2: Generate manifest.json, embed resources + manifest into MoleDesktop.exe, then restore manifest.json
$originalManifest = [System.IO.File]::ReadAllText($manifestPath, [System.Text.Encoding]::UTF8)
$sysoDir = Join-Path $repoRoot "cmd\mole-desktop"

try {
    & (Join-Path $PSScriptRoot "generate-manifest.ps1") -AppRoot $stageDir -OutputPath $manifestPath

    Invoke-NativeTool -Exe $winresExe `
        -Arguments @("make", "--in", $winresJson, "--arch", "amd64", "--out", (Join-Path $sysoDir "rsrc"), "--product-version", $numericVersion, "--file-version", $numericVersion) `
        -WorkingDirectory $repoRoot `
        -Label "Generate Windows resource (.syso)"

    $ldFlagParts = @(
        "-H=windowsgui",
        "-s",
        "-w",
        "-X mole-desktop/internal/config.version=$appVersion"
    )
    if ($githubRepo -ne "") {
        $ldFlagParts += "-X mole-desktop/internal/config.githubRepo=$githubRepo"
    }
    if ($webhookUrl -ne "") {
        $ldFlagParts += "-X mole-desktop/internal/config.defaultWebhookURL=$webhookUrl"
    }
    $desktopLdFlags = $ldFlagParts -join " "

    $desktopCompiler = if ($Dev) { $goExe } else { $garbleExe }
    $desktopPrefixArgs = if ($Dev) { @("build") } else { @("-literals", "-tiny", "build") }
    $desktopOut = Join-Path $stageDir "MoleDesktop.exe"

    Invoke-NativeTool -Exe $desktopCompiler `
        -Arguments ($desktopPrefixArgs + @("-trimpath", "-ldflags=$desktopLdFlags", "-o", $desktopOut, "./cmd/mole-desktop")) `
        -WorkingDirectory $repoRoot `
        -Label "Compile MoleDesktop.exe"
}
finally {
    # Always restore placeholder manifest.json so git working tree stays clean.
    $utf8NoBom = [System.Text.UTF8Encoding]::new($false)
    [System.IO.File]::WriteAllText($manifestPath, $originalManifest, $utf8NoBom)
}

# Phase 3: Create Portable ZIP, Inno Setup installer, and SHA-256 checksums.txt
$zipPath = Join-Path $distDir "MoleDesktop-win64.zip"
Write-Host "[PACKAGE] Creating $zipPath"
Add-Type -AssemblyName System.IO.Compression.FileSystem
[System.IO.Compression.ZipFile]::CreateFromDirectory(
    $stageDir,
    $zipPath,
    [System.IO.Compression.CompressionLevel]::Optimal,
    $true
)

$issPath = Join-Path $PSScriptRoot "installer.iss"
Invoke-NativeTool -Exe $isccExe `
    -Arguments @(
        "/Qp",
        "/DAppVersion=$appVersion",
        "/DAppNumericVersion=$numericVersion",
        "/DSourceDir=$stageDir",
        "/DOutputDir=$distDir",
        "/DIconFile=$iconSrc",
        "/DLicenseFile=$licenseSrc",
        $issPath
    ) `
    -WorkingDirectory $PSScriptRoot `
    -Label "Compile Inno Setup installer (MoleDesktop-Setup.exe)"

$setupPath = Join-Path $distDir "MoleDesktop-Setup.exe"
if (-not (Test-Path -LiteralPath $setupPath -PathType Leaf)) {
    throw "Expected installer output not found: $setupPath"
}
if (-not (Test-Path -LiteralPath $zipPath -PathType Leaf)) {
    throw "Expected portable ZIP output not found: $zipPath"
}

$setupHash = Get-FileSha256LowerHex -FilePath $setupPath
$zipHash = Get-FileSha256LowerHex -FilePath $zipPath
$checksumLines = @(
    "$setupHash  MoleDesktop-Setup.exe",
    "$zipHash  MoleDesktop-win64.zip"
)
$checksumPath = Join-Path $distDir "checksums.txt"
[System.IO.File]::WriteAllText($checksumPath, ($checksumLines -join "`r`n") + "`r`n", [System.Text.UTF8Encoding]::new($false))

Write-Host ""
Write-Host "=== Release Artifacts Ready ==="
Write-Host "  Folder:    $stageDir"
Write-Host "  Portable:  $zipPath ($zipHash)"
Write-Host "  Installer: $setupPath ($setupHash)"
Write-Host "  Checksums: $checksumPath"
exit 0
