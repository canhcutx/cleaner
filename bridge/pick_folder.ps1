# Mole Desktop - Native Folder Picker Bridge
# Must be invoked with -STA so System.Windows.Forms.FolderBrowserDialog runs safely.

#Requires -Version 5.1
[CmdletBinding()]
param(
    [string]$Title = "Select folder",
    [string]$InitialDir = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)

function ConvertTo-MoleSafeJson {
    param([Parameter(Mandatory)]$Value, [int]$Depth = 5)
    $json = ConvertTo-Json -InputObject $Value -Depth $Depth -Compress
    return [regex]::Replace($json, '[^\x00-\x7F]', { param($m) '\u{0:x4}' -f [int][char]$m.Value })
}

Add-Type -AssemblyName System.Windows.Forms

$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.Description = $Title
$dialog.ShowNewFolderButton = $true
if (-not [string]::IsNullOrWhiteSpace($InitialDir) -and (Test-Path -LiteralPath $InitialDir)) {
    $dialog.SelectedPath = $InitialDir
}

$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.StartPosition = [System.Windows.Forms.FormStartPosition]::CenterScreen
$owner.ShowInTaskbar = $false

try {
    $res = $dialog.ShowDialog($owner)
    if ($res -eq [System.Windows.Forms.DialogResult]::OK -and -not [string]::IsNullOrWhiteSpace($dialog.SelectedPath)) {
        $payload = [ordered]@{
            path      = [string]$dialog.SelectedPath
            cancelled = $false
        }
    }
    else {
        $payload = [ordered]@{
            path      = ""
            cancelled = $true
        }
    }
    [Console]::Out.WriteLine("@@MOLE_RESULT@@" + (ConvertTo-MoleSafeJson -Value $payload))
}
finally {
    $dialog.Dispose()
    $owner.Dispose()
}
exit 0
