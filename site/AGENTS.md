# Public landing page
Parent guidance: [root AGENTS](../AGENTS.md).

- Own this static landing page and its local verification fixtures. Use the dedicated Pages workflow; deploy only the public HTML and assets.
- Keep the preview version, artifact links, and tested/pending scope tied to release evidence. Do not claim production signing, full platform parity, or physical hardware tests that have not been performed.
- Illustrations must be described as such. Screenshots of the actual app must use synthetic device names, fingerprints, paths and payloads. Never publish private peer information or an active capability link.
- Keep the page accessible, responsive, network-independent at runtime (no analytics, remote fonts, remote scripts, or tracking; the local synthetic demo must never read real data or issue network requests; the installer copy action may write only the visible command after an explicit click), and consistent with the restrained device-first design in DESIGN.md.
- Run `python3 site/check.py` and `node site/check-browser.mjs /path/to/chrome`. Verify the published release links once the release exists.
