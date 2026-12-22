# Review a pending PNG or file reference in the terminal

The terminal pending-offer workflow (`O` from the overview) checks one
exact paired fingerprint and offer generation. Choose the device, review
the full identity, then check without accepting. Press `r` to inspect
the checked PNG or file reference's metadata; this is not a content pull.

- For a PNG, review encoded size, dimensions, and digest. Enter a new
  absolute local file destination, review it alongside the exact offer
  metadata, then confirm with literal `y`. The file is staged and verified
  before a no-replacement publication. The clipboard is not read or written.
- For a file reference, review the inert basename, advertised size, and
  metadata digest. Confirm with literal `y` only if you want to accept
  that exact reference. No file is transferred or requested.

A destination conflict is detected before requesting the checked PNG.
A changed offer, missing permission, lost trust, or unsupported peer does
not cause a fallback to a generic pull. An unconfirmed acceptance does not
mean the original remains available; do not retry it blindly. Existing
offers, text acceptance, and explicit clipboard writes remain distinct.

Paired loopback tests cover metadata-only checks, stale generation,
format/metadata mismatch, permission rejection, exact PNG bytes, and
one-time acceptance. Client and terminal tests exercise the checked review,
digest verification, safe save and an existing-file conflict. Installed platform filesystem and
independent-device checks remain separate from these automated tests.
