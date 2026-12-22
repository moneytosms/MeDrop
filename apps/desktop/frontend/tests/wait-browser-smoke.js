// Poll Chromium over the loopback DevTools port in real time. A virtual
// clock can expire before image decoding on shared CPU has actually run.
import {readFile} from 'node:fs/promises';

const [profile, expectedURL] = process.argv.slice(2);
// Chromium startup and the UI workflow need separate bounded budgets; runner
// scheduling can consume the former before the app has started its assertions.
const startupUntil = Date.now() + 45_000;
const workflowBudget = 90_000;
const sleep = (ms) => new Promise(resolve => setTimeout(resolve, ms));

async function run() {
  let target;
  for (; Date.now() < startupUntil && !target; await sleep(100)) {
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
      AbortSignal.timeout(10_000).addEventListener('abort', () => reject(Error('browser connection timed out')));
    });
    const until = Date.now() + workflowBudget;
    let id = 0;
    let copiedDraft = false;
    let lastMarker = '';
    let pollTimeouts = 0;
    class PollTimeout extends Error {}
    const rpc = (method, params, timeoutMs) => {
      const sequence=++id;
      return new Promise((resolve,reject)=>{
        if (ws.readyState !== WebSocket.OPEN) { reject(Error('browser connection closed')); return; }
        const cleanup = () => {
          clearTimeout(timeout);
          ws.removeEventListener('message', onResult);
          ws.removeEventListener('close', onClose);
          ws.removeEventListener('error', onClose);
        };
        const onClose = () => { cleanup(); reject(Error('browser connection closed')); };
        const timeout = setTimeout(() => {
          cleanup();
          reject(new PollTimeout(method + ' timed out'));
        }, Math.max(1, Math.min(timeoutMs, until - Date.now())));
        const onResult = ({data}) => {
          let packet;
          try { packet = JSON.parse(data); }
          catch { cleanup(); reject(Error('invalid browser reply')); return; }
          if (packet.id !== sequence) return;
          cleanup();
          if (packet.error) reject(Error(packet.error.message));
          else resolve(packet.result);
        };
        ws.addEventListener('message', onResult);
        ws.addEventListener('close', onClose);
        ws.addEventListener('error', onClose);
        try { ws.send(JSON.stringify({id:sequence,method,params})); }
        catch (error) { cleanup(); reject(error); }
      });
    };
    for (; Date.now() < until; await sleep(100)) {
      let result;
      try {
        // This expression only reads the page's marker. A delayed response
        // can be discarded safely; a later poll still observes a terminal
        // assertion or the same trusted-input request. Never retry input.
        result=(await rpc('Runtime.evaluate',{expression:'document.body?.dataset.qa ?? ""',returnByValue:true},3000)).result.value;
      } catch (error) {
        if (!(error instanceof PollTimeout)) throw error;
        pollTimeouts++;
        if (pollTimeouts===1) console.warn('Browser marker poll delayed; waiting within the bounded workflow deadline.');
        continue;
      }
      if (!result) continue;
      lastMarker = result;
      if (result==='copy-draft') {
        if(!copiedDraft){
          copiedDraft=true;
          // Chromium is an isolated test profile, and the page prevents the
          // default clipboard write. This generates a trusted copy event.
          const key={modifiers:2,key:'c',code:'KeyC',windowsVirtualKeyCode:67,nativeVirtualKeyCode:67};
          await rpc('Input.dispatchKeyEvent',{...key,type:'rawKeyDown',commands:['Copy']},10_000);
          await rpc('Input.dispatchKeyEvent',{...key,type:'keyUp'},10_000);
        }
        continue;
      }
      console.log('data-qa=' + JSON.stringify(result));
      if (result === 'pass') return;
      throw Error(result);
    }
    throw Error('browser smoke timed out (last marker: ' + (lastMarker || 'none') + '; delayed read-only polls: ' + pollTimeouts + ')');
  } finally {
    ws.close();
  }
}

run().catch(error => { console.error(error.message); process.exitCode = 1; });
