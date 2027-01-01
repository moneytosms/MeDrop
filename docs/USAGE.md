# MeDrop guide

Install MeDrop from the [README](../README.md#install) or the [download page](DOWNLOADS.md).

## Start

1. Open MeDrop. It asks **Receive files here?** Choose **Turn on**.
2. Do the same on your other device.
3. It stands on your desk within a moment. Click it.
4. Both screens show the same six-digit code. Check that they match, then choose
   **Yes, it's mine** or **Yes, it's someone else's**.

You do this once. Your own devices save files without asking. Someone else's device
asks every time.

Nothing there? Your screen shows a code. Scan it with MeDrop on the other device.
**Get MeDrop on it** shows how to install it there. A code from a phone with this version
can only be scanned by a device that has it too, so update both.

## Who can send to me

Click the choice at the top of the window:

- **Everyone nearby**: people nearby see this device. You accept each time.
- **My devices**: only devices you added can see it.
- **Off**: nothing can arrive.

You can still send in all three.

## Send

- Drag files onto a device.
- Drop them on the empty desk, or paste with Ctrl+V (Cmd+V on a Mac), then click who
  gets them. Ctrl+O (Cmd+O) picks files.
- Click a device for **Send files**, **Folder**, **Text** and **Clipboard**.
- From your file manager: right-click and **Send with MeDrop** on Linux, **Send to** >
  **MeDrop** on Windows. On a Mac, the **Share** button or right-click, **Share**,
  **MeDrop**, or **Quick Actions**, **Send with MeDrop**. If **MeDrop** is missing from
  Share, turn it on under **System Settings**, **General**, **Login Items &
  Extensions**, **Sharing**.

**Away, sends when back** means the device is off or out of reach. The files wait and
go when it returns. If something could not be sent, it comes back to your desk with the
reason and **Try again**.

## Receive

What arrives lies on your desk. Click it to see it in its folder. Drag it onto another
device to send it on. **All received** has the whole list. Hiding a row there keeps the
file.

Files from someone else wait for **Accept** or **Decline**.

Files save to your Downloads folder. Change that under **Settings**, **When something
arrives**.

If you cancel a send that already arrived, it says **Already delivered**. The file
stays on the other device.

## When you are not on the same Wi-Fi

Devices you added find each other over the internet too. The device then says **Ready,
over the internet**. Files go straight from one to the other.

- Both devices need MeDrop 1.1, and must have been on the same Wi-Fi once since
  installing it.
- Some networks, often at work or on mobile data, do not allow direct connections. Then
  the files wait until the devices are on the same network.
- To help devices find each other, MeDrop asks free public servers. They never get your
  files, but they see your internet address. [What they see](../SECURITY.md#sending-over-the-internet).
- Turn it off under **Settings**, **My devices, together**, **Send over the internet**.

**Two Android phones with no Wi-Fi in common**, or on one that keeps devices apart, such
as a college or guest network: touch them, or open **Add** on one and scan its code with
the other. If they cannot reach each other, one opens its own Wi-Fi and the other joins it.
This works for phones you already added, too, without a new code. The link stays while
MeDrop is open and closes after two minutes without use. Android 10 or later; Android asks
once for **Nearby devices**, or for **Location** up to Android 12.

With [Tailscale](https://tailscale.com) on both devices it works from anywhere, too.
When Tailscale has to relay, common on mobile data, sending is slow.

## A phone or tablet without MeDrop

This works for iPhones and iPads, and for a friend's phone.

1. Choose **Add device**, then **A phone without MeDrop**.
2. Scan the code with the phone's camera. The phone has to be on the same Wi-Fi, or,
   if you pick **Tailscale** under the code, on your Tailscale network.
3. Download the files you chose there, or send files back.

No Wi-Fi in common? On an Android phone pick **No Wi-Fi** under the code. Scan the first
code to join the phone's own Wi-Fi, then the second to open the page.

Once the phone has the page open, **Add files** or drop files on the sheet: they appear on
the phone without scanning again.

The page closes after 10 minutes without use. An iPhone or iPad can download up to
500 MB per file this way.

**LocalSend.** A device that runs the LocalSend app also stands on your desk, marked
**LocalSend**. Send to it like to any other. It always has to be accepted, on both sides.

## Copy here, paste there

Turn on **Shared clipboard** under **Settings**, **My devices, together**, on each device
you want in it. Text, links and pictures you copy on one can then be pasted on the others.
Only your own devices take part.

- It is off until you turn it on. Passwords that your password manager marks as private
  are left out. Any other password you copy is shared.
- On Android, open MeDrop and tap to take what was copied. Android does not let apps read
  the clipboard in the background.
- Linux needs `wl-clipboard` or `xclip`. It does not work on GNOME with Wayland.

## What each device is

The first time MeDrop starts it asks what to call the device, what it is and who can
send to it. A phone asks only for its name and whether to receive. You can change the kind later under **Settings**. It picks the drawing your
other devices show. A **Server**, **NAS** or **Raspberry Pi** also starts receiving from
your own devices, unless you already chose who can send.

On a computer without a clipboard, use the terminal:

```sh
share clipboard get                   # print the newest copy from your other devices
cat error.log | share clipboard put   # copy onto your other devices
```

The terminal app also puts copies from your other devices into the clipboard of the
computer you are sitting at, if your terminal supports it (OSC 52).

## A device's page

Click a device. Press Escape to go back.

- Click the name to change what it is called on this computer.
- **Change picture** sets the picture on its screen.
- **Whose is it** says whether it is yours or someone else's.
- **Kept in sync** lists folders kept the same with it.
- **Security code** shows the code to compare on both devices.
- **Remove** forgets the device. It asks once more first.

## Sync a folder

Use this to keep one folder the same on two computers. Changes go one way.

1. Open **Settings**, **Folders kept the same**, then **Sync a folder**.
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

The Android app is the same desk, in one column.

- Tap a device for **Send files**, **Photos**, **Text** and **Clipboard**.
- **Share** from any other app, choose MeDrop, then tap a device.
- **Several at once:** long-press a device, tap the others, then **Send to**. On the
  computer, drop or paste files on empty space and click each device in turn.
- What arrives saves to **Downloads/MeDrop**. Tap it to open it. Change the folder under
  **Settings**, **When something arrives**.
- The pill at the top shows who can send to you: **All**, **Mine** or **Off**. Change it
  under **Settings**, **Who can send to me**.
- **Add** finds new devices, scans a code, or shows a code for a phone without MeDrop.
- A phone receives while MeDrop's notification is showing. Android may stop it after
  about 6 hours in the background, until you open the app.
- **Stay ready after a restart** in **Settings** lets the phone receive without opening
  MeDrop first.

**Tap to send.** Hold two Android phones with MeDrop back to back. If you picked
something to share, it goes across, and otherwise you can choose files there. Phones
that do not know each other yet show each other's name: tap **Connect** on both. The other
is added as someone else's; change that on its page under **Whose is it**. Both need NFC turned on
and the screen unlocked. MeDrop must be open on one of them; it opens itself on the other.
**Settings**, **Where to touch phones** shows the spot on yours. If Android only gives a
guess, drag it to where it works best.

**Tap a phone without MeDrop.** Keep MeDrop open and hold the top of the other phone to
yours. It opens a page in its browser with the files you picked, where it can also send to
you. If you picked nothing yet, choose files once it is connected. If you shared a web
link to MeDrop, it opens that link instead. On an iPhone, tap the banner that appears at
the top. The other phone must be on the same Wi-Fi; on mobile data it cannot reach the
page. Several phones can tap the same page, and anyone who gets its link on that Wi-Fi
can use it until it closes.

**The send screen** shows who is connected, how far it is, and **Sent**. **Done** closes
the page and brings you back to where you were. A send to a device with MeDrop goes on
when you hide the screen.

**A sticker on your computer.** Open your computer's page on the phone and choose
**Set up a tap sticker**, then hold a blank NFC sticker to the phone. After that,
touching the sticker opens that computer, or sends it what you picked.

Copies made for sending are removed on their own. Ones that did not arrive stay for 7 days
so you can try again.

Android cannot read the list of devices in the Tailscale app. Add a Tailscale device
with a code once. After that it works like the others.

## Terminal app

The terminal tools are `share`, `shared`, `share-lan` and `share-pair`. See
[CLI-REFERENCE](CLI-REFERENCE.md) for every command.

```sh
share daemon start   # start MeDrop
share tui            # open the terminal app
```

The terminal app adds devices, sends and receives like the desktop app. Press S for
settings, and g for the code for a phone without MeDrop.

## When something is wrong

- **A device does not show up.** Open **Add device**, then **It isn't showing up?** It
  says what is connected and what to do. Both devices need the same Wi-Fi, or both need
  Tailscale. The other one must be set to **Everyone nearby**.
- **Still nothing on Linux.** Its firewall may block MeDrop. The other device can add it
  from its own side, or allow TCP port 49821 and UDP port 49822 on your home network.
- **Sending waits.** The other device is off or out of reach. The files go when it is
  back.
- **Two devices show different codes.** Choose **No**. Check that both are on the same
  network and start again.

More detail is in [SECURITY.md](../SECURITY.md).
