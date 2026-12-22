# Safe parser and helper compilation checks; never register a shortcut.
param([Parameter(Mandatory=$true)][string]$Desktop)
$ErrorActionPreference = 'Stop'
$PowerShell = Join-Path $PSHOME 'powershell.exe'
$Tray = Join-Path $PSScriptRoot 'windows.ps1'
& $PowerShell -NoProfile -STA -File $Tray -Desktop $Desktop -Check
if ($LASTEXITCODE -ne 0) { throw 'default tray check failed' }
foreach ($hotkey in @('ctrl+alt+space','ctrl+shift+f8','ctrl+alt+f11')) {
    & $PowerShell -NoProfile -STA -File $Tray -Desktop $Desktop -Hotkey $hotkey -Check
    if ($LASTEXITCODE -ne 0) { throw 'valid tray shortcut rejected' }
}
foreach ($invalid in @('space','alt+space','win+shift+space','ctrl+alt+f12','ctrl+shift+a','ctrl+alt+space+space')) {
    & $PowerShell -NoProfile -STA -File $Tray -Desktop $Desktop -Hotkey $invalid -Check
    if ($LASTEXITCODE -eq 0) { throw 'invalid tray shortcut accepted' }
}
Write-Output 'Windows tray shortcut argument/compilation checks passed; registration was not tested.'
