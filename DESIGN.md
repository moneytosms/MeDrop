# Interface design

The visual reference is AirDrop's device picker, not a clone of Apple's
interface. Open on **Devices**: the question is “who gets this?” A file dropped
or shared in from another app can prefill the content without choosing a peer
on the user's behalf.

## Shared interaction

1. Pick a named device. Keep the selection visible and stable when peers move
   or disappear; never silently send to a different device.
2. Choose **File**, **Folder**, or **Text**, where supported. Show what will
   be sent and to whom. Pairing and permissions are separate deliberate actions.
3. Follow the result under **Transfers** or find received content in **Inbox**.
   Differentiate queued work from verified publication. Where immediate delivery
   is not confirmed, show the queue state and an actionable next step.

Use a soft neutral canvas, a single calm blue accent, crisp type, and a simple
concentric-ring motif. Device tiles show a name, device type if known, and a
text label for trust; reachability is separate. A saved or discovered device is
not necessarily reachable. Only label it available when the app has evidence.
Unverified devices never look like trusted destinations. Avoid Apple assets,
decorative animation, gradients behind body text, and generic feature tiles.

On desktop, give the device stage most of the window and keep contextual
actions beside it or directly below it. On Android, stack the picker above a
thumb-friendly action area with native SAF/share controls. In the terminal,
use a simple named peer list, a plainly marked selected row, and keyboard
hints rather than reproducing the desktop layout. A temporary browser link
shows its single allowed operation and has no fabricated list of peers.

## Accessibility and safety

Make all actions keyboard-reachable with visible focus and predictable order.
Use text, not hue alone, for selection, trust, availability and errors.
Maintain usable touch targets, wrap long names, support text scaling and
narrow layouts, and treat the rings as decorative. Preserve platform text
contrast and system accessibility capabilities. Avoid motion as a requirement.

Pairing, permissions, and link exposure use explicit language. Keep advanced
settings and transport details out of the ordinary send flow. Never silently
read or overwrite the clipboard, overwrite a received file, or claim delivery
before the daemon verifies it. Preferences and confirmations remain
independent of the visual styling.

## Verification

For desktop, use narrow and wide viewports with empty, multiple and long named
devices, keyboard focus, selection persistence, send/queue transitions and
literal rendering of peer labels. Test the native bridge independently of a
mock browser bridge. On Android, check that the first-run screen, device
selection, native pickers, share intents, permission prompts and inbox remain
usable on small screens and at scaled text. Build and signature checks are
not a substitute for a real Android session. Test terminal selection through a
real PTY at normal and narrow widths, and browser upload/download through the
actual temporary-link entry points.

### Transfer progress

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
