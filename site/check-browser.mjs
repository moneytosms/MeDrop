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
const ANDROID_UA = 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36';
const failures = [];
const expect = (condition, message) => { if (!condition) failures.push(message); };

const browser = await startBrowser(process.argv[2], 'browser');
try {
  await browser.call('Page.enable');
  for (const [width, scheme] of [[1440, 'light'], [1440, 'dark'], [760, 'light'], [390, 'light'], [390, 'dark'], [320, 'dark']]) {
    await browser.open(width, { scheme });
    const layout = await browser.js(`(() => {
      const img = document.querySelector('.shot img');
      return {
        viewport: innerWidth,
        scrollWidth: document.documentElement.scrollWidth,
        imagesLoaded: [...document.images].every(i => i.complete && i.naturalWidth > 0),
        shotAttrs: img.getAttribute('width') + 'x' + img.getAttribute('height'),
        shotNatural: img.naturalWidth + 'x' + img.naturalHeight,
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
    expect(layout.shotAttrs === '1000x640', `${label}: screenshot attributes are ${layout.shotAttrs}, want 1000x640`);
    expect(layout.shotNatural === '2000x1280', `${label}: screenshot is ${layout.shotNatural}, want 2000x1280`);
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

  // Android phone: the APK button is the first and biggest control, above the install command. Last, because the UA stays overridden.
  await browser.call('Emulation.setUserAgentOverride', { userAgent: ANDROID_UA });
  await browser.open(390, { scheme: 'light' });
  const android = await browser.js(`(() => {
    const button = document.querySelector('#android-download');
    const rect = button.getBoundingClientRect();
    const area = r => r.width * r.height;
    const rivals = [...document.querySelectorAll('.button, .copy, .segments button')].filter(e => e !== button);
    return {
      visible: !button.hidden && getComputedStyle(button).display !== 'none' && rect.height > 0,
      firstControl: document.querySelector('.hero a, .hero button') === button,
      biggest: rivals.every(e => area(e.getBoundingClientRect()) < area(rect)),
      aboveInstall: rect.bottom <= document.querySelector('.install').getBoundingClientRect().top,
      href: button.getAttribute('href'),
      hintShown: !document.querySelector('#android-hint').hidden,
      scrollWidth: document.documentElement.scrollWidth,
      viewport: innerWidth,
    };
  })()`);
  const androidLabel = '390px Android';
  expect(android.visible, `${androidLabel}: Android download button is not shown`);
  expect(android.firstControl, `${androidLabel}: Android download is not the first control in the hero`);
  expect(android.biggest, `${androidLabel}: Android download is not the biggest button`);
  expect(android.aboveInstall, `${androidLabel}: Android download is not above the install command`);
  expect(android.hintShown, `${androidLabel}: Android hint is not shown`);
  expect(android.href === 'https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-android.apk', `${androidLabel}: wrong APK link ${android.href}`);
  expect(android.scrollWidth <= android.viewport, `${androidLabel}: horizontal overflow`);
  if (shotDir) await browser.screenshot(join(shotDir, 'site-390-android.png'));
  console.log(`Chromium ${androidLabel}: Android download first, biggest and above the install command`);
} finally {
  await browser.close();
}
if (failures.length) {
  console.error(failures.join('\n'));
  process.exit(1);
}
console.log('Browser checks passed.');
