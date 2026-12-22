# Explicitly block a paired identity

The blocked identity list is local, keyed by the full SHA-256 certificate fingerprint,
not by device name, address, network, or discovery result. Blocking a *currently
paired* identity requires reviewing its exact name and fingerprint:

```sh
share trust list
share trust block 'My device' FULL_PIN
share trust blocked
```

Block requires an interactive, default-no review. Use Right/Page Down to read
all pages, then press literal y on the final page. Enter, n or Escape cancels;
pasted or Alt-modified approval is not accepted. It revokes the current
pairing, peer-specific receiving override and inbound sync grants, removes
favorite/group membership, invalidates related pending clipboard/incoming
authorization, and rejects future ordinary pairing attempts for the same
fingerprint even with a different name. It does not delete existing inbox files
or queued transfer records. Waiting and active outgoing jobs and watches for that
pin are paused; cancellation cannot recall data already sent or committed, and
an already-running operation may finish a previously authorized step.

Unblock is separately reviewed by exact current record revision:

```sh
share trust unblock FULL_PIN REVISION
```

In the terminal UI, open Trust with T, select a paired device and press b to
review blocking. B opens the separate blocked identity list; select a record
and press Enter to review unblocking. Right/Page Down reviews all pages, and
literal y on the last page submits once. Enter, n or Escape cancels the review.
The result does not automatically retry; r refreshes the relevant list.

The list has no payload data. Unblock only removes the local tombstone; it neither
pairs the device nor restores grants, favorites, receiving policies or automatic
clipboard target. Verify the fingerprint out of band and explicitly pair again.
Existing held jobs and watches remain paused until a separate resume action.
The ordinary revoke command retains its existing semantics and is not an alias
for block. The new feature does not block unknown devices or attempt to infer
identity from a LAN/VPN/address; discovery and pairing-card preview remain inert.

Local control API: GET /v1/peers/blocked lists rows (name, fingerprint,
revision, blocked_at); POST /v1/peers/block accepts exact name and fingerprint,
POST /v1/peers/unblock accepts exact fingerprint and revision. The local token
protects all three. No peer API or discovery wire format changes.

Storage uses an additive SQLite schema v2 migration of existing v1 databases.
New tombstones and removal of the peer are committed in the same transaction.
The older schema-v1 daemon intentionally rejects the newer DB version rather
than silently ignoring a block. Back up state before upgrading; do not reset
the schema version or replace the database with an older copy to roll back a
build. The latter would discard security state. No automatic block expiration;
up to 1024 records, and a fresh block fails closed rather than evicting one.

Target OS packaging and GUI integration are separate; no target-device test is
implied by paired Linux automated testing.
