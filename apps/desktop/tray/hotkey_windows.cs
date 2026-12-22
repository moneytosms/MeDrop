using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Windows.Forms;

// A single opt-in Win32 registration, never a global keyboard hook.
// The message-only window receives only the registered WM_HOTKEY.
public sealed class DeviceShareQuickHotkey : NativeWindow, IDisposable
{
    private const int ID = 1;
    private const int WM_HOTKEY = 0x0312;
    private const uint MOD_NOREPEAT = 0x4000;
    private readonly uint modifiers;
    private readonly uint key;
    private bool registered;

    [DllImport("user32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool RegisterHotKey(IntPtr window, int id, uint modifiers, uint key);

    [DllImport("user32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool UnregisterHotKey(IntPtr window, int id);

    public event EventHandler Pressed;

    public DeviceShareQuickHotkey(uint modifiers, uint key)
    {
        // CTRL+ALT or CTRL+SHIFT, Space or F8–F11. F12 is debugger-reserved.
        if ((modifiers != 0x0003 && modifiers != 0x0006) ||
            (key != 0x20 && (key < 0x77 || key > 0x7A)))
            throw new ArgumentException("Unsupported Device Share shortcut.");
        this.modifiers = modifiers;
        this.key = key;
        var parameter = new CreateParams();
        parameter.Caption = "Device Share registered shortcut";
        parameter.Parent = new IntPtr(-3); // HWND_MESSAGE
        CreateHandle(parameter);
        if (!RegisterHotKey(Handle, ID, modifiers | MOD_NOREPEAT, key))
        {
            int error = Marshal.GetLastWin32Error();
            DestroyHandle();
            throw new Win32Exception(error, "Could not register the shortcut.");
        }
        registered = true;
    }

    protected override void WndProc(ref Message message)
    {
        if (registered && message.Msg == WM_HOTKEY && message.WParam.ToInt64() == ID)
        {
            uint packed = unchecked((uint)message.LParam.ToInt64());
            if (((packed & 0xFFFF) & ~MOD_NOREPEAT) == modifiers && (packed >> 16) == key)
            {
                EventHandler handler = Pressed;
                if (handler != null)
                {
                    try { handler(this, EventArgs.Empty); }
                    catch { MessageBox.Show("Could not open Quick Share.", "Device Share"); }
                }
                return;
            }
        }
        base.WndProc(ref message);
    }

    public void Dispose()
    {
        if (registered)
        {
            registered = false;
            UnregisterHotKey(Handle, ID);
        }
        if (Handle != IntPtr.Zero)
            DestroyHandle();
    }
}
