# Mole Desktop - SHA-256 Integrity Manifest Generator
# Computes lowercase SHA-256 digests for every file under bin/ and engine/
# and writes internal/security/manifest.json in UTF-8 (without BOM).

#Requires -Version 5.1
[CmdletBinding()]
param(
    [string]$AppRoot = "",
    [string]$OutputPath = "",
    [string[]]$SubDirs = @("bin", "engine")
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $PSScriptRoot
if ([string]::IsNullOrWhiteSpace($AppRoot)) {
    $AppRoot = Join-Path $repoRoot "dist\MoleDesktop"
}
if ([string]::IsNullOrWhiteSpace($OutputPath)) {
    $OutputPath = Join-Path $repoRoot "internal\security\manifest.json"
}

$resolvedRoot = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($AppRoot)
if (-not (Test-Path -LiteralPath $resolvedRoot -PathType Container)) {
    throw "Staging AppRoot directory not found: $resolvedRoot"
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

$entries = @{}
$rootPrefix = $resolvedRoot.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar

foreach ($subDir in $SubDirs) {
    $cleanSub = $subDir.Trim('\', '/')
    if ([string]::IsNullOrWhiteSpace($cleanSub)) {
        continue
    }
    $targetDir = Join-Path $resolvedRoot $cleanSub
    if (-not (Test-Path -LiteralPath $targetDir -PathType Container)) {
        throw "Expected asset directory '$cleanSub' was not found under $resolvedRoot"
    }

    $files = @(Get-ChildItem -LiteralPath $targetDir -Recurse -File)
    if ($files.Count -eq 0) {
        throw "Expected at least one file under $targetDir"
    }

    foreach ($file in $files) {
        $full = [IO.Path]::GetFullPath($file.FullName)
        if (-not $full.StartsWith($rootPrefix, [System.StringComparison]::OrdinalIgnoreCase)) {
            throw "File '$full' is outside AppRoot '$resolvedRoot'"
        }
        $relKey = $full.Substring($rootPrefix.Length).Replace('\', '/')
        $entries[$relKey] = Get-FileSha256LowerHex -FilePath $full
    }
}

if ($entries.Count -eq 0) {
    throw "No files collected for integrity manifest."
}

$sortedKeys = @($entries.Keys | Sort-Object { $_ })
$orderedFiles = [ordered]@{}
foreach ($key in $sortedKeys) {
    $orderedFiles[$key] = $entries[$key]
}

$manifest = [ordered]@{
    generated_at = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
    files        = $orderedFiles
}

$outFull = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
$outDir = Split-Path -Parent $outFull
if (-not (Test-Path -LiteralPath $outDir -PathType Container)) {
    New-Item -ItemType Directory -Path $outDir -Force | Out-Null
}

$jsonText = (ConvertTo-Json -InputObject $manifest -Depth 5) + "`n"
$utf8NoBom = [System.Text.UTF8Encoding]::new($false)
[System.IO.File]::WriteAllText($outFull, $jsonText, $utf8NoBom)

Write-Host "[MANIFEST] Wrote $($orderedFiles.Count) file hashes to $outFull"
