# Command-line client

This command is a thin client for the daemon. Keep peer identity, transfer and
queue logic in the shared core. Never use network-supplied text to construct
command strings, and never send the control bearer to a non-loopback address.

The browser command is a capability URL for a single local file, not the peer
transport. Keep the plaintext default loopback-only and label it as unencrypted.

Testing: go test ./cmd/share ./internal/client ./internal/browser ./internal/tui;
then run the two-daemon smoke from the repository root.

For a private/VPN browser share, require an explicit IP and a TLS certificate
whose IP SAN matches it and which the recipient already trusts. Keep the
capability URLs private, use the second URL for the upload page only if
`--upload-dir` was chosen, and do not suggest bypassing browser TLS warnings.
Upload capabilities must be independent of the download token. The upload
folder must already exist and is rooted with Go's `os.Root`; received names
are inert and collision-resistant. An opt-in HTTPS download QR contains the
preview capability, never the upload capability. Write it without overwrite,
with private file permissions where supported, and avoid printing it to stderr.

A nonzero browser download cap requires explicit HTTPS. The preview and
metadata requests are not downloads. Count an accepted full-body attempt
before serving any bytes, including on interruption. Never recycle an
attempt based on a socket error, and keep the upload capability independent.

Native sync uses the receiver's existing scoped grant. Grant deletion and
metadata only with explicit receiver-side opt-ins:

```sh
share sync-grants add --allow-delete --allow-metadata project sender ./destination
share sync --peer receiver --grant project --gitignore --delete --preserve-times --preserve-permissions --dry-run ./source
```

Review the dry run before removing `--dry-run`. Receiver-side approval is
still enforced by the daemon; sender flags alone cannot delete files. Local
sync and SCP/Rsync compatibility retain their existing options.

To check one regular file directly below a source folder without sending it:

```sh
share sync --review-create NAME --peer ALIAS --fingerprint FULL_PIN --grant GRANT SOURCE_DIR
```

This checks destination absence at one point in time. It neither verifies
source bytes nor reserves the destination, and it is not approval to apply.
Do not combine it with write, metadata-preservation or dry-run flags.
An explicit `--create-as NEW_NAME` can check an alternate new destination
while reading the named original file locally; it neither checks nor changes
the original destination. Use the same flag with `--apply-create NAME` to
review both names and the frozen bytes, then create only the alternate
name if still absent. This is a conflict copy, not a replacement; no
automatic suffix selection or overwrite is permitted.

Use `share --json sync-grants` to inspect the receiving grant and its
`revision`, then `share sync-grants revoke --revision REVISION NAME`
to remove only that reviewed revision. Refresh if the daemon cannot
confirm it. The reviewed operation never falls back to name-only removal.

On supported Linux devices, `share sync --apply-create NAME --peer ALIAS
--fingerprint FULL_PIN --grant GRANT SOURCE_DIR` is a separate interactive
one-file create. It holds up to 16 MiB in memory and shows the pinned grant,
revision, exact file name, byte count and digest before confirmation. It
cannot replace an existing file. The operation needs Linux with openat2,
procfs and receiving filesystems supporting anonymous temporary files and
hard links. There is no fallback to broader synchronization. An uncertain
receipt requires inspecting the receiving device; do not repeat blindly.

If the reviewed create displays a Result ID, save it before sending. Use
`share sync --create-result RESULT_ID --peer ALIAS --fingerprint FULL_PIN`
to check the paired recipient's historical receipt without re-sending.
`--json` (before `sync`) returns only a state: `confirmed_created` or
`unknown`. Confirmation is historical, not proof the file is still present.
Unknown is not proof that nothing was created. Older daemons do not offer
a receipt ID; check the destination directly before retrying.

The separate interactive `share sync --apply-create-batch --create-file NAME
--create-file NAME --peer ALIAS --fingerprint FULL_PIN --grant GRANT DIR`
reviews 2–8 new root-level files, with at most 16 MiB total. It sends only
after the complete review is confirmed and stops at the first unconfirmed
result. Earlier creations are not rolled back; later files are not sent.
Result IDs allow read-only historical lookup. An unknown outcome does not
permit automatic replay, replacement, or a fallback to normal sync.

`share receive accept PEER --copy` is an explicit local clipboard write.
Linux supports a named local Wayland socket with `wl-copy`, or a local X11
Unix socket with `xclip` when Wayland is absent. macOS uses a fixed AppKit
plain-text script through the system osascript; Windows uses CF_UNICODETEXT
from an active console desktop. SSH, headless and unavailable sessions
fail closed. It
pulls one offer from the exact paired fingerprint, validates text, HTML
source or an HTTP(S) URL, and passes literal text only as stdin or typed native memory, never as a
command or payload argument. It never opens URLs or displays clipboard contents.
Without `--copy`, receiving never writes the system clipboard. A failed
copy can still have consumed the one-time offer; ask for a new offer rather
than silently pulling again.

For a checked-generation clipboard write, use `share receive accept-pending
PEER --copy` and explicitly confirm the displayed full fingerprint. In the
terminal UI, choose the checked offer, then Review Copy text and confirm.
Both require the same local graphical writer; unavailable writer preflight
does not accept the offer. They never display the payload or fall back to
a different offer. An unconfirmed receipt is not proof the offer remains.
If the platform clears its clipboard before a write fails, previous clipboard
contents may be lost. Native GUI execution must be tested on the target OS;
cross-compilation is not clipboard verification.


For an explicit offline snapshot, use
`share send --snapshot --fingerprint FULL_PIN PEER FILE`. This is a single
regular file up to 512 MiB subject to the existing shared spool budget.
It checks the source digest before staging and verifies the same digest at
the daemon before durable queue commit. The original path may subsequently
change or disappear. Snapshot staging duplicates bytes by explicit choice;
ordinary file-path sends remain the default for large files. An old daemon
rejects the separate route, and an uncertain receipt is not permission to
retry blindly. It does not claim destination delivery.
On Linux with an explicitly selected RFC1918 IPv4 endpoint assigned to a
multicast-capable interface, a user can opt in per daemon invocation:
`share daemon start --listen 192.168.1.10:47101 --name Device --discovery-interface eth0`.
`share --json discover --managed` reads cached unverified candidate hints and
does not send packets itself. No automatic trust and no persistent startup
setting. Non-Linux and IPv6 use existing explicit discovery/manual pairing.

For Android bootstrap, pair the phone and a desktop/headless source first.
Then explicitly permit the phone to see local Tailscale name/address hints:

```
share networks --tailscale-share PHONE --fingerprint FULL_PIN
share networks --tailscale-grants
share networks --tailscale-unshare PHONE --fingerprint FULL_PIN
```

The session-only grant ends on revoke or daemon restart. The requesting device
may use `share networks --tailscale-from SOURCE --fingerprint FULL_PIN` for
unverified hints. No tailnet keys, automatic trust, or arbitrary scan.
