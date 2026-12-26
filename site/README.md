# Project website

A static, dependency-free page for https://moneytosms.github.io/MeDrop/. It has
no trackers, no external fonts, and loads nothing from other servers.

| File | What it holds |
|---|---|
| `index.html` | The page. Two small inline scripts decide before the first paint whether the opening plays, and end it on any key, click or scroll |
| `assets/site.css` | The room, the drawn devices, the opening. Sizes in a scene are multiples of `--u` |
| `assets/site.js` | Picking things up, the scroll scenes, the install command. One spring loop that stops when nothing moves |
| `assets/*.webp` | Wallpapers and prints. `--a` and `--b` on a device are the light its picture throws |

The page works without JavaScript and with reduced motion: every scene then
shows its last frame. The devices are drawings and nothing on the page reads
or sends a file. The clipboard is written only after a click on Copy.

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
  download links, the guides' links and anchors, and the wording rules. The
  page and all its files stay under 400 KB, colors stay warm neutrals, and
  keyframes move only transform and opacity.
- `check-browser.mjs` renders the page in headless Chrome from 1920 to 320 px in
  light and dark: overflow, layout shift, install sheet, copy button, the main
  button for each system, dragging and the keyboard on the desk, no JavaScript.
  Set `SITE_SCREENSHOT_DIR` to a folder to save screenshots.
- `check-motion.mjs` checks the opening (first visit and reloads, ends on input,
  headline never waits), that every scene finishes, that the page comes to
  rest, feedback time and reduced motion.

The browser checks use a clipboard stub and never touch the real clipboard.

To see the page locally:

```sh
python3 -m http.server 8000 --directory site
```
