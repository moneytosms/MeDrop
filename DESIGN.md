# Interface design

AirDrop's device picker is the interaction reference, not a visual clone.
Make choosing a recipient, pairing once, and sending content the shortest
path. This document describes the intended interface; supported capabilities
and release evidence are recorded separately in the README and testing docs.

## Information architecture

Open on **Devices**. On a working connection, the first view should answer
only three questions: who can I send to, where can I add a device, and is this
device ready to share? Do not make the home page a scrollable control panel.

- **Devices:** local device name, short connection status, recognizable peer
  tiles, useful empty state and a prominent **Pair device** action. Selecting
  a trusted device opens a focused send composer, not a device administration
  panel. Selecting an unverified candidate opens pairing instead.
- **Send:** a dedicated view or sheet with the pinned recipient visible,
  File/Folder/Text/Clipboard choices as supported, a preview of selected
  content and one primary send action. Secondary or specialized actions
  belong in separate menus or views. Dismissing a picker or preview does not
  send; drafts survive safe navigation without silently changing destinations.
- **Pair:** a dedicated screen or dialog with a clear back/close action.
  Separate pairing from sending and device management. See the flow below.
- **Activity and Inbox:** directly reachable from the main navigation.
  Separate outgoing jobs from received content. Keep progress, retry, pause,
  cancel, receive approval, preview, explicit copy/export and archive/forward
  actions near their items. Show only the detail needed to act on each item.
- **Settings:** separate connection, trusted-device permissions, receiving
  policy, clipboard policy, sync, diagnostics and platform settings into
  named subsections or secondary screens. Do not remove supported functions
  to simplify the main view. Use contextual descriptions or details instead
  of long explanatory paragraphs on the primary screens.

Desktop favors a roomy device stage with stable sidebar or top navigation;
Android favors thumb-friendly navigation, a focused device grid and native
pickers or sheets. Both must keep system share/Quick Share drafts and inbox
shortcuts connected to the relevant working view. In the terminal, use a
named peer list, plainly marked selection and keyboard hints rather than
copying the graphical layout. Temporary browser links show only their allowed
operation, never a fabricated list of peers.

## Connection, discovery and pairing

1. Start locally by default. A disconnected or loopback-only service is not
   ready to receive from another device. Offer an explicit connection action
   with the device's available private LAN or VPN addresses where supported;
   keep manual address configuration accessible. Select an actual assigned
   interface address, show the address/port being enabled, and require user
   action before opening a reachable listener. Use port 49821 as the default
   for explicitly enabled private desktop/Android listeners, with an editable
   peer port for custom CLI configurations. Never silently bind a wildcard
   or public interface, restart an existing daemon, broaden its listener, or
   advertise on a different network. If rebinding is unavailable, give the
   user an actionable explanation rather than presenting a dead pairing QR.
2. Discover candidates automatically when the relevant local discovery provider
   is available. LAN discovery does not imply multicast across routed VPNs.
   On supported desktop systems, the local Tailscale CLI can provide its
   running tailnet's peer address candidates without API keys or cloud
   accounts in MeDrop. Candidate endpoint ports use that editable default,
   not a claim that a service is listening. Deduplicate hints and avoid
   duplicating a known pinned device across IPv4, IPv6 and LAN routes. Tailnet membership and Tailscale's
   online flag do not prove MeDrop is installed, listening or reachable. Do
   not probe an entire tailnet or change trust, peer routes or listener
   exposure from discovery results. Missing CLI, disconnected VPN, stale
   results and an empty inventory must not block ordinary local sharing.
   Android's separately installed Tailscale VPN does not expose that local
   CLI inventory to MeDrop; do not claim automatic tailnet enumeration there.
   Offer QR, private IP or supported DNS/MagicDNS manual pairing wherever
   the existing network and interface permit it. No mandatory VPN provider.
3. Make a one-time private QR card the primary pairing action where supported.
   One device deliberately opens a temporary offer, and the other scans or
   imports the card. Inspect the card, confirm the connection, then review
   the exact identity and explicitly confirm the full fingerprint through
   a trusted channel on both devices. A scan or successful connection is not
   trust. Card expiry, cancellation or leaving its screen closes temporary
   listeners and camera sessions; stale callbacks must not advance the flow.
   Do not generate a remotely usable card from a loopback-only listener.
4. Put manual device name + address/port + full verified fingerprint and
   compatible legacy card import under a clear advanced option. No repeated
   typing is needed when a valid card supplies these values. Explain errors
   and permission choices next to the relevant action. Both devices must
   explicitly trust each other before permitted transfers can work. Do not
   silently replace an existing identity or infer trust from network proximity.
5. Present saved trusted devices separately from unverified discovery hints.
   Keep the selected name and exact pinned identity stable through refreshes;
   never redirect an in-progress draft to a different fingerprint. A device
   can be trusted but offline; only report reachability with supporting
   evidence. Trusted peers may be queued while unavailable, but discovered
   candidates are not send targets.

## Visual language and accessibility

Use a soft neutral canvas, calm blue accent, crisp hierarchy and simple
concentric-ring motif. Device tiles show a readable name, device type if
known, and trust/reachability status separately. Avoid Apple assets, generic
feature tiles, decorative animation and gradients behind body text. Use
plain action labels, short empty states, restrained spacing and icons with a
visible or accessible label. Avoid stacking every feature on one page;
progressive disclosure must preserve an obvious way to reach each function.

Keep touch targets usable (at least 48 dp on Android), wrap long device names,
respect system text scaling and support narrow screens and dark mode. Make
all desktop actions keyboard-reachable with visible focus and predictable
order. Respect system back/Escape and restore focus to the opening control
when dialogs close. Use text, not hue alone, for selected, trusted, reachable,
error and progress states; treat the rings as decorative.

Pairing, permissions and listener exposure need explicit choices, regardless
of visual treatment. Never silently read or overwrite the clipboard, execute
received payloads, replace existing files or claim a transfer has completed
before verified publication. Keep platform constraints and unsupported
features honest and their explanations contextual.

## Acceptance checks

Test through the real entry points, and record emulator/mock versus physical
and live-network evidence separately.

- **First run:** at narrow (360–390 px) and roomy desktop widths, and a small
  Android portrait screen, the device picker is the first working view. Test
  empty, many, long-name and unverified candidates, light/dark themes, large
  text, keyboard navigation, literal rendering of peer labels, scrolling and
  back. No inaccessible controls,
  horizontal overflow or advanced text wall on the home screen.
- **Connections:** default loopback remains restricted. Explicit private
  activation selects a real eligible address; invalid/public addresses and
  silent broadening are rejected. Test loss of an interface, offline state,
  Tailscale unavailable/disconnected, duplicate hints, no listeners on old
  interfaces and working manual fallback. Candidate discovery grants no trust.
- **Pairing:** opening Pair does not start a listener, camera or trust change.
  Exercise create, scan/import, inspect, review, explicit reciprocal pinning,
  one-sided trust rejection, invalid/expired QR and dismiss/back cleanup.
  No stale result can confirm a changed peer. QR and manual paths remain usable.
- **Send:** trusted-device click opens a short pinned-recipient composer.
  File picker cancellation, explicit clipboard paste and draft changes never
  enqueue; one deliberate Send queues exactly the reviewed content and pin.
  Refresh, peer removal or changed identity no longer enables a stale send.
  Native share intents and desktop Quick Share keep their drafts without
  selecting a peer or submitting automatically.
- **Activity and Inbox:** navigate directly to queue/inbox, exercise status,
  pause/resume, receive approval, explicit copy and Save As, archive/restore
  and forwarding where supported. Compare transferred bytes end to end and
  verify no unexpected jobs, execution, clipboard write or overwrite.
- **Runtime:** desktop browser fixtures check layout, navigation, keyboard
  focus and bridge actions; independently exercise the native bridge. Android
  hosted AVD launch and paired smoke must pass on the exact APK, including
  lifecycle, explicit mutual trust and bidirectional text/file checks. Run
  SAF export and outbound picker acceptance as relevant. Screenshots, mocked
  status, cross-compilation and signature checks cannot establish native
  runtime or physical LAN/VPN success. Test real tailnet and physical-device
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
unavailable. The estimate excludes verification, backoff and future files'
preflight work, and must not be announced to screen readers on every tick.
