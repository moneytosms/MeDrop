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

Use `share --json sync-grants` to inspect the receiving grant and its
`revision`, then `share sync-grants revoke --revision REVISION NAME`
to remove only that reviewed revision. Refresh if the daemon cannot
confirm it. The reviewed operation never falls back to name-only removal.
