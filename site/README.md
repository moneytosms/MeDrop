# Project website

A static, dependency-free page for https://moneytosms.github.io/MeDrop/. It has
no trackers, no external fonts and no scripts beyond `assets/downloads.js`,
which picks the install command for the visitor's system and copies the
visible command after a click.

Files in this folder are published as they are, except that `install.sh` and
`install.ps1` are copied from `packaging/` at deploy time. The Pages workflow
(`.github/workflows/pages.yml`) runs the checks below on every change here.

## Local checks

```sh
python3 site/check.py
node site/check-browser.mjs /path/to/chrome
node site/check-motion.mjs /path/to/chrome
```

- `check.py` validates the page, its local assets, the install commands, the
  download links, the guides' links and anchors, and the wording rules.
- `check-browser.mjs` renders the page in headless Chrome at 1440, 760, 390 and
  320 px in light and dark. It checks for horizontal overflow, the install
  command switch and copy button, anchors, and that nothing loads from outside.
  Set `SITE_SCREENSHOT_DIR` to a folder to save screenshots.
- `check-motion.mjs` checks feedback timing on click and reduced-motion handling.

The browser checks use a clipboard stub and never touch the real clipboard.

To see the page locally:

```sh
python3 -m http.server 8000 --directory site
```
