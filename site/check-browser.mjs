// Render the shipped page in headless Chromium: layout, the desk, install command, downloads, no outside requests.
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
const SYSTEMS = [
  ['Mac', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15', RELEASE + DOWNLOADS[0]],
  ['Windows', 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/140.0.0.0 Safari/537.36', RELEASE + DOWNLOADS[2]],
  ['Linux', 'Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0', RELEASE + DOWNLOADS[3]],
  ['Linux arm', 'Mozilla/5.0 (X11; Linux aarch64; rv:140.0) Gecko/20100101 Firefox/140.0', RELEASE + DOWNLOADS[4]],
  ['Android', 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Chrome/140.0.0.0 Mobile Safari/537.36', RELEASE + DOWNLOADS[5]],
  ['iPhone', 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1', '#no-app'],
  ['unknown', 'Something else', '#downloads'],
];
const failures = [];
const expect = (condition, message) => { if (!condition) failures.push(message); };

const browser = await startBrowser(process.argv[2], 'browser');
const stubClipboard = () => browser.js(`(() => {
  window.__copied = null;
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async t => { window.__copied = t; } } });
})()`);
const command = () => browser.js(`document.querySelector('#install-command').textContent`);
const wait = ms => browser.wait(ms);
try {
  await browser.call('Page.addScriptToEvaluateOnNewDocument', { source: `window.__shift = 0;
    new PerformanceObserver(list => list.getEntries().forEach(e => { if (!e.hadRecentInput) window.__shift += e.value; })).observe({ type: 'layout-shift', buffered: true });` });
  for (const [width, scheme] of [[1920, 'light'], [1280, 'dark'], [768, 'light'], [390, 'dark'], [360, 'light'], [320, 'dark']]) {
    const label = `${width}px ${scheme}`;
    await browser.open(width, { scheme, height: width > 700 ? 900 : 740 });
    // Walk down the page so every scene draws and every picture loads.
    const layout = await browser.js(`(async () => {
      const wide = [];
      for (let y = 0; y < document.body.scrollHeight; y += innerHeight * 0.8) {
        scrollTo({ top: y, behavior: 'instant' });
        await new Promise(r => setTimeout(r, 120));
        if (document.documentElement.scrollWidth > innerWidth) wide.push(...[...document.querySelectorAll('nav a, main *')].filter(e => e.getBoundingClientRect().right > innerWidth + 0.5).slice(0, 4).map(e => e.tagName + '.' + e.className));
      }
      // Drawn devices of one scene stay inside the page.
      const cut = [...document.querySelectorAll('.dev')].filter(d => d.offsetWidth).filter(d => { const r = d.getBoundingClientRect(); return r.left < -1 || r.right > innerWidth + 1; }).length;
      return {
        wide, cut, shift: window.__shift,
        imagesLoaded: [...document.images].filter(i => i.getClientRects().length).every(i => i.complete && i.naturalWidth > 0),
        anchorsResolve: [...document.querySelectorAll('a[href^="#"]')].every(a => document.querySelector(a.hash)),
        downloads: [...document.querySelectorAll('.platform a.get-file')].map(a => a.href),
        outside: performance.getEntriesByType('resource').map(r => new URL(r.name).origin).filter(o => o !== location.origin),
        wall: getComputedStyle(document.documentElement).getPropertyValue('--wall-a').trim(),
        small: [...document.querySelectorAll('button, .go, .get-file, .brand, .top nav a, footer nav a')]
          .filter(el => el.getClientRects().length && el.getBoundingClientRect().height < 32).map(el => el.textContent.trim()),
      };
    })()`);
    expect(!layout.wide.length, `${label}: the page scrolls sideways: ${layout.wide.join(', ')}`);
    expect(!layout.cut, `${label}: ${layout.cut} drawn device(s) cut off at the side`);
    expect(layout.shift < 0.01, `${label}: layout shift ${layout.shift}`);
    expect(layout.imagesLoaded, `${label}: an image did not load`);
    expect(layout.anchorsResolve, `${label}: an in-page link has no target`);
    expect(layout.outside.length === 0, `${label}: requests to other origins: ${layout.outside.join(', ')}`);
    expect(layout.wall === (scheme === 'dark' ? '#141413' : '#f6f5f2'), `${label}: wall is ${layout.wall}`);
    expect(layout.small.length === 0, `${label}: targets shorter than 32 px: ${layout.small.join(', ')}`);
    expect(layout.downloads.length === DOWNLOADS.length && DOWNLOADS.every(name => layout.downloads.includes(RELEASE + name)),
      `${label}: download links differ from the release file list`);
    if (shotDir) await browser.screenshot(join(shotDir, `site-${width}-${scheme}.png`), { full: true });

    // The install sheet is one click away; the command switch and the copy button work through real clicks.
    await browser.js(`document.querySelector('#downloads').scrollIntoView({ block: 'end', behavior: 'instant' })`);
    await stubClipboard();
    await browser.click('.platform [popovertarget]');
    await wait(450);
    expect(await browser.js(`document.querySelector('#install').matches(':popover-open')`), `${label}: the install sheet did not open`);
    await browser.click('.segments button:nth-of-type(2)');
    expect(await command() === WIN, `${label}: Windows choice does not show the PowerShell command`);
    await browser.click('#copy-install');
    await wait(60);
    const copied = await browser.js(`({ text: window.__copied, status: document.querySelector('#copy-status').textContent, sheet: document.querySelector('#install').scrollWidth <= document.querySelector('#install').clientWidth })`);
    expect(copied.text === WIN && copied.status.startsWith('Copied.'), `${label}: copy did not write the visible command`);
    expect(copied.sheet, `${label}: the install sheet overflows`);
    await browser.click('.segments button:nth-of-type(1)');
    expect(await command() === MAC, `${label}: switching back failed`);
    await browser.key('Escape');
    expect(!await browser.js(`document.querySelector('#install').matches(':popover-open')`), `${label}: Escape does not close the sheet`);
    console.log(`Chromium ${label}: layout, pictures, downloads, install sheet and copy checked`);
  }

  // The desk: pick a print up with the mouse, let go over nothing, then drop it on a device.
  await browser.open(1280, { height: 800 });
  const spot = selector => browser.js(`(() => { const r = document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; })()`);
  const states = () => browser.js(`[...document.querySelectorAll('#devices .state')].map(e => e.textContent.trim())`);
  const home = await spot('.thing'), laptop = await spot('#devices .laptop .slot');
  const drag = async (from, to) => {
    await browser.mouse('mousePressed', ...from);
    for (let i = 1; i <= 8; i++) { await browser.mouse('mouseMoved', from[0] + (to[0] - from[0]) * i / 8, from[1] + (to[1] - from[1]) * i / 8); await wait(16); }
    await wait(260);
    await browser.mouse('mouseReleased', ...to);
  };
  await drag(home, [home[0] - 170, home[1] - 40]);
  await browser.until(async () => { const back = await spot('.thing'); return Math.hypot(back[0] - home[0], back[1] - home[1]) < 1; }, 'a print let go beside the devices does not return to the desk');
  expect((await states()).every(state => state === 'Ready'), 'letting go beside the devices sent something');
  await drag(home, laptop);
  await browser.until(async () => (await states())[1] === 'Sending', 'dropping on the computer does not start sending');
  await browser.until(async () => (await states())[1] === 'Sent', 'sending never ends');
  expect(await browser.js(`document.querySelector('#say').textContent`) === 'Sunset.jpg sent to Studio PC', 'the drop is not announced');
  await browser.until(async () => (await states())[1] === 'Ready', 'the computer does not become ready again');
  // The same with the keyboard, with Escape first.
  await browser.js(`document.querySelector('.thing').focus()`);
  await browser.key('Enter');
  await wait(200);
  await browser.key('Escape');
  await wait(900);
  expect((await states()).every(state => state === 'Ready'), 'Escape sent something');
  await browser.key('Enter');
  await browser.key('ArrowRight');
  await browser.key('ArrowRight');
  await browser.key('Enter');
  await browser.until(async () => (await states())[2] === 'Sent', 'the keyboard cannot send to the tablet');
  console.log('Chromium desk: drag, let go, drop, keyboard and Escape checked');

  await browser.js(`document.querySelector('.top a[href="#downloads"]').click()`);
  expect(await browser.js('location.hash') === '#downloads', 'Downloads navigation did not move to its section');

  // The main button knows the visitor's system. Last, because the user agent stays overridden.
  for (const [name, userAgent, href] of SYSTEMS) {
    await browser.call('Emulation.setUserAgentOverride', { userAgent });
    await browser.open(390, { height: 740 });
    const shown = await browser.js(`[...document.querySelectorAll('.go')].filter(a => a.getClientRects().length).map(a => a.getAttribute('href'))`);
    expect(shown.length === 1 && shown[0] === href, `${name}: main button is ${shown.join(', ') || 'missing'}, want ${href}`);
    expect(await browser.js(`[...document.querySelectorAll('.start .fine [data-for]')].filter(a => a.getClientRects().length).length`) === 1, `${name}: want one line under the main button`);
  }
  // Without JavaScript everything is there: a download, the drawings, the install sheet.
  await browser.call('Emulation.setScriptExecutionDisabled', { value: true });
  await browser.call('Page.navigate', { url: browser.url });
  await wait(500);
  const { root } = await browser.call('DOM.getDocument', { depth: 0 });
  const box = async selector => {
    const { nodeId } = await browser.call('DOM.querySelector', { nodeId: root.nodeId, selector });
    return browser.call('DOM.getBoxModel', { nodeId }).then(({ model }) => model.height, () => 0);
  };
  expect(await box('.go[data-for=""]') > 40, 'without JavaScript there is no download button');
  expect(await box('.slab') === 0, 'without JavaScript the opening mark stays on the page');
  if (shotDir) await browser.screenshot(join(shotDir, 'site-no-javascript.png'));
  console.log('Chromium: main button for every system, and the page without JavaScript checked');
} finally {
  await browser.close();
}
if (failures.length) {
  console.error(failures.join('\n'));
  process.exit(1);
}
console.log('Browser checks passed.');
