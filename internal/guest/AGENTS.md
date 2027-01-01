# The page for a phone without MeDrop

One temporary page, opened by `POST /v1/guest` and shown as a QR code. `internal/core/guest.go` picks the address (Wi-Fi/LAN by default, or Tailscale `mesh` in `100.64.0.0/10` when chosen with `"network": "mesh"` or when there is no LAN address; the response includes `"network"` and available `"networks"`), asks for Accept and publishes uploads; this package only serves.

## What plain HTTP means

A self-signed certificate makes a phone show a frightening warning, so the page is plain HTTP on purpose. Say so wherever its safety is described:

- File contents and names are encrypted and authenticated (AES-128-GCM) with a key that is only in the part of the link after `#`, which browsers never send. Somebody on the same Wi-Fi who only listens cannot read or change them. They can see that a transfer happens, its size and the two addresses.
- Somebody who can actively intercept plain HTTP (rogue hotspot, ARP spoofing) can swap the page for their own before it loads, and that page can read the key. Nothing served over plain HTTP prevents this. Do not call this end-to-end encrypted or safe on hostile networks.
- Never add an unencrypted fallback.

## Rules

- Routes are `GET /`, `GET /medrop` (the same page, for links read from a tap) and `POST /api`. Nothing else. Every API message is sealed; the direction and the answered request are part of the authenticated data. Requests carry a rising number and are refused if seen before.
- The first browser to say hello with the key keeps the link. `Shared` (the Android app, so several phones can tap the same page) lets up to 16 hold it, each with its own replay window and upload; anybody who gets such a link on that network can use it until the page closes.
- The page repeats a lost download piece, upload piece or state request for a few seconds. The upload piece just taken is answered again and never written twice.
- `Brief` closes a page nobody opened after a minute. `Phone.Sent` counts files handed over in full. A page closed after everything arrived keeps saying "All done".
- `Add` appends files to an open page; the page asks for the count every 2 seconds and lists new ones.
- The static page holds nothing personal. CSP names the exact hashes of its inline style and scripts; keep it one file under 80 KB with nothing loaded from outside.
- Limits: 2 GB a file, 100 files a go, 1 MiB a piece, 64 connections and 8 per address, one open upload, wrong codes rate limited, 10 minutes without use.
- A plain HTTP page cannot write a download to disk piece by piece, so the browser holds it in memory first. iPhone and iPad are limited to 500 MB a file (checked in WebKit on a Mac, not on an iPhone). Uploads are read piece by piece and have no such limit.
- `web/vendor` is bundled third-party code; rebuild it only as its README says.

## Tests

`go test -race ./internal/guest ./internal/core`. The page itself runs only with `BROWSER` pointing at a Chromium (the Playwright headless shell will do); `SHOTS=<folder>` also writes light and dark screenshots of each state.
