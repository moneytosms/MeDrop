# Security model

This source is not an independently audited production release.

- An IP address, DNS name, mDNS advertisement, or VPN membership is never
  proof of device identity. Establish trust explicitly and compare full
  fingerprints through a separate trusted channel.
- Use established TLS 1.3 and OS randomness without custom encryption. Protect
  the private state directory and never attach identity material, credentials
  or runtime state to bug reports or source ZIPs.
- Keep daemon IPC local and authenticated. Run without elevated privileges and
  bind peer listeners only to networks intended for sharing. Do not forward
  daemon or local control ports publicly.
- Incoming filenames, manifests, text, and links are untrusted. Use a dedicated
  inbox; never execute a received file or automatically navigate a received
  URL. Preserve existing files unless the user explicitly opts into replacement.
- Do not treat clipboard synchronization as a secret filter. It is opt-in by
  design, and clipboard history should remain disabled unless wanted.
- Use host-key verification for any optional SSH-compatible backend. Browser
  shares are a separate permission and need appropriately trusted HTTPS for
  sensitive content.

## Receiving and nearby devices

- Receiving is one switch. On, it listens only on private IPv4 addresses of
  Wi-Fi/Ethernet and Tailscale (100.64.0.0/10). On Android the addresses come
  from the app's reported networks, filtered the same way. Other VPN tunnels, public,
  IPv6 and virtual addresses are not used. This includes public Wi-Fi: a
  private address there is still listened on. Off, no peer port is open.
- Before pairing, a device reaches only the pairing steps and `about`, which
  returns a display name and phone or computer. `about` needs Receiving on
  and is rate limited. Nothing else is reachable until the pair is trusted.
- Pairing shows the same 6-digit code on both screens. "My device" trust
  saves without asking again, so the code check is the only check before
  it is saved. Someone else's device asks every time.
- Accept covers this sender's job by file count and total size; the prompt
  shows only the first name.
- Nearby devices are hints. Their names come from their own answers and are
  not trusted. Asking a device uses a certificate made for that one request.
- Closing the desktop window can leave MeDrop running to announce requests.
  Those notifications never include file names, and clicking one only opens
  MeDrop. Accepting always takes a second step in the window.
- The Nearby scan connects to port 49821 on up to 254 hosts per local network
  (at most 3). It runs only while a visible home screen (desktop, Android or
  terminal) is polling. It repeats once a minute when no announcements arrive,
  or every five minutes when some do, and at once when the local networks
  change. A background watcher uses `/v1/home?background=1`, which never
  contacts another device.
- A large file (16 MiB and up) is published only after its whole-file SHA-256
  matches the digest the sender sends after the content.

Review these defensive cases before exposing a release to other devices:
unregistered peers, revocation, malformed manifests, path confinement and
filename collisions, queue restarts and changed files, canceled/partial
transfers, disk reserve and bounded request sizes. Runtime network tests on one
host do not replace cross-device or platform-security review.

Report vulnerabilities privately to the maintainer; do not include real peer
keys or private payloads.
