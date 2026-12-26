// Poll Chromium over the loopback DevTools port in real time. A virtual
// clock can expire before image decoding on shared CPU has actually run.
import {readFile, mkdir, writeFile} from 'node:fs/promises';
import path from 'node:path';

const [profile, expectedURL] = process.argv.slice(2);
const until = Date.now() + 90_000;
const sleep = (ms) => new Promise(resolve => setTimeout(resolve, ms));

async function run() {
  let target;
  for (; Date.now() < until && !target; await sleep(100)) {
    try {
      const port = Number((await readFile(profile + '/DevToolsActivePort', 'utf8')).split('\n')[0]);
      if (!Number.isInteger(port) || port < 1 || port > 65_535) continue;
      const tabs = await (await fetch('http://127.0.0.1:' + port + '/json/list', {signal: AbortSignal.timeout(1000)})).json();
      target = tabs.find(tab => tab.type === 'page' && tab.url === expectedURL);
    } catch {
      // The browser may still be starting.
    }
  }
  if (!target) throw Error('browser test page unavailable');
  const wsURL = new URL(target.webSocketDebuggerUrl);
  if (wsURL.protocol !== 'ws:' || wsURL.hostname !== '127.0.0.1') throw Error('expected local browser debugging');
  const ws = new WebSocket(wsURL);
  try {
    await new Promise((resolve, reject) => {
      ws.addEventListener('open', resolve, {once: true});
      ws.addEventListener('error', reject, {once: true});
      AbortSignal.timeout(3000).addEventListener('abort', () => reject(Error('browser connection timed out')));
    });
    let id = 0;
    const rpc = (method, params) => {
      const sequence = ++id;
      return new Promise((resolve, reject) => {
        const timeout = setTimeout(() => reject(Error('browser test poll timed out')), 3000);
        const onResult = ({data}) => {
          const packet = JSON.parse(data);
          if (packet.id !== sequence) return;
          clearTimeout(timeout);
          ws.removeEventListener('message', onResult);
          if (packet.error) reject(Error(packet.error.message));
          else resolve(packet.result);
        };
        ws.addEventListener('message', onResult);
        ws.send(JSON.stringify({id: sequence, method, params}));
      });
    };
    for (; Date.now() < until; await sleep(100)) {
      const result = (await rpc('Runtime.evaluate', {expression: 'document.body?.dataset.qa ?? ""', returnByValue: true})).result.value;
      if (!result) continue;
      if (result.startsWith('shot:')) {
        const [, name, width, height] = result.split(':');
        await rpc('Emulation.setDeviceMetricsOverride', {width: +width, height: +height, deviceScaleFactor: 2, mobile: false});
        await sleep(250);
        const spill = (await rpc('Runtime.evaluate', {expression: 'document.documentElement.scrollWidth-innerWidth', returnByValue: true})).result.value;
        if (spill > 1) throw Error('overflowing: ' + name + ' by ' + spill + 'px');
        if (process.env.DESKTOP_SCREENSHOTS_DIR) {
          await mkdir(process.env.DESKTOP_SCREENSHOTS_DIR, {recursive: true});
          const image = await rpc('Page.captureScreenshot', {format: 'png'});
          await writeFile(path.join(process.env.DESKTOP_SCREENSHOTS_DIR, name + '.png'), Buffer.from(image.data, 'base64'));
        }
        await rpc('Runtime.evaluate', {expression: 'delete document.body.dataset.qa'});
        continue;
      }
      console.log('data-qa=' + JSON.stringify(result));
      if (result === 'pass') return;
      throw Error(result);
    }
    throw Error('browser smoke timed out');
  } finally {
    ws.close();
  }
}

run().catch(error => { console.error(error.message); process.exitCode = 1; });
