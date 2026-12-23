# Opt-in tray launcher for the logged-in Windows user; does not start the daemon.
param(
    [Parameter(Mandatory = $true)][string]$Desktop,
    [string]$State,
    [string]$Hotkey,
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
    throw 'Specify the absolute path of the MeDrop desktop executable.'
}
if ($State) { Assert-Absolute $State }
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
# Only a user-supplied flag opts in. No passive event listener or key hook.
function Parse-DeviceShareHotkey([string]$Value) {
    $parts = $Value.ToLowerInvariant().Split('+')
    if ($parts.Count -ne 3 -or $parts[0] -cne 'ctrl') {
        throw 'Shortcut must be Ctrl+Alt or Ctrl+Shift with Space or F8–F11.'
    }
    $modifiers = switch -CaseSensitive ($parts[1]) {
        'alt' { 0x0003 }
        'shift' { 0x0006 }
        default { throw 'Unsupported shortcut modifiers.' }
    }
    $keys = @{'space'=0x20; 'f8'=0x77; 'f9'=0x78; 'f10'=0x79; 'f11'=0x7A}
    if (!$keys.ContainsKey($parts[2])) { throw 'Use Space or F8–F11; other keys are not supported.' }
    return @{Modifiers=[uint32]$modifiers; Key=[uint32]$keys[$parts[2]]}
}
$hotkeySpec = $null
if ($PSBoundParameters.ContainsKey('Hotkey')) {
    $hotkeySpec = Parse-DeviceShareHotkey $Hotkey
    $source = Join-Path $PSScriptRoot 'hotkey_windows.cs'
    Add-Type -Path $source -ReferencedAssemblies @([System.Windows.Forms.NativeWindow].Assembly.Location,
        [System.ComponentModel.Win32Exception].Assembly.Location, [System.Drawing.Icon].Assembly.Location)
}
if ($Check) {
    Write-Output 'Tray arguments and WinForms assembly validated; no tray window or global shortcut was registered.'
    exit 0
}

# Quote Windows argv exactly, including trailing backslashes within a quoted path.
function Quote-WindowsArgument([string]$Value) {
    return '"' + [regex]::Replace($Value, '(\\+)$', '$1$1') + '"'
}
$script:children = @()
function Open-DeviceShare([bool]$Quick, [bool]$Inbox = $false) {
    $script:children = @($script:children | Where-Object {
        if ($_.HasExited) { $_.Dispose(); $false } else { $true }
    })
    if ($script:children.Count -ge 4) {
        [void][System.Windows.Forms.MessageBox]::Show('Close a sharing window before opening another.', 'MeDrop')
        return
    }
    $info = New-Object System.Diagnostics.ProcessStartInfo
    $info.FileName = $Desktop
    $info.UseShellExecute = $false
    $arguments = @()
    if ($State) { $arguments += '--state ' + (Quote-WindowsArgument $State) }
    if ($Quick) { $arguments += '--quick-share' } elseif ($Inbox) { $arguments += '--open-inbox' }
    $info.Arguments = $arguments -join ' '
    try { $script:children += [System.Diagnostics.Process]::Start($info) }
    catch { [void][System.Windows.Forms.MessageBox]::Show('Could not open the desktop window.', 'MeDrop') }
}
# One bounded local command at a time. Poll process completion without blocking
# the tray UI; no arbitrary menu text becomes an argument.
$script:control = $null
$script:controlKind = ''
$script:controlDeadline = [DateTime]::UtcNow
$script:lastQuery = [DateTime]::MinValue
$script:snapshot = $null
function Test-Hex64([object]$Value) {
    return ($Value -is [string] -and $Value.Length -eq 64 -and $Value -cmatch '^[a-f0-9]{64}$')
}
function Test-Count([object]$Value) {
    return (($Value -is [int] -or $Value -is [long]) -and $Value -ge 0 -and $Value -le 10000)
}
function Test-TrayStatus([object]$Value) {
    if ($null -eq $Value -or $Value.daemon_online -isnot [bool]) { return $false }
    if ($null -ne $Value.transfers) {
        foreach ($key in @('active','queued','paused','recent_finished')) {
            if (!(Test-Count $Value.transfers.$key)) { return $false }
        }
    }
    if ($null -ne $Value.pending_incoming -and !(Test-Count $Value.pending_incoming)) { return $false }
    if ($null -ne $Value.pause_target) {
        $target = $Value.pause_target
        if ($target.display_peer -isnot [string] -or $target.display_peer.Length -lt 1 -or $target.display_peer.Length -gt 1024 -or
            $target.display_peer -match '[^ -~]' -or !(Test-Hex64 $target.fingerprint) -or !(Test-Hex64 $target.revision)) { return $false }
    }
    if (!$Value.daemon_online -and ($null -ne $Value.transfers -or $null -ne $Value.pending_incoming -or $null -ne $Value.pause_target)) { return $false }
    return $true
}
function Start-LocalControl([string]$Kind, [string[]]$ControlArgs, [int]$Timeout) {
    if ($null -ne $script:control) { return $false }
    $info = New-Object System.Diagnostics.ProcessStartInfo
    $info.FileName = $Desktop
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $arguments = @()
    if ($State) { $arguments += '--state ' + (Quote-WindowsArgument $State) }
    $arguments += $ControlArgs
    $info.Arguments = $arguments -join ' '
    try {
        $script:control = [System.Diagnostics.Process]::Start($info)
        $script:controlKind = $Kind
        $script:controlDeadline = [DateTime]::UtcNow.AddSeconds($Timeout)
        $pauseItem.Enabled = $false
        return $true
    } catch { $script:control = $null; return $false }
}
function Render-TrayStatus([object]$Value) {
    $script:snapshot = $Value
    $statusItem.Text = if ($null -ne $Value -and $Value.daemon_online) { 'Daemon online' } else { 'Daemon unavailable' }
    $transfersItem.Text = if ($null -ne $Value.transfers) {
        'Active {0} · Queued {1} · Paused {2} · Finished (created last 24h) {3}' -f $Value.transfers.active, $Value.transfers.queued, $Value.transfers.paused, $Value.transfers.recent_finished
    } else { 'Transfers unavailable' }
    $incomingItem.Text = if ($null -ne $Value.pending_incoming) {
        'Pending incoming approvals: ' + $Value.pending_incoming
    } else { 'Incoming requests unavailable' }
    $pauseItem.Enabled = ($null -ne $Value.pause_target)
}
function Refresh-TrayStatus {
    if ($null -ne $script:control) { return }
    $script:lastQuery = [DateTime]::UtcNow
    if (!(Start-LocalControl 'status' @('--tray-status') 7)) { Render-TrayStatus $null }
}
function Review-TrayPause {
    if ($null -ne $script:control -or $null -eq $script:snapshot.pause_target) { return }
    $target = $script:snapshot.pause_target
    $message = "Pause this exact automatic clipboard target?
$($target.display_peer)
Full fingerprint: $($target.fingerprint)
Pending automatic offers are cancelled; retrieved text cannot be recalled. Manual offers are unchanged."
    $answer = [System.Windows.Forms.MessageBox]::Show($message, 'MeDrop', [System.Windows.Forms.MessageBoxButtons]::YesNo,
        [System.Windows.Forms.MessageBoxIcon]::Question, [System.Windows.Forms.MessageBoxDefaultButton]::Button2)
    if ($answer -ne [System.Windows.Forms.DialogResult]::Yes -or $null -ne $script:control) { return }
    if (!(Test-Hex64 $target.fingerprint) -or !(Test-Hex64 $target.revision) -or
        !(Start-LocalControl 'pause' @('--tray-pause','--tray-pin',$target.fingerprint,'--tray-revision',$target.revision) 17)) {
        [void][System.Windows.Forms.MessageBox]::Show('Pause unconfirmed; refresh status and review again.', 'MeDrop')
    }
}
function Check-LocalControl {
    if ($null -eq $script:control) {
        if (([DateTime]::UtcNow - $script:lastQuery).TotalSeconds -ge 15) { Refresh-TrayStatus }
        return
    }
    $process = $script:control
    $kind = $script:controlKind
    if (!$process.HasExited -and [DateTime]::UtcNow -lt $script:controlDeadline) { return }
    $value = $null
    $pauseConfirmed = $false
    try {
        if (!$process.HasExited) { $process.Kill() }
        elseif ($process.ExitCode -eq 0) {
            $raw = $process.StandardOutput.ReadToEnd()
            if ($raw.Length -le 32768) {
                if ($kind -eq 'pause') { $pauseConfirmed = ($raw.Trim() -ceq '{"state":"paused"}') }
                else { $value = $raw | ConvertFrom-Json }
            }
        }
    } catch { $value = $null }
    finally { $process.Dispose(); $script:control = $null }
    if ($kind -eq 'status') {
        if (Test-TrayStatus $value) { Render-TrayStatus $value } else { Render-TrayStatus $null }
    } elseif ($kind -eq 'pause') {
        if (!$pauseConfirmed) {
            [void][System.Windows.Forms.MessageBox]::Show('Pause unconfirmed; refresh status and review again.', 'MeDrop')
        }
        Refresh-TrayStatus
    }
}
$context = New-Object System.Windows.Forms.ApplicationContext
$menu = New-Object System.Windows.Forms.ContextMenuStrip
$statusItem = $menu.Items.Add('Querying local daemon…'); $statusItem.Enabled = $false
$transfersItem = $menu.Items.Add('Transfers unavailable'); $transfersItem.Enabled = $false
$incomingItem = $menu.Items.Add('Incoming requests unavailable'); $incomingItem.Enabled = $false
$menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator)) | Out-Null
$quickItem = $menu.Items.Add('Quick Share')
$quickItem.Add_Click({ Open-DeviceShare $true })
$openItem = $menu.Items.Add('Open transfers')
$openItem.Add_Click({ Open-DeviceShare $false })
$inboxItem = $menu.Items.Add('Open Inbox')
$inboxItem.Add_Click({ Open-DeviceShare $false $true })
$pauseItem = $menu.Items.Add('Pause automatic clipboard target…'); $pauseItem.Enabled = $false
$pauseItem.Add_Click({ Review-TrayPause })
$refreshItem = $menu.Items.Add('Refresh status')
$refreshItem.Add_Click({ Refresh-TrayStatus })
$menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator)) | Out-Null
$quitItem = $menu.Items.Add('Quit Tray')
$quitItem.Add_Click({ $context.ExitThread() })
$timer = New-Object System.Windows.Forms.Timer
$timer.Interval = 500
$timer.Add_Tick({ Check-LocalControl })
$tray = New-Object System.Windows.Forms.NotifyIcon
$hotkeyHandle = $null
$trayIcon = $null
if ($null -ne $hotkeySpec) {
    $hotkeyItem = $menu.Items.Add('Quick Share shortcut not registered')
    $hotkeyItem.Enabled = $false
}
try {
    try { $trayIcon = [System.Drawing.Icon]::ExtractAssociatedIcon($Desktop) } catch { $trayIcon = $null }
    if ($null -ne $trayIcon) { $tray.Icon = $trayIcon } else { $tray.Icon = [System.Drawing.SystemIcons]::Application }
    $tray.Text = 'MeDrop'
    $tray.ContextMenuStrip = $menu
    $tray.Add_DoubleClick({ Open-DeviceShare $false })
    $tray.Visible = $true
    if ($null -ne $hotkeySpec) {
        try {
            $hotkeyHandle = New-Object DeviceShareQuickHotkey -ArgumentList $hotkeySpec.Modifiers,$hotkeySpec.Key
            $hotkeyHandle.add_Pressed({ Open-DeviceShare $true })
            $hotkeyItem.Text = 'Shortcut registered: ' + $Hotkey
        } catch {
            if ($null -ne $hotkeyHandle) { $hotkeyHandle.Dispose(); $hotkeyHandle = $null }
            $hotkeyItem.Text = 'Shortcut unavailable; choose another'
            [void][System.Windows.Forms.MessageBox]::Show('Could not register that shortcut. It may conflict with another application or system binding. Tray remains available; quit and launch with another supported combination.', 'MeDrop')
        }
    }
    Refresh-TrayStatus
    $timer.Start()
    [System.Windows.Forms.Application]::Run($context)
} finally {
    $timer.Stop()
    $timer.Dispose()
    if ($null -ne $hotkeyHandle) { $hotkeyHandle.Dispose() }
    if ($null -ne $script:control) { try { if (!$script:control.HasExited) { $script:control.Kill() } } catch {}; $script:control.Dispose() }
    $tray.Visible = $false
    $tray.Dispose()
    if ($null -ne $trayIcon) { $trayIcon.Dispose() }
    $menu.Dispose()
    $context.Dispose()
    foreach ($child in $script:children) { $child.Dispose() }
}
