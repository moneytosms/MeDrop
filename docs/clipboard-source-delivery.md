# Explicit application-source delivery

This is optional one-way synchronization of new text from an explicitly
selected application or headless input source, to a volatile application
inbox on another paired device. It is not an operating-system clipboard
watcher, automatic OS clipboard replacement, or a database-backed inbox.
Global capture remains unavailable without trustworthy source provenance.
No OS clipboard access is required or performed by this workflow.

Both devices must already have explicitly verified each other's full
fingerprints and permit clipboard content. On the sender, enable the local
automatic clipboard target policy (default off):

```sh
share clip auto select RECEIVER RECEIVER_FULL_FINGERPRINT
share config set clipboard.auto_sync=true
share clip auto resume
```

On the receiver, explicitly opt in to one paired sender and text format:

```sh
share clip auto receive-source enable SENDER SENDER_FULL_FINGERPRINT text
```

Use the sender command with input the application already owns or that the
operator explicitly chose. Do not attach an ambient OS clipboard watcher:

```sh
printf '%s' 'An application-authored note' | share clip auto deliver-source RECEIVER RECEIVER_FULL_FINGERPRINT -
```

Unlike `offer-source` (which remains a manual, one-time offer),
`deliver-source` explicitly authorizes a bounded attempt to deliver this one
source event to the receiving application inbox. It does not grant a future
ambient capture permission. The receipt's `auto_delivery` value `received`
confirms that the receiver stored the literal in its volatile slot at that
point. It does not prove that the slot is still present. `not_confirmed`
means the outcome is unknown; the corresponding manual offer might still be
available or might have been consumed. Do not automatically retry. A normal
`skipped` receipt means source policy suppressed the event before offering.

Read the exact generation shown in the receiver's local `status` response:

```sh
share clip auto receive-source status
share clip auto receive-source read FULL_GENERATION
share clip auto receive-source clear FULL_GENERATION
share clip auto receive-source pause SENDER SENDER_FULL_FINGERPRINT
```

`read` returns a verified literal JSON string, never executes it or writes it
to an OS clipboard. `clear` only removes that exact current slot. The
receiver keeps at most one latest text item in memory for up to 60 seconds;
new received items replace the previous volatile item. There is no transfer
queue or disk-backed clipboard history entry, even when ordinary clipboard
history is enabled. This is not secure erasure of process memory.

Receiver consent is independent, memory-only, and disabled after restart.
Explicit recipient pause clears the volatile item. Removing trust or
clipboard permission, or changing local app-exclusion/payload-limit policy,
ends the receiver session; enable it explicitly again. App exclusions
prevent unattributed source delivery. The sender's ordinary auto-policy
pause disables future source publication and invalidates pending automatic
offers. Use the separate receiver pause to stop inbound delivery. Sensitive
text filtering and loop suppression are best effort, not DLP; do not send
secrets through this workflow.

## Protocol and verification boundary

Sender `prepare-deliver` creates an exact one-use generation/pin-bound
ticket, distinct from ordinary `prepare`. Its committed source offer alone
may send a metadata notice to the selected peer over pinned mutual TLS. The
receiver checks its separately opted-in sender, format, size and session
before requesting a source-only accept from that same pinned device. The
sender verifies live consent, exact pending generation, source-delivery
marker and receiver cap before consuming. The receiver verifies the literal
text digest and original notice metadata, then rechecks its session and
permission before updating the memory slot. A pause or revocation that races
with an in-flight accept prevents storing stale data, but cannot recall bytes
already consumed by the sender. Notices have bounded deadlines, no polling,
no retries, no fallback to generic manual-offer acceptance, and no assumption
about a network provider. A protocol marker is not proof of an application's
original OS clipboard provenance, so remote text remains inert.

Real paired loopback tests verify this application-level contract. They do
not establish installed desktop/Android clipboard access, independent-network
latency, or native automatic clipboard synchronization.
