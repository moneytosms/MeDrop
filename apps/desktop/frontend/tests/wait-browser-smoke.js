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
    const copiedDrafts = new Set();
    const rpc = (method, params) => {
      const sequence=++id;
      return new Promise((resolve,reject)=>{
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
        ws.send(JSON.stringify({id:sequence,method,params}));
      });
    };
    for (; Date.now() < until; await sleep(100)) {
      const result=(await rpc('Runtime.evaluate',{expression:'document.body?.dataset.qa ?? ""',returnByValue:true})).result.value;
      if (!result) continue;
      if (['copy-draft','copy-draft-delivered','copy-draft-unconfirmed'].includes(result)) {
        if(!copiedDrafts.has(result)){
          copiedDrafts.add(result);
          // Chromium is an isolated test profile, and the page prevents the
          // default clipboard write. This generates a trusted copy event.
          const key={modifiers:2,key:'c',code:'KeyC',windowsVirtualKeyCode:67,nativeVirtualKeyCode:67};
          await rpc('Input.dispatchKeyEvent',{...key,type:'rawKeyDown',commands:['Copy']});
          await rpc('Input.dispatchKeyEvent',{...key,type:'keyUp'});
        }
        continue;
      }
      if (result.startsWith('shot:')) {
        const [, name, width, height] = result.split(':');
        await rpc('Emulation.setDeviceMetricsOverride',{width:+width,height:+height,deviceScaleFactor:2,mobile:false});
        await sleep(400);
        const spill=(await rpc('Runtime.evaluate',{expression:'document.documentElement.scrollWidth-innerWidth',returnByValue:true})).result.value;
        if(spill>0)throw Error('overflowing: '+name);
        if(process.env.DESKTOP_SCREENSHOTS_DIR){
          await mkdir(process.env.DESKTOP_SCREENSHOTS_DIR,{recursive:true});
          const image=await rpc('Page.captureScreenshot',{format:'png'});
          await writeFile(path.join(process.env.DESKTOP_SCREENSHOTS_DIR,name+'.png'),Buffer.from(image.data,'base64'));
        }
        await rpc('Runtime.evaluate',{expression:'delete document.body.dataset.qa'});
        continue;
      }
      console.log('data-qa=' + JSON.stringify(result));
      if (result === 'pass' && expectedURL.endsWith('#advanced')) {
        // Optional synthetic screenshots from the exact signed-off production
        // bundle. Capture only the disposable fixture UI, never real state.
        const dir=process.env.DESKTOP_SCREENSHOTS_DIR;
        if(dir){
          await mkdir(dir,{recursive:true});
          const evaluate=async expression=>{
            const reply=await rpc('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});
            if(reply.exceptionDetails)throw Error(reply.exceptionDetails.exception?.description||reply.exceptionDetails.text+' in '+expression.slice(0,160));
            return reply.result.value;
          };
          const viewport=async(width,height)=>{
            await rpc('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false});
            await evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
          };
          const click=async selector=>{await evaluate(`(()=>{const el=document.querySelector(${JSON.stringify(selector)});if(!el)throw Error('missing control: '+${JSON.stringify(selector)});el.focus();el.click()})()`);await sleep(150);};
          const grab=async(name,selector)=>{
            const layout=await evaluate(`({visible:!!document.querySelector(${JSON.stringify(selector)})?.getClientRects().length,client:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth,body:document.body.scrollWidth,inner:innerWidth})`);
            console.log(name+' viewport '+JSON.stringify(layout));
            if(!layout.visible||Math.max(layout.scroll,layout.body)>layout.client+1)throw Error('visual screen hidden or overflowing: '+name+' '+JSON.stringify(layout));
            const metrics=await rpc('Page.getLayoutMetrics',{});
            const bounds=metrics.cssContentSize;
            const shot=await rpc('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width:await evaluate('innerWidth'),height:Math.max(bounds.height,await evaluate('innerHeight')),scale:1}});
            await writeFile(path.join(dir,name+'.png'),Buffer.from(shot.data,'base64'));console.log('Captured '+name);
          };
          // The regression fixture used deliberately terse and adversarial
          // names. Use realistic synthetic names only for the visual pass.
          await evaluate(`(()=>{
            const app=window.go.main.App, snapshot=app.Snapshot;
            const names={Right:'Studio Mac',Left:'Personal phone',Beta:'Linux server'};
            app.Snapshot=async()=>{const data=await snapshot();return {...data,status:{...data.status,name:'This workstation'},peers:data.peers.map(peer=>({...peer,name:names[peer.name]||peer.name}))}};
            app.PeerBook=async()=>({favorites:['Studio Mac'],groups:{}});
            discoveryFixture.candidates[0].name='Spare laptop';
            discoveryFixture.candidates.push({name:'Raspberry Pi',address:'100.64.3.9:49821'});
            document.querySelectorAll('details[open]').forEach(e=>{e.open=false});
          })()`);
          await click('nav a[href="#settings"]');
          await evaluate(`(()=>{const select=document.querySelector("label.appearance select");select.value="light";select.dispatchEvent(new Event("change",{bubbles:true}))})()`);
          await click('nav a[href="#devices"]');
          await sleep(2000);
          if(await evaluate(`!!document.querySelector('button[aria-label="Dismiss message"]')`))await click('button[aria-label="Dismiss message"]');
          await viewport(1200,800);await grab('00-devices-wide-light','.devices');
          await viewport(980,700);await grab('01-devices-light','.devices');
          await click('button.header-pair');
          await grab('02-pair-dialog','dialog[open]');
          await rpc('Input.dispatchKeyEvent',{type:'rawKeyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27,nativeVirtualKeyCode:27});
          await rpc('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27,nativeVirtualKeyCode:27});
          await sleep(150);
          if(!await evaluate('!document.querySelector("dialog[open]") && document.activeElement===document.querySelector("button.header-pair")'))throw Error('Escape did not dismiss pairing and return focus');
          await evaluate('document.querySelector(".peer input").focus()');
          await rpc('Input.dispatchKeyEvent',{type:'rawKeyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13,nativeVirtualKeyCode:13});
          await rpc('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13,nativeVirtualKeyCode:13});
          await sleep(150);
          await click('.compose-page .switch button:first-child');await grab('03-send-light','.compose-page');
          await click('nav a[href="#activity"]');await grab('04-activity-light','.activity');
          await click('nav a[href="#inbox"]');await grab('05-inbox-light','.activity');
          await click('nav a[href="#settings"]');await grab('06-settings-light','.settings');
          await evaluate(`(()=>{const select=document.querySelector("label.appearance select");select.value="dark";select.dispatchEvent(new Event("change",{bubbles:true}))})()`);
          await sleep(150);
          await click('nav a[href="#devices"]');await grab('07-devices-dark','.devices');
          await viewport(1200,800);await grab('07b-devices-wide-dark','.devices');
          await viewport(390,844);await grab('08-narrow-dark','.devices');
          await viewport(375,844);await grab('08b-375px-narrow-dark','.devices');
          await click('.candidate-list li button');await grab('09-narrow-pair','dialog[open]');
          await click('dialog button[aria-label="Close pairing"]');
          await evaluate('disconnected=true');
          await sleep(2300);
          await viewport(1200,800);await grab('10-first-use-dark','.start-card');
          await click('.start-card button');await grab('11-connection-choice','dialog[open]');
          await click('dialog button[aria-label="Close connection setup"]');
          console.log('Desktop screenshot and trusted keyboard checks passed.');
        }
        return;
      }
      if (result === 'pass') return;
      throw Error(result);
    }
    throw Error('browser smoke timed out');
  } finally {
    ws.close();
  }
}

run().catch(error => { console.error(error.message); process.exitCode = 1; });
