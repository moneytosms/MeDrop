# Opt-in tray launcher for the logged-in Windows user; does not start the daemon.
param(
    [Parameter(Mandatory = $true)][string]$Desktop,
    [string]$State,
    [switch]$Check
)
$ErrorActionPreference = 'Stop'
function Assert-Absolute([string]$Path) {
    if ($Path -notmatch '^[A-Za-z]:[\\/]' -or $Path -match '["\x00-\x1F]') {
        throw 'Use an absolute local drive path without control characters.'
    }
}
Assert-Absolute $Desktop
$Desktop = (Get-Item -LiteralPath $Desktop).FullName
if (!(Test-Path -LiteralPath $Desktop -PathType Leaf) -or [IO.Path]::GetExtension($Desktop) -ne '.exe') {
    throw 'Specify the absolute path of the Device Share desktop executable.'
}
if ($State) { Assert-Absolute $State }
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
if ($Check) {
    Write-Output 'Tray arguments and WinForms assembly validated; native tray UI was not opened.'
    exit 0
}

# Quote Windows argv exactly, including trailing backslashes within a quoted path.
function Quote-WindowsArgument([string]$Value) {
    return '"' + [regex]::Replace($Value, '(\\+)$', '$1$1') + '"'
}
$script:children = @()
function Open-DeviceShare([bool]$Quick) {
    $script:children = @($script:children | Where-Object {
        if ($_.HasExited) { $_.Dispose(); $false } else { $true }
    })
    if ($script:children.Count -ge 4) {
        [void][System.Windows.Forms.MessageBox]::Show('Close a sharing window before opening another.', 'Device Share')
        return
    }
    $info = New-Object System.Diagnostics.ProcessStartInfo
    $info.FileName = $Desktop
    $info.UseShellExecute = $false
    $arguments = @()
    if ($State) { $arguments += '--state ' + (Quote-WindowsArgument $State) }
    if ($Quick) { $arguments += '--quick-share' }
    $info.Arguments = $arguments -join ' '
    try { $script:children += [System.Diagnostics.Process]::Start($info) }
    catch { [void][System.Windows.Forms.MessageBox]::Show('Could not open the desktop window.', 'Device Share') }
}
$context = New-Object System.Windows.Forms.ApplicationContext
$menu = New-Object System.Windows.Forms.ContextMenuStrip
$quickItem = $menu.Items.Add('Quick Share')
$quickItem.Add_Click({ Open-DeviceShare $true })
$openItem = $menu.Items.Add('Open Device Share')
$openItem.Add_Click({ Open-DeviceShare $false })
$menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator)) | Out-Null
$quitItem = $menu.Items.Add('Quit Tray')
$quitItem.Add_Click({ $context.ExitThread() })
$tray = New-Object System.Windows.Forms.NotifyIcon
try {
    $tray.Icon = [System.Drawing.SystemIcons]::Application
    $tray.Text = 'Device Share'
    $tray.ContextMenuStrip = $menu
    $tray.Add_DoubleClick({ Open-DeviceShare $false })
    $tray.Visible = $true
    [System.Windows.Forms.Application]::Run($context)
} finally {
    $tray.Visible = $false
    $tray.Dispose()
    $menu.Dispose()
    $context.Dispose()
    foreach ($child in $script:children) { $child.Dispose() }
}
