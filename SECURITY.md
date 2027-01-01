# Security

MeDrop has not had an independent security audit yet.

## What MeDrop does

- **No account, no cloud.** Files go directly from one of your devices to
  another. Nothing is uploaded to a server, and there is no telemetry. To find
  your devices on other networks, MeDrop asks free public servers. See
  [Sending over the internet](#sending-over-the-internet).
- **Update check.** Once a day the desktop and Android apps ask GitHub for the
  latest version number. GitHub sees your IP address; nothing about your device
  or files is sent. **Check for updates** in settings turns it off. **Check now**
  asks once.
- **Installing an update.** Only when you choose **Update**, MeDrop downloads the new
  version from its GitHub releases and compares it with the checksums published there.
  That catches a damaged download, not a hijacked GitHub account: the computer apps
  are not signed by a publisher your system knows. Android refuses an update that is
  signed with another key, and always asks you first.
- **Trust is explicit.** A name, an IP address, a network name or a
  Tailscale membership never proves who a device is. Two devices trust each
  other after both show the same six-digit code and you choose **Mine** or
  **Someone else's**. Compare codes only on screens you can see.
- **Encrypted.** Devices talk over TLS 1.3. Each device checks the other's
  certificate against the one it saved when you paired.
- **Local control stays local.** The desktop app and terminal talk to MeDrop on
  this computer only, with a private token.

## Receiving

- **Who can send to me** has three choices. **Everyone nearby** shows this
  device's name to the network, and you accept each time. **My devices** serves
  only devices you added; anyone else finds an open port that refuses them and
  gives no name. **Off** opens no port to other devices, except UDP 49822 and
  53317 while a home screen is open, to hear who is near.
- MeDrop listens only on private IPv4 addresses of Wi-Fi, Ethernet, hotspots and
  Tailscale (100.64.0.0/10). Other VPN tunnels, public and IPv6 addresses are
  not listened on.
- Public Wi-Fi is not an exception: a private address there is still listened on.
  Choose **My devices** or **Off** on a network you do not trust.
- Two Android phones that cannot reach each other can use Wi-Fi Direct: one opens a
  network with a random name and password, which is only in the code on its screen or
  worked out from the touch. Being on it gives no trust: pairing, pinned certificates
  and encryption stay the same. Anyone who photographs the code can join that
  network until it closes, two minutes after its last use, and is treated like anyone
  else on a Wi-Fi.
- After a touch there are no digits to compare. Both phones got the other's certificate
  fingerprint over NFC, a few centimetres away, and a pairing counts as the touched phone
  only under that fingerprint. Each person still taps **Connect**, and the other phone is
  added as someone else's, so it asks before sending anything. A pairing under any other
  fingerprint shows the digits. Someone who relays NFC between two phones without either
  noticing could stand in between; compare digits with **Add** if that worries you.
- Before pairing, a device answers only the pairing steps and a request for
  its name and type. That request needs **Everyone nearby** and is rate limited.
- Your own devices save files without asking. Files from anyone else wait
  for you to accept. An accept covers that sender's whole transfer. The
  prompt shows only the first file name.

## Files and text

- Received filenames, text and links are untrusted. MeDrop never runs a
  received file and never opens a received link on its own.
- MeDrop never overwrites a file unless you choose **Replace** under
  **Settings > Receiving**. Otherwise it keeps both or skips.
- A file of 16 MiB or more is saved to its final place only after its
  whole-file SHA-256 matches the digest the sender sent.
- A file row disappears when its saved file is gone. Hiding a row never
  deletes the file.

## Nearby devices and Tailscale

- Nearby devices are hints. Their names come from their own answers and are
  not trusted until you pair.
- While a home screen is open, MeDrop looks for other MeDrop devices. It calls
  out on UDP port 49822, and asks up to 254 addresses on each of up to three
  local networks, on port 49821. It does not look when no home screen is open, except
  that with **Everyone nearby** on it greets the online devices on your Tailscale
  network when it starts, or when its network or this setting changes. It nudges
  them once more when it stops or is switched to **Off**.
- With **Everyone nearby** on, it answers those calls with the name shown in
  MeDrop and the kind of device. The answer carries no key and no computer name.
- Devices on your Tailscale network are listed by name. MeDrop contacts only
  the online ones, and a listed device is never trusted until you pair with it.

## Folder sync

- A folder syncs only when the receiving device has allowed it with a grant.
  Changes go one way.
- Deleting files on the receiving side is off unless the receiver allows it.
- Starting or widening a sync always asks for a yes first.

## Clipboard

- **Shared clipboard** is off until you turn it on. While it is on, a computer
  watches its clipboard, and what you copy goes to your own devices that turned
  it on too, never to someone else's.
- It is kept in memory only and never saved, and a copy older than two minutes is
  not sent. Nothing is sent from a locked screen, as far as MeDrop can tell.
- It leaves out files, and copies that a password manager marks as private. An
  unmarked password looks like any other text and is shared. Turn it off if that
  matters to you.
- Android lets an app read the clipboard only while it is open, so MeDrop does
  nothing with it in the background there.

## Sending over the internet

When this is on and you have a paired device, MeDrop keeps a connection to up to
three public introduction servers, so your devices can find each other on
different networks. Files never go through these servers. They travel directly
between your two devices, encrypted, and each device checks the other's exact
certificate, as on Wi-Fi.

- An introduction server sees your IP address, when you are connected, when
  messages pass, sealed messages of one fixed size, and random labels that change
  every day. It can see that two IP addresses use the same label, so it can tell
  that they belong together. A connection that stays open past midnight lets it
  link one day to the next.
- Anyone else can ask these servers for the sealed messages and labels, but does
  not get IP addresses from them.
- Two address servers, run by Cloudflare and Google, see your IP address and that
  you asked for it. Your internet provider sees that you contact these servers,
  and the address and amount of encrypted traffic between your devices.
- Your paired device learns your public IP address and your address on your own
  network.
- None of the servers can read names, device identities, file names or content, or
  connect to your device in place of a paired one. They can refuse, delay or drop
  introductions, and then sending waits.
- With the switch off, or with nothing paired, MeDrop contacts none of them.
  Removing or blocking a device cuts it off at once and deletes the secret the two
  shared.

The servers are listed in [servers.go](internal/remote/servers.go).

## Phones without MeDrop

**Send to a phone without the app** opens a page on your Wi-Fi and shows a code to
scan. The page closes when you close it, or after 10 minutes without use, and
belongs to the first browser that opens it. The Android app, when NFC is on, lets up
to 16 browsers use one page so that several phones can tap it: anyone who gets that
link on the same Wi-Fi, including from a photo of the code, can download the offered
files and ask to send until the page closes.

With NFC on and MeDrop on the screen, a phone that touches yours gets such a page,
empty unless you picked files. It closes after a minute if nobody opens it. When
MeDrop is closed, a touch from another phone's MeDrop opens it on yours; that shares
nothing and trusts nobody.

- File names and content are encrypted with a key that is only in the code, so
  someone who listens on the same Wi-Fi cannot read them.
- The page itself is plain HTTP, because a phone shows a frightening warning for
  anything else. Someone who can take over the Wi-Fi, such as the owner of a fake
  hotspot, can replace the page and read the key. Do not use it on a network you do
  not trust.
- Files from that phone wait for you to accept them and never replace a file.

## LocalSend

MeDrop can send to and receive from the LocalSend app on the same network. It is
visible to LocalSend only with **Everyone nearby** on.

- LocalSend has no pairing, so the name shown is whatever that device claims.
  MeDrop always asks, whoever it says it is, and never treats it as yours.
- Transfers use HTTPS. MeDrop refuses LocalSend devices that have encryption
  turned off.

## Browser links (terminal)

- A temporary browser link is plain HTTP and works only on this computer by default.
- For another device, use HTTPS with a certificate that device already trusts.
  Do not bypass browser certificate warnings.

## Your data

- MeDrop keeps its settings, keys and queue in the state folder (see
  [CLI-REFERENCE](docs/CLI-REFERENCE.md#files-on-disk)). Keep that folder private.
  Do not share it or attach it to bug reports, because it contains your keys.
- Uninstalling MeDrop from a computer does not delete your settings or received
  files. Uninstalling the Android app deletes its app data. Files saved to
  Downloads/MeDrop stay.

## Reporting a problem

Report security problems to the maintainer privately, not in a public issue.
Do not include real device names, keys, addresses or file contents. Include the
version, your operating system and the steps to reproduce the problem.
