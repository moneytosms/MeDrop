# Optional paired device information

```sh
share networks --device-info 'My peer' --fingerprint FULL_PIN
```

This explicit diagnostic reads a small self-reported protocol advertisement from
one already paired device. Its local receipt includes the selected alias, exact
fingerprint, local observation time and a self-reported label. The remote peer
reports only a normalized operating-system name, a generic device type (no
hardware guessing), protocol v1, and a fixed allowlist of protocol capabilities.
Capabilities describe implemented native protocol operations, not granted
permissions, local settings, availability or proof of successful transfer.

Paired peers can request this bounded metadata; no hostname, device address,
app/kernel version, files, paths, user account, network interfaces or private
configuration are sent. No discovery, background probe, cache, persistent state
or trust changes; ordinary network reports do not request device information.
An older or incompatible peer simply reports unavailable. Unverified discovery
hints cannot be used for the probe.

The authenticated local POST /v1/networks/device-info accepts the exact peer
alias and target_fingerprint. It uses only that paired record's configured numeric
private/loopback/CGNAT/scoped IPv6 link-local endpoints, enforces native outbound
CIDR policy and independently verifies the full peer certificate fingerprint.
It does not resolve hostnames, use proxies, follow redirects or upgrade trust.
The peer GET /peer/v1/device-info has no query or payload and checks current
pairing again after TLS authentication. The metadata object rejects unknown
fields, duplicate keys, arbitrary strings and oversized values. An in-flight
diagnostic whose reviewed peer record changes is discarded.

In the terminal UI, open Networks (n), select paired probe review (v), choose a
paired peer, and press i for device info review. Scroll through the complete
identity and scope, then press literal y to request the metadata once. Enter or
n cancels the review, Esc stops waiting for an in-progress probe. The result is
not cached and refreshing Networks does not probe. Changed identity or routes
cause the result to be withheld.

No new mandatory service or storage migration is required. This route is
versioned independently and optional. A physical device run remains separate
from automated paired loopback tests.
