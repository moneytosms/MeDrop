// Shared headless Chrome harness for the site checks. Serves only the files in site/
// over loopback, drives Chromium over the DevTools protocol, and cleans up its profile.
import { spawn } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtemp, readFile, rm, stat, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, extname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)));
const mime = {
  '.html': 'text/html; charset=utf-8', '.css': 'text/css; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8', '.svg': 'image/svg+xml',
  '.webp': 'image/webp', '.png': 'image/png',
};

export async function startBrowser(chrome, label) {
  if (!chrome) throw new Error(`Usage: node site/check-${label}.mjs /path/to/chrome`);
  const profile = await mkdtemp(join(tmpdir(), `medrop-site-${label}-`));
  const server = createServer(async (req, res) => {
    try {
      const route = new URL(req.url, 'http://localhost').pathname;
      const target = resolve(root, route === '/' ? 'index.html' : '.' + route);
      if (target !== join(root, 'index.html') && !target.startsWith(join(root, 'assets') + sep)) {
        res.writeHead(404).end();
        return;
      }
      if (!(await stat(target)).isFile()) throw new Error('Not a file');
      res.writeHead(200, { 'Content-Type': mime[extname(target)] ?? 'application/octet-stream' });
      res.end(await readFile(target));
    } catch {
      res.writeHead(404).end();
    }
  });
  await new Promise((ok, reject) => { server.once('error', reject); server.listen(0, '127.0.0.1', ok); });
  const url = 'http://127.0.0.1:' + server.address().port + '/';

  const child = spawn(chrome, ['--headless', '--no-sandbox', '--disable-dev-shm-usage', '--disable-gpu',
    '--disable-background-networking', '--remote-debugging-port=0', '--remote-allow-origins=*',
    '--user-data-dir=' + profile, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
  let socket;
  let log = '';
  let spawnError;
  let browserClosed = false;
  // The close event follows process exit and stdio closure, so register it immediately.
  const childClosed = new Promise(ok => child.once('close', () => { browserClosed = true; ok(); }));
  child.once('error', error => { spawnError = error; });
  child.stderr.on('data', chunk => { log = (log + chunk.toString()).slice(-6000); });
  const wait = ms => new Promise(ok => setTimeout(ok, ms));
  async function waitForBrowserClose(ms) {
    if (browserClosed) return true;
    let timer;
    try {
      return await Promise.race([
        childClosed.then(() => true),
        new Promise(ok => { timer = setTimeout(() => ok(false), ms); }),
      ]);
    } finally {
      clearTimeout(timer);
    }
  }
  async function until(fn, explanation) {
    for (let i = 0; i < 800; i++) {
      try { const value = await fn(); if (value) return value; } catch {}
      if (spawnError) throw spawnError;
      if (browserClosed || child.exitCode !== null || child.signalCode !== null) throw new Error('Chromium exited: ' + log);
      await wait(25);
    }
    throw new Error(explanation + '\n' + log);
  }

  let seq = 0;
  const callbacks = new Map();
  async function call(method, params = {}) {
    const id = ++seq;
    return new Promise((yes, no) => {
      const timeout = setTimeout(() => { callbacks.delete(id); no(new Error('CDP timeout: ' + method)); }, 20000);
      callbacks.set(id, reply => {
        clearTimeout(timeout);
        if (reply.error) no(new Error(JSON.stringify(reply.error))); else yes(reply.result);
      });
      socket.send(JSON.stringify({ id, method, params }));
    });
  }
  async function js(expression) {
    const r = await call('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
    if (r.exceptionDetails) throw new Error(JSON.stringify(r.exceptionDetails));
    return r.result.value;
  }

  const browser = {
    url, call, js, until, wait,
    // Real pointer and key input, not synthetic events.
    async mouse(type, x, y) { await call('Input.dispatchMouseEvent', { type, x, y, button: 'left', buttons: type === 'mouseReleased' ? 0 : 1, clickCount: 1 }); },
    async key(key, code = key) {
      const vk = { Enter: 13, Escape: 27, ArrowRight: 39, ArrowLeft: 37 }[key] ?? 0;
      await call('Input.dispatchKeyEvent', { type: 'keyDown', key, code, windowsVirtualKeyCode: vk, ...(key === 'Enter' ? { text: '\r' } : {}) });
      await call('Input.dispatchKeyEvent', { type: 'keyUp', key, code, windowsVirtualKeyCode: vk });
    },
    async click(selector) {
      const [x, y] = await js(`(() => { const r = document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; })()`);
      await this.mouse('mousePressed', x, y);
      await this.mouse('mouseReleased', x, y);
    },
    // Set the viewport width and the color scheme and motion preference, then load the page.
    // Within one browser the opening plays only on the first load; `opening` makes it play again.
    async open(width, { scheme = 'light', reducedMotion = false, height = 960, hash = '', opening = false } = {}) {
      if (opening) await js('sessionStorage.clear()').catch(() => {});
      await call('Page.navigate', { url: 'about:blank' });
      await call('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });
      await call('Emulation.setEmulatedMedia', {
        features: [
          { name: 'prefers-color-scheme', value: scheme },
          { name: 'prefers-reduced-motion', value: reducedMotion ? 'reduce' : 'no-preference' },
        ],
      });
      await call('Page.navigate', { url: url + hash });
      await until(() => js(`document.readyState === 'complete' && !!document.querySelector('h1') && location.href === ${JSON.stringify(url + hash)}`), 'Page never loaded');
    },
    // A full-page capture when `full` is set, otherwise the visible viewport.
    async screenshot(file, { full = false } = {}) {
      const shot = await call('Page.captureScreenshot', { format: 'png', fromSurface: true, captureBeyondViewport: full });
      await writeFile(file, Buffer.from(shot.data, 'base64'));
    },
    async close() {
      try {
        // Ask Chromium to shut down gracefully without waiting for a reply it may never send.
        if (!browserClosed && socket?.readyState === WebSocket.OPEN) {
          socket.send(JSON.stringify({ id: ++seq, method: 'Browser.close' }));
        }
        socket?.close();
        if (!(await waitForBrowserClose(3000))) {
          child.kill('SIGTERM');
          if (!(await waitForBrowserClose(3000))) {
            child.kill('SIGKILL');
            if (!(await waitForBrowserClose(3000))) throw new Error('Chromium did not shut down: ' + log);
          }
        }
        // Helpers can release profile handles just after the browser closes; retry briefly.
        await rm(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
      } finally {
        await new Promise(ok => { server.close(ok); server.closeAllConnections(); });
      }
    },
  };

  const port = await until(async () => Number((await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]), 'No DevTools port');
  const pages = await until(async () => {
    const response = await fetch('http://127.0.0.1:' + port + '/json/list');
    return (await response.json()).find(x => x.type === 'page');
  }, 'No page target');
  socket = new WebSocket(pages.webSocketDebuggerUrl);
  await new Promise((ok, no) => {
    socket.addEventListener('open', ok, { once: true });
    socket.addEventListener('error', no, { once: true });
  });
  socket.addEventListener('message', ev => {
    const message = JSON.parse(ev.data);
    if (callbacks.has(message.id)) {
      const callback = callbacks.get(message.id);
      callbacks.delete(message.id);
      callback(message);
    }
  });
  await call('Page.enable');
  return browser;
}
