# Public project landing page

A static, dependency-free release landing page. The **Android preview** buttons point to the versioned APK release asset; a checksum and release notes link are included. Other client availability and physical test limitations are stated explicitly.

## Local verification

```sh
python3 site/check.py
node site/check-browser.mjs /path/to/chrome
node site/check-motion.mjs /path/to/chrome
python3 -m http.server 8000 --directory site
```

The browser checks exercise the shipped HTML at 1440, 760, 390 and 320 px and both color schemes, with no outside network resources. It verifies local asset loading, no horizontal overflow, working section anchors, preview warning, and release targets. Set `SITE_SCREENSHOT_DIR` to an existing folder for optional captures. The local-only sample demo is tested for selecting recipients, animation, replay, keyboard and reduced-motion behavior, and zero outside requests. External GitHub URLs are validated structurally; the first release tag and assets are expected to become live at publication.

The desktop screenshot uses the actual built React frontend at `85e7fa69023e29c56dda122b0fd31174d603cc4e` (TypeScript/Vite production build) and synthetic bridge fixture data derived from `apps/desktop/frontend/tests/bridge-smoke.js`. It was rendered at 1200 × 880 in Chromium 158: four synthetic peers, a synthetic paused sample archive, explicit selection of the sample Android phone and `field-notes.pdf` as a pending draft. No transfer was attempted and no user devices, credentials, local files or live pairing cards were used. It is not a real connected desktop session, transfer proof or installed app screenshot.

## GitHub Pages

Set **Settings → Pages → Build and deployment → Source → GitHub Actions** on the repository. The dedicated workflow validates PRs without deploying and deploys only the public `index.html` and `assets/` on main (or on manual dispatch from main). It never publishes repository build caches, state, logs, APKs, or private data. Package release assets are handled separately.

Expected URL after successful deployment: https://moneytosms.github.io/MeDrop/
