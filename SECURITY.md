# Security

MeDrop has not had an independent security audit yet.

## What MeDrop does

- **No account, no cloud.** Files go directly from one of your devices to
  another. Nothing is uploaded to a server, and there is no telemetry.
- **Trust is explicit.** A name, an IP address, a network name or a
  Tailscale membership never proves who a device is. Two devices trust each
  other after both show the same six-digit code and you choose **Mine** or
  **Someone else's**. Compare codes only on screens you can see.
- **Encrypted.** Devices talk over TLS 1.3. Each device checks the other's
  certificate against the one it saved when you paired.
- **Local control stays local.** The desktop app and terminal talk to MeDrop on
  this computer only, with a private token.

## Receiving

- Receiving is one switch. When it is on, MeDrop listens only on private IPv4
  addresses of Wi-Fi, Ethernet and Tailscale (100.64.0.0/10). Other VPN
  tunnels, public and IPv6 addresses are not used.
- Public Wi-Fi is not an exception: a private address there is still listened on.
  Turn Receiving off when you are on a network you do not trust.
- When Receiving is off, no port is open to other devices.
- Before pairing, a device answers only the pairing steps and a request for
  its name and type. That request needs Receiving on and is rate limited.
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
- While a home screen is open, MeDrop looks for other MeDrop devices. It asks
  up to 254 addresses on each of up to three local networks, on port 49821. It
  does not look when no home screen is open.
- Devices on your Tailscale network are listed by name. MeDrop contacts only
  the online ones, and a listed device is never trusted until you pair with it.

## Folder sync

- A folder syncs only when the receiving device has allowed it with a grant.
  Changes go one way.
- Deleting files on the receiving side is off unless the receiver allows it.
- Starting or widening a sync always asks for a yes first.

## Clipboard

- Clipboard sending is something you do: you press **Clipboard** on a device
  page, or use the terminal clipboard tools. MeDrop does not watch your
  clipboard.
- The clipboard is not a secret filter. Do not send passwords or keys.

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
