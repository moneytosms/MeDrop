# Pairing card versions

- v1 is a manual identity preview. `Encode`, `Parse`, and `PNG` remain unchanged.
- v2 is a temporary pairing offer: `deviceshare://pair` with exactly one
  `v=2`, `name`, `addr`, `sha256`, `code`, and `exp` query field. The code
  has ten uppercase symbols in two groups of five, and `exp` is a positive UTC
  Unix timestamp in whole seconds. The encoded payload is capped at 1,024 bytes.
  Use the separate `EncodeOffer`, `ParseOffer`, and `OfferPNG` functions.
  Legacy parsers reject v2 rather than treating it as a manual card.

Neither card grants trust. A v2 expiry or address is untrusted input, not a
decision to connect or redeem. Only the issuer enforces the actual lifetime,
single use and cancellation. A claiming client must pin to the offer's full
fingerprint and require explicit verification before storing a trusted peer.
Keep the temporary QR and code off logs, links, and disk. This package does not
start an offer, connect to a peer, or grant trust.
