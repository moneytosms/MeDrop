# Interface design

AirDrop's device picker is the interaction reference, not a visual clone.
Make choosing a recipient, pairing once, and sending content the shortest
path. This document describes the intended interface; supported capabilities and release evidence are recorded separately in the README and docs/TEST-EVIDENCE.md.

## Information architecture

Open on the home screen. On desktop it is one screen with **My devices**,
**People**, **Nearby** and **Received**. Its first view should answer only three
questions: who can I send to, how do I add a device, and is this device ready to
share? Do not make the home page a scrollable control panel. Everything else sits in Settings or on the device page: folder sync, connection, security codes. Clipboard tools live only in the terminal app.

- **Home:** the receiving switch, asked once. A device tile opens its send
  choices (Files, Folder, Text). Sending and received items are listed on the
  same screen, with a status line only when something is not idle.
- **Send:** the pinned recipient stays visible, with File/Folder/Text/Clipboard
  choices as supported and one primary send action. Content can come first (share
  sheet, drop, file manager), then the person picks the device. Dismissing a
  picker or sheet does not send. Drafts survive safe navigation without
  silently changing destinations.
- **Pair:** a dialog with a clear back/close action, separate from sending and
  device management. See the flow below.
- **Settings:** receiving, save folder, notifications and appearance. Settings is one page of short sections. Keep every supported function as a plain row. No fold-outs, and no page called Advanced.
  Use contextual descriptions or details instead of long explanatory paragraphs
  on the primary screens.

Android opens on the same home screen and device page. The terminal app is a
keyboard flow for the same devices.

Desktop favors a roomy device stage with a stable top bar;
Android favors thumb-friendly navigation, a focused device grid and native
pickers or sheets. Both must keep system share/Quick Share drafts and inbox
shortcuts connected to the relevant working view. In the terminal, use a named device list, plainly marked selection and keyboard hints rather than
copying the graphical layout. Temporary browser links show only their allowed
operation, never a fabricated list of devices.

## Connection, discovery and pairing

1. Start locally by default. A disconnected or loopback-only service is not
   ready to receive from another device. Receiving is one switch, asked once.
   On, the engine listens on each private IPv4 address of Wi-Fi/Ethernet and of
   Tailscale (100.64.0.0/10), and follows network changes. It never uses public,
   IPv6 or virtual addresses, so a private address on public Wi-Fi counts. Off,
   no port is open to other devices. Use port 49821 when it is free; the pairing card carries
   the real port. Other VPNs and custom ports use an explicit listen address
   (Settings → Connection, or the terminal), with the device's assigned
   interface address shown. Opening a listener needs the receiving switch or an
   explicit address choice. Never silently bind a wildcard or public
   interface, restart an existing engine, broaden its listener, or advertise on a
   different network. If rebinding is unavailable, give the user an actionable
   explanation rather than presenting a dead pairing QR.
2. Discover candidates automatically when the relevant local discovery provider
   is available. Devices that announce themselves on the local network appear
   first. If none do, Nearby checks up to 254 addresses on each of at most three
   local networks (a wider network is narrowed to its /24), at most once a minute
   and only while the app is open. Each
   Tailscale-listed device gets one connection check, 32 at most. The tailnet is
   not swept. A check asks for the certificate and the display name, reveals
   nothing else and grants no trust. Nearby lists announced devices and devices
   that answer as MeDrop. Local-network discovery does not imply multicast across routed
   VPNs. Tailnet membership and Tailscale's online flag do not prove MeDrop is
   installed, listening or reachable. Discovery results must not change trust,
   peer routes or listener exposure. Missing CLI, disconnected VPN, stale results
   and an empty inventory must not block ordinary local sharing.
   Android's separately installed Tailscale VPN does not expose that local CLI
   inventory to MeDrop; do not claim automatic tailnet enumeration there.
   Offer QR, private IP or supported DNS/MagicDNS manual pairing wherever the
   existing network and interface permit it. No mandatory VPN provider.
3. Pair by matching code, or by a one-time private QR card. Both screens show the
   same six digits, and each person confirms that they match. The device that
   starts first commits to its random value before it sees the other one, so
   neither side can pick values that make the codes agree. Both people must tap;
   nothing confirms automatically. A device that the person marks as their own
   saves without asking again. Someone else's device asks every time.
   On the QR route, one device opens a temporary offer and the other scans or
   imports the card. Inspect the card, confirm the connection, then review the
   exact identity and confirm the full fingerprint through a trusted channel on
   both devices. A scan or successful connection is not trust. Card expiry,
   cancellation or leaving its screen closes temporary listeners and camera
   sessions; stale callbacks must not advance the flow. Do not generate a
   remotely usable card from a loopback-only listener.
4. Put manual device name + address/port + full verified fingerprint and
   compatible legacy card import under Settings → Connection, never on the home screen. No repeated
   typing is needed when a valid card supplies these values. Explain errors and
   permission choices next to the relevant action. Both devices must explicitly
   trust each other before permitted transfers can work. Do not silently replace
   an existing identity or infer trust from network proximity.
5. Present saved trusted devices separately from unverified discovery hints.
   Keep the selected name and exact pinned identity stable through refreshes;
   never redirect an in-progress draft to a different fingerprint. A device can
   be trusted but offline; only report reachability with supporting evidence.
   Trusted peers may be queued while unavailable, but discovered candidates are
   not send targets.

## Visual language and accessibility

Use a neutral canvas. Color comes from the devices' own pictures, and green
means only ready or sending. No blue accent, no rings, no gradients on surfaces.
Device cards show a readable name, the device type if
known, and trust/reachability status in one short line. Avoid Apple assets, generic
feature tiles, decorative animation and gradients behind body text. Use
plain action labels, short empty states, restrained spacing and icons with a
visible or accessible label. Avoid stacking every feature on one page;
progressive disclosure must preserve an obvious way to reach each function.

Keep touch targets usable (at least 48 dp on Android), wrap long device names,
respect system text scaling and support narrow screens and dark mode. Make
all desktop actions keyboard-reachable with visible focus and predictable
order. Respect system back/Escape and restore focus to the opening control
when dialogs close. Use text, not hue alone, for selected, trusted, reachable,
error and progress states.

Pairing, permissions and listener exposure need explicit choices, regardless
of visual treatment. Never silently read or overwrite the clipboard, execute
received payloads, replace existing files or claim a transfer has completed
before verified publication. Keep platform constraints and unsupported
features honest and their explanations contextual.

## Acceptance checks

Test through the real entry points, and record emulator/mock versus physical
and live-network evidence separately.

- **First run:** at narrow (360 to 390 px) and roomy desktop widths, and a small
  Android portrait screen, the device picker is the first working view. Test
  empty, many, long-name and unverified candidates, light/dark themes, large
  text, keyboard navigation, literal rendering of device labels, scrolling and
  back. No inaccessible controls,
  horizontal overflow or wall of text on the home screen.
- **Connections:** default loopback remains restricted. Explicit private
  activation selects a real eligible address; invalid/public addresses and
  silent broadening are rejected. Test loss of an interface, offline state,
  Tailscale unavailable/disconnected, duplicate hints, no listeners on old
  interfaces and working manual fallback. Candidate discovery grants no trust.
- **Pairing:** opening the Add sheet does not change trust. Exercise matching
  and mismatched codes, a refusal on either side, "mine" and "someone else’s"
  confirmation, scan/import, one-sided trust rejection, invalid/expired QR and
  dismiss/back cleanup.
  No stale result can confirm a changed peer. QR and manual paths remain usable.
- **Send:** trusted-device click opens a short pinned-recipient composer.
  File picker cancellation, explicit clipboard paste and draft changes never
  enqueue; one deliberate Send queues exactly the reviewed content and pin.
  Refresh, peer removal or changed identity no longer enables a stale send.
  Native share intents and desktop Quick Share keep their drafts without
  selecting a peer or submitting automatically.
- **Sending and Received:** on the desktop home screen, exercise status,
  cancel and try again, Accept or Decline for whole transfers, and explicit copy
  or show-in-folder for received items. Compare transferred bytes end to end and
  verify no unexpected jobs, execution, clipboard write or overwrite.
- **Runtime:** desktop browser fixtures check layout, navigation, keyboard
  focus and bridge actions; independently exercise the native bridge. Android
  hosted AVD launch and paired smoke must pass on the exact APK, including
  lifecycle, explicit mutual trust and bidirectional text/file checks. Run
  SAF export and outbound picker acceptance as relevant. Screenshots, mocked
  status, cross-compilation and signature checks cannot establish native
  runtime or physical local-network or VPN success. Test real tailnet and physical-device
  routing separately; use real PTY tests for terminal selection and actual
  temporary-link tests for browser upload/download.

## Transfer progress

Show a stage before showing a number: **Preparing**, **Sending** with an
estimate when there is enough recent data, then **Confirming receipt**. A
sender reading bytes into the transport does not mean the peer received or
published them. Only the verified recipient response permits a completed
label. Never show an ETA for a queued, paused, stalled, preparing or confirming
transfer. A resumed transfer can start from a nonzero offset, and a retry
can make a previous tentative estimate go backward; neither warrants a
success banner. Text labels remain useful where a progress bar or color is
unavailable. On the desktop home screen a status line appears only when a transfer is not idle: "Starting", a percentage, "Waiting for a yes", "Away", "Away, sends later", "Sent", "Declined", "Can't reach it", "The file changed" or "No answer". The progress bar fills only after the receiver has verified the file.

The estimate excludes verification, backoff and future files'
preflight work, and must not be announced to screen readers on every tick.
