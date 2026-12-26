# MeDrop guide

Install MeDrop from the [README](../README.md#install) or the [download page](DOWNLOADS.md).

## Start

1. Open MeDrop. The name you gave this device is at the top. Click it to use
   another one in MeDrop.
2. Leave **Receiving** on. It lets your other devices find this one.
3. Do the same on your other devices.

Receiving only listens on your private Wi-Fi, Ethernet and Tailscale
addresses. Turn it off and no device can reach this one.

## Connect two devices

1. Click **Add device**. Nearby devices show up here.
2. Click the device you want. If nothing is nearby, scan its code with the other device.
3. Both screens show the same six-digit code. Check that they match.
4. Pick **Mine** for your own device, or **Someone else's**.

Your own devices save files without asking. Someone else's device asks
every time.

With no devices yet, the home screen lists what is nearby and shows a code to
scan with MeDrop on your other device. **Get MeDrop on it** gives the step for
a device without MeDrop. Pick **Android**, **Mac or Linux**, or **Windows**.
Android gets a web address to open in its browser. A computer gets a command to
paste into Terminal or PowerShell. **Copy** copies it. If receiving is off, the
code is replaced by **Turn on receiving**.

**Tailscale.** Devices on your Tailscale network show under **Nearby and on
Tailscale**. A device without MeDrop shows as "needs MeDrop". Click it to see
the install command for it.

## Send files

On the home screen:

- Drag files onto a device.
- Click a device, then **Files**, **Folder** or **Text** on its page.
- Press Ctrl+V (Cmd+V on a Mac) to send copied text or files, or Ctrl+O (Cmd+O)
  to pick files. Then choose who gets them.
- On Linux, right-click a file in your file manager and choose **Send with MeDrop**.
  On Windows, right-click the file, choose **Send to**, then **MeDrop**. On a
  Mac, use the Services menu. Turn the menu on or off under **Settings > General**,
  **Right-click menu**.

When you have held files, press Enter on a device to send. Press Escape to let
go of them.

A card shows what is happening: **Ready**, **Sending, 12 s left**, **Sent**,
or the problem in red. **Away, sends when back** means the device is off or
out of reach. MeDrop keeps the files and sends them when it returns.

A send in progress can be cancelled on the device page. A failed send there
shows **Try again**.

## Receive files

Files from your own devices save to your Downloads folder by themselves.
Files from other people wait for you to accept them.

The **Received** column lists what came in:

- Click a row to open the file. Text copies when you click it.
- Hover over a row and click the x to hide it. Hiding never deletes the file.
- Click **Clear** to hide every row.
- After you hide rows, **Undo** brings them back for six seconds.

A row disappears when its file has been moved or deleted.

To change where files go, or what happens when a file already exists, open
**Settings > Receiving**.

## Device page

Open a device's page from its card. Press Escape to go back.

- **Change picture** sets the picture on the device's screen.
  **Use my wallpaper** goes back to your computer's wallpaper. It only shows
  when you have chosen a picture.
- Click the name to rename the device on this computer. Renaming changes only
  what you see here. The device keeps its own name.
- **Send files**, **Folder**, **Text** and **Clipboard**. Clipboard sends
  whatever you copied last.
- **Whose is it** says if the device is yours or someone else's.
- **Security code** shows the code to compare on both devices.
- **Remove** forgets the device. It asks once more before it does.

Drop files on the page to send them to that device.

## Settings

Settings is one page with these sections:

- **General**: this device's name and picture, Receiving, where files go,
  whether your devices see your wallpaper, notifications, starting at login,
  the right-click menu, and appearance (system, light or dark).
- **Receiving**: what to do when a file already exists (keep both, skip or
  replace), and hidden items. Hidden items come back with **Restore**.
- **Sync folders**: folders kept the same on two computers. See below.
- **Connection**: the list of Wi-Fi, Tailscale and Receiving with their status.
  Use **Check again** after you change a network. Below it are the address
  (automatic or one you choose), this device's security code, and
  **Restart MeDrop**.
- **About**: the version, the website, the licence and **Quit**.

Clipboard has no section. Use the **Clipboard** button on a device's page to
send what you copied. Received text copies with one click.

## Sync a folder

Use this to keep one folder the same on two computers. Changes go one way.

1. Open **Settings > Sync folders**, then **Sync a folder**.
2. Choose **Send to** a device to send a folder from this computer. Choose
   **Save here** to keep a folder from another computer here.
3. Pick the device and the folder. Pick **Keep in sync** or **Sync once**, then
   press **Start**.

With **Send to**, MeDrop asks the other computer. The request appears there as
"Wants to keep ... in sync here". The person at that computer picks the folder
to save in, then presses **Allow** or **Not now**. The sync starts once it is
allowed. If the other device is a phone or an older MeDrop, MeDrop shows the
exact step to take there.

Each folder shows its status in plain words, such as "Up to date, 2 min ago".
Deleting files on the other side is off unless the other computer allows it.

The terminal app can sync too. See [CLI-REFERENCE](CLI-REFERENCE.md#sync).

## On your phone

The Android app has the same home screen, device pages and Settings, in one column.

- **Photos** sends several pictures from your gallery.
- **Share** from another app, then pick a device. Send to several devices in
  one step.
- A file from another device saves to **Downloads/MeDrop** when it is complete.
  Its row stays in the app, and tapping it opens the file. A copy that fails
  shows **Couldn't save** with **Try again**.
- Swipe or long-press a row to hide it. **Clear** hides every row. **Undo**
  appears for a few seconds.
- Notifications open the file or the request they are about.
- The phone's picture is a two-tone image made from your wallpaper colors.
  Choose a photo to use your own.
- Settings open from the top of the home screen. **Hidden items**,
  **Connection** and **About** open their own pages.

Pairing on the phone uses the same six-digit code. On the Connection page you
can also pair by QR code.

Android cannot read the list of devices in the Tailscale app. Use a QR code, a
private address, or a MagicDNS name for a Tailscale device.

## Terminal app

The terminal tools are `share`, `shared`, `share-lan` and `share-pair`. See
[CLI-REFERENCE](CLI-REFERENCE.md) for every command.

```sh
share daemon start   # start MeDrop
share tui            # open the terminal app
```

The terminal app pairs, sends and receives with the same devices. The
clipboard tools (offer, pull, history and file requests) live only in the
terminal app.

## When something is wrong

- **A device does not show up.** Check that both devices are on the same
  Wi-Fi, or both on Tailscale. Check that Receiving is on on both.
  Open **Settings > Connection** and press **Check again**.
- **Sending waits.** The other device is off or out of reach. The send
  continues when it is back. Nothing is lost.
- **Two devices show different codes.** Do not pair. Check that both are on
  the same network and start pairing again.

More detail is in [SECURITY.md](../SECURITY.md).
