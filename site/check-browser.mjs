// Render the shipped page in headless Chromium: layout, install command, downloads, colors, no outside requests.
import { join } from 'node:path';
import { startBrowser } from './check-harness.mjs';

const shotDir = process.env.SITE_SCREENSHOT_DIR;
const MAC = 'curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh';
const WIN = 'irm https://moneytosms.github.io/MeDrop/install.ps1 | iex';
const RELEASE = 'https://github.com/moneytosms/MeDrop/releases/latest/download/';
const DOWNLOADS = [
  'MeDrop-mac-arm64.dmg', 'MeDrop-mac-intel.dmg', 'MeDrop-windows-x64-setup.exe',
  'MeDrop-linux-x64.AppImage', 'MeDrop-linux-arm64.AppImage', 'MeDrop-android.apk',
];
const failures = [];
const expect = (condition, message) => { if (!condition) failures.push(message); };

const browser = await startBrowser(process.argv[2], 'browser');
try {
  await browser.call('Page.enable');
  for (const [width, scheme] of [[1440, 'light'], [1440, 'dark'], [760, 'light'], [390, 'light'], [390, 'dark'], [320, 'dark']]) {
    await browser.open(width, { scheme });
    const layout = await browser.js(`(() => {
      const img = document.querySelector('.shot img');
      const attrW = Number(img.getAttribute('width')), attrH = Number(img.getAttribute('height'));
      return {
        viewport: innerWidth,
        scrollWidth: document.documentElement.scrollWidth,
        imagesLoaded: [...document.images].every(i => i.complete && i.naturalWidth > 0),
        shotRatioMatches: Math.abs(img.naturalWidth / img.naturalHeight - attrW / attrH) < 0.01,
        anchorsResolve: [...document.querySelectorAll('a[href^="#"]')].every(a => document.querySelector(a.hash)),
        command: document.querySelector('#install-command').textContent,
        downloads: [...document.querySelectorAll('.platform a')].map(a => a.href),
        background: getComputedStyle(document.body).backgroundColor,
        outside: performance.getEntriesByType('resource').map(r => new URL(r.name).origin).filter(o => o !== location.origin),
        h1: document.querySelector('h1').textContent,
      };
    })()`);
    const label = `${width}px ${scheme}`;
    expect(layout.scrollWidth <= layout.viewport, `${label}: horizontal overflow (${layout.scrollWidth} > ${layout.viewport})`);
    expect(layout.imagesLoaded, `${label}: an image did not load`);
    expect(layout.shotRatioMatches, `${label}: screenshot ratio differs from its width and height attributes`);
    expect(layout.anchorsResolve, `${label}: an in-page link has no target`);
    expect(layout.outside.length === 0, `${label}: requests to other origins: ${layout.outside.join(', ')}`);
    expect(layout.background === (scheme === 'dark' ? 'rgb(22, 22, 21)' : 'rgb(244, 244, 243)'),
      `${label}: background ${layout.background} is not the tokens.css canvas`);
    expect(layout.command === MAC || layout.command === WIN, `${label}: unexpected install command`);
    expect(layout.downloads.length === DOWNLOADS.length && DOWNLOADS.every(name => layout.downloads.includes(RELEASE + name)),
      `${label}: download links differ from the release file list`);

    if (width === 1440 || width === 390) {
      // The command switch and the copy button, each through a real click. The clipboard is stubbed.
      await browser.js(`(() => {
        window.__copied = null;
        Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async t => { window.__copied = t; } } });
      })()`);
      const switched = await browser.js(`(() => {
        [...document.querySelectorAll('.segments button')].find(b => b.textContent === 'Windows').click();
        return document.querySelector('#install-command').textContent;
      })()`);
      expect(switched === WIN, `${label}: Windows choice does not show the PowerShell command`);
      const copied = await browser.js(`(async () => {
        document.querySelector('#copy-install').click();
        await new Promise(r => setTimeout(r, 50));
        return { text: window.__copied, status: document.querySelector('#copy-status').textContent };
      })()`);
      expect(copied.text === WIN && copied.status === 'Copied.', `${label}: copy did not write the visible command`);
      await browser.js(`[...document.querySelectorAll('.segments button')].find(b => b.textContent === 'Mac and Linux').click()`);
      expect(await browser.js(`document.querySelector('#install-command').textContent`) === MAC, `${label}: switching back failed`);
      if (shotDir) await browser.screenshot(join(shotDir, `site-${width}-${scheme}.png`), { full: true });
    }
    console.log(`Chromium ${label}: layout, command, copy, downloads and colors checked`);
  }
  await browser.open(1440, { scheme: 'light' });
  const anchors = await browser.js(`[...document.querySelectorAll('nav a[href="#downloads"]')].map(a => { a.click(); return location.hash; })[0]`);
  expect(anchors === '#downloads', 'Downloads navigation did not move to its section');
} finally {
  await browser.close();
}
if (failures.length) {
  console.error(failures.join('\n'));
  process.exit(1);
}
console.log('Browser checks passed.');
