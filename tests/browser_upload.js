// Drive Chromium's share page using a fresh profile and a private CDP pipe.
const { spawn } = require('node:child_process');
const { stat } = require('node:fs/promises');
const { join } = require('node:path');
const [chrome, profile, pin, target, file, saveTo] = process.argv.slice(2);
const browser = spawn(chrome, [
  '--headless', '--disable-gpu', '--no-first-run', '--no-proxy-server',
  '--disable-background-networking', '--disable-dev-shm-usage',
  '--remote-debugging-pipe', `--user-data-dir=${profile}`,
  `--ignore-certificate-errors-spki-list=${pin}`, 'about:blank'
], { stdio: ['ignore', 'ignore', process.env.BROWSER_TEST_DEBUG ? 'inherit' : 'ignore', 'pipe', 'pipe'] });

let stage = 'start';
let id = 0, buffer = '', sessionId;
const pending = new Map();
const hardTimeout = setTimeout(() => finish(Error(`Browser timed out: ${stage}`)), 25000);
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
function finish(error) {
  clearTimeout(hardTimeout);
  if (error) console.error(`Browser stage: ${stage}`, error);
  browser.kill('SIGKILL');
  process.exit(error ? 1 : 0);
}
browser.on('error', finish);
let closing = false;
browser.on('exit', code => finish(closing ? undefined : Error(`Browser exited unexpectedly (${code}) at ${stage}`)));
browser.stdio[3].on('error', finish);
browser.stdio[4].setEncoding('utf8');
browser.stdio[4].on('data', chunk => {
  buffer += chunk;
  let boundary;
  while ((boundary = buffer.indexOf('\x00')) >= 0) {
    const data = JSON.parse(buffer.slice(0, boundary));
    buffer = buffer.slice(boundary + 1);
    const handler = pending.get(data.id);
    if (!handler) continue;
    pending.delete(data.id);
    handler(data);
  }
});

const call = (method, params = {}, tab = true) => new Promise((resolve, reject) => {
  const n = ++id;
  pending.set(n, data => data.error ? reject(Error(data.error.message)) : resolve(data.result));
  browser.stdio[3].write(JSON.stringify({ id: n, method, params, sessionId: tab ? sessionId : undefined }) + '\x00');
});

async function eventually(fn) {
  for (let i = 0; i < 160; i++) {
    const value = await fn();
    if (value) return value;
    await sleep(65);
  }
  throw Error(`Browser did not reach expected state: ${stage}`);
}

(async () => {
  const { targetId } = await call('Target.createTarget', { url: 'about:blank' }, false);
  ({ sessionId } = await call('Target.attachToTarget', { targetId, flatten: true }, false));
  await call('Emulation.setDeviceMetricsOverride', { width: 320, height: 640, deviceScaleFactor: 1, mobile: true });
  if (saveTo) {
    stage = 'download preview';
    await call('Browser.setDownloadBehavior', {behavior:'allow', downloadPath:saveTo}, false);
    await call('Page.navigate', {url:target});
    await eventually(async () => {
      const { result } = await call('Runtime.evaluate', {
        expression: "document.body?.innerText.includes('Download attempts left: 1') && document.documentElement.scrollWidth === innerWidth && document.querySelector('.capability')?.textContent === 'Temporary link' && document.querySelector('.file-summary svg')?.getAttribute('aria-hidden') === 'true'",
        returnByValue:true
      });
      return result.value;
    });
    stage = 'use download button';
    await call('Runtime.evaluate', {expression:"document.querySelector('a.action').click()"});
    await eventually(async () => {
      try { return (await stat(join(saveTo, file))).isFile(); } catch (error) {
        if (error.code !== 'ENOENT') throw error;
        return false;
      }
    });
    return;
  }
  stage = 'find file input';
  await call('Page.navigate', { url: target });
  await eventually(async () => {
    const { result } = await call('Runtime.evaluate', {
      expression: "document.readyState === 'complete' && !!document.querySelector('input[type=file]')",
      returnByValue: true
    });
    return result.value;
  });
  const nodeId = await eventually(async () => {
    try {
      const { root } = await call('DOM.getDocument');
      const input = await call('DOM.querySelector', { nodeId: root.nodeId, selector: 'input[type=file]' });
      return input.nodeId;
    } catch (error) {
      // During navigation Chromium can invalidate the just-returned node ID.
      if (error.message.includes('Could not find node with given id')) return false;
      throw error;
    }
  });
  stage = 'verify narrow layout and allowed styling';
  const { result: layout } = await call('Runtime.evaluate', {
    expression: "document.documentElement.scrollWidth === innerWidth && getComputedStyle(document.querySelector('main')).borderTopLeftRadius === '24px' && document.querySelector('label').control.id === 'file' && document.querySelector('.capability').textContent === 'Temporary link' && getComputedStyle(document.querySelector('h1')).textAlign === 'center'",
    returnByValue: true
  });
  if (!layout.value) throw Error('Upload page layout or stylesheet did not apply');
  stage = 'check dark appearance and keyboard focus';
  await call('Emulation.setEmulatedMedia', {features:[{name:'prefers-color-scheme', value:'dark'}]});
  const { result: dark } = await call('Runtime.evaluate', {
    expression: "document.querySelector('#file').focus(); document.documentElement.scrollWidth === innerWidth && getComputedStyle(document.querySelector('main')).backgroundColor === 'rgb(30, 38, 49)' && document.activeElement.id === 'file' && getComputedStyle(document.activeElement).outlineStyle === 'solid'",
    returnByValue: true
  });
  if (!dark.value) throw Error('Dark appearance or keyboard focus did not apply');
  await call('Emulation.setEmulatedMedia', {features:[{name:'prefers-color-scheme', value:'light'}]});
  stage = 'populate and submit form';
  await call('DOM.setFileInputFiles', { nodeId, files: [file] });
  await call('Runtime.evaluate', { expression: "setTimeout(() => document.querySelector('form').requestSubmit(), 50)" });
  stage = 'wait for receipt';
  await eventually(async () => {
    const { result } = await call('Runtime.evaluate', {
      expression: "document.querySelector('h1')?.textContent", returnByValue: true
    });
    if (result.value && result.value !== 'Send a file' && result.value !== 'File received') {
      throw Error('Unexpected browser heading: ' + result.value.slice(0, 80));
    }
    return result.value === 'File received';
  });
  stage = 'verify inert receipt';
  const { result: receipt } = await call('Runtime.evaluate', {
    expression: "document.querySelector('main').textContent.includes('This link cannot accept another one.') && !document.querySelector('form, script') && document.documentElement.scrollWidth === innerWidth",
    returnByValue: true
  });
  if (!receipt.value) throw Error('The receipt must fit the viewport without another upload form');
  stage = 'reopen the used upload link as a GET';
  await call('Page.navigate', { url: target });
  await eventually(async () => {
    const { result } = await call('Runtime.evaluate', {
      expression: "document.querySelector('h1')?.textContent === 'Upload link already used' && !document.querySelector('form, script')",
      returnByValue: true
    });
    return result.value;
  });
})().then(() => {
  // Let Chromium finish writing its profile, or removing the folder can fail.
  stage = 'close browser';
  closing = true;
  call('Browser.close', {}, false).catch(finish);
}, finish);
