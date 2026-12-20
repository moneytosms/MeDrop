# Release gates

Treat this handoff as a development build until these independent checks have
passed. [TEST-EVIDENCE.md](TEST-EVIDENCE.md) describes checks already run.

1. **Two machines, no cloud.** Build on a Linux host and a laptop. Bind the
   two peers to their exact LAN IPs. Compare fingerprints separately, pair
   both ways, and test a file and a text message from each side. Repeat
   against WireGuard addresses with no discovery provider installed. Verify
   a manually configured alternate route survives disconnect and that
   unauthenticated peers cannot submit files.
2. **Physical failure checks.** Start a large transfer, disconnect a
   receiver, and restart the processes. Inspect the persisted queue, resumed
   byte offset and complete payload. Exercise exhausted storage and explicit
   peer revocation. Record OS and filesystem versions and limit results to
   devices actually checked.
3. **Native interfaces.** Run the Wails window on all target platforms, not
   only the bridge. On Android, install a verified build, test the share
   sheet and SAF import/export, test forwarding and notifications, and
   verify the service stops and restores correctly when permission or
   process availability changes. Cross-compile and host Go tests are not
   proof that these Android behaviors work.
4. **Larger V1 scope.** Native remote delta sync has loopback evidence with
   receiver-created grants. Repeat it on physical machines and target
   filesystems, exercising interrupted recovery and grant changes. Keep
   OS-owned clipboard/tray integrations and packaging separately opt-in;
   do not bypass mobile restrictions. See [SCOPE.md](SCOPE.md) and
   [REQUIREMENTS.md](REQUIREMENTS.md) for remaining coverage.
5. **Release readiness.** Review identity/key storage, crash recovery and
   limits independently; pin reviewed versions, run platform CI, publish a
   complete dependency inventory and notices, and test official installers on
   clean users. Produce signing and notarization artifacts with maintainer
   credentials only after launch approval. No accounts, cloud, or particular
   VPN should be required for ordinary use.

## Implementation priorities still open

- Verify Android permission-only edits and explicit pinned revoke in a
  native session; verify desktop and terminal precondition checks across
  mixed client versions. Keep identity verification independent from discovery
  or network membership.
- Validate explicit one-time text offers and pulls in native sessions,
  then extend supported clipboard formats without collecting real
  clipboard contents. Focused desktop forwarding already sends to the inbox;
  it does not silently overwrite the recipient clipboard.
- Verify Android PNG picker import on-device, then add camera scanning where needed.
  Desktop PNG preview is implemented; native desktop picker and Android
  camera remain open.
  One-time codes require a separately reviewed standard authenticated
  pairing protocol; a QR preview alone is not native camera acceptance.
- Finish native desktop integration and receiving/conflict configuration.
  Keep no overwrite as the default, and keep accept/export scope limited to
  verified items. Continue the target-specific checklist in V1-HARDWARE.md.

Practical remaining code work includes parity for clipboard offer
cancellation, richer explicit clipboard content types, inbox organization
and conflict choices, and native QR scanning. Verify progress and ETA on
target devices and physical routes, including stalls and retries. Keep
hardware-only validation separate from code status. Do not treat choosing a
device from a saved group, discovery hint, or camera as trust. Before release,
rebuild every artifact from the same frozen source checkpoint under test.
