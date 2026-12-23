// Exercise the local-only animated transfer demo in the shipped site, with no browser dependency.
import { spawn } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtemp, readFile, rm, stat, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, extname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = dirname(fileURLToPath(import.meta.url));
const chrome = process.argv[2];
if (!chrome) throw new Error('Usage: node site/check-motion.mjs /path/to/chrome');
const profile = await mkdtemp(join(tmpdir(), 'medrop-site-motion-'));
const mime = { '.html':'text/html; charset=utf-8', '.css':'text/css; charset=utf-8', '.js':'application/javascript; charset=utf-8', '.svg':'image/svg+xml', '.png':'image/png', '.webp':'image/webp' };
const server = createServer(async (req,res) => {
  try {
    const route = new URL(req.url, 'http://localhost').pathname;
    const target = resolve(root, route === '/' ? 'index.html' : '.'+route);
    if (target !== join(root,'index.html') && !target.startsWith(join(root,'assets')+sep)) {
      res.writeHead(404).end(); return;
    }
    if (!(await stat(target)).isFile()) throw new Error('Not a file');
    res.writeHead(200,{'Content-Type':mime[extname(target)] ?? 'application/octet-stream'});
    res.end(await readFile(target));
  } catch { res.writeHead(404).end(); }
});
await new Promise((ok,reject)=>{server.once('error',reject);server.listen(0,'127.0.0.1',ok);});
const url = 'http://127.0.0.1:'+server.address().port+'/';
const child = spawn(chrome, ['--headless','--no-sandbox','--disable-dev-shm-usage','--disable-gpu',
  '--disable-background-networking','--remote-debugging-port=0','--remote-allow-origins=*',
  '--user-data-dir='+profile,'about:blank'], { stdio:['ignore','ignore','pipe'] });
let socket;
let log = '';
let spawnError;
let browserClosed=false;
// Register immediately: the close event follows process exit AND stdio closure,
// so a wrapper or Chromium descendant cannot race the profile removal as easily.
const childClosed=new Promise(ok=>child.once('close',()=>{browserClosed=true;ok();}));
child.once('error',error=>{spawnError=error;});
child.stderr.on('data', chunk => { log=(log+chunk.toString()).slice(-6000); });
const wait = ms => new Promise(ok=>setTimeout(ok,ms));
async function waitForBrowserClose(ms) {
  if(browserClosed) return true;
  let timer;
  try {
    return await Promise.race([
      childClosed.then(()=>true),
      new Promise(ok=>{timer=setTimeout(()=>ok(false),ms);})
    ]);
  } finally {
    clearTimeout(timer);
  }
}
async function until(fn, explanation) {
  for(let i=0;i<200;i++){
    try { const value = await fn(); if(value) return value; } catch {}
    if (spawnError) throw spawnError;
    if (browserClosed || child.exitCode !== null || child.signalCode !== null) throw new Error('Chromium exited: '+log);
    await wait(100);
  }
  throw new Error(explanation+'\n'+log);
}
let seq=0;
const externalRequests=[];
const callbacks=new Map();
async function call(method,params={}) {
  const id=++seq;
  return new Promise((yes,no)=>{
    const timeout=setTimeout(()=>{callbacks.delete(id);no(new Error('CDP timeout: '+method));},20000);
    callbacks.set(id,(reply)=>{clearTimeout(timeout); if(reply.error) no(new Error(JSON.stringify(reply.error))); else yes(reply.result);});
    socket.send(JSON.stringify({id,method,params}));
  });
}
async function js(expression) {
  const r=await call('Runtime.evaluate',{expression,returnByValue:true});
  if(r.exceptionDetails) throw new Error(JSON.stringify(r.exceptionDetails));
  return r.result.value;
}
try {
  const port=await until(async()=>Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]),'No DevTools port');
  const pages=await until(async()=>{const response=await fetch('http://127.0.0.1:'+port+'/json/list');const rows=await response.json();return rows.find(x=>x.type==='page');},'No page target');
  socket=new WebSocket(pages.webSocketDebuggerUrl);
  await new Promise((ok,no)=>{socket.addEventListener('open',ok,{once:true});socket.addEventListener('error',no,{once:true});});
  socket.addEventListener('message',ev=>{const m=JSON.parse(ev.data);if(callbacks.has(m.id)){const cb=callbacks.get(m.id);callbacks.delete(m.id);cb(m);} if(m.method==='Network.requestWillBeSent'&&!m.params.request.url.startsWith(url)&&!m.params.request.url.startsWith('data:')) externalRequests.push(m.params.request.url);});

  await call('Page.enable');
  await call('Network.enable');
  for(const [width,theme,motion] of [[1440,'light','no-preference'],[1440,'dark','reduce'],[760,'light','reduce'],[760,'dark','reduce'],[390,'light','no-preference'],[390,'dark','reduce'],[320,'light','reduce'],[320,'dark','reduce']]) {
    await call('Emulation.setDeviceMetricsOverride',{width,height:960,deviceScaleFactor:1,mobile:false});
    await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme},{name:'prefers-reduced-motion',value:motion}]});
    const pageURL=url+'?fixture='+width+'-'+theme;
    await call('Page.navigate',{url:pageURL});
    await until(()=>js(`document.readyState==='complete' && location.href===${JSON.stringify(pageURL)} && !!document.querySelector('#demo-send') && !document.querySelector('#demo-send').disabled`),'Demo did not initialize');
    const layout=await js("({width:innerWidth,content:document.documentElement.scrollWidth,images:[...document.images].every(x=>x.complete&&x.naturalWidth>0),theme:getComputedStyle(document.documentElement).getPropertyValue('--bg').trim()})");
    if(layout.width!==width||layout.content>width||!layout.images||layout.theme!==(theme==='dark'?'#101722':'#fbfcfe')) throw new Error('Bad demo layout '+JSON.stringify(layout));
    await js("document.querySelector('.peer[data-peer=laptop]').focus()");
    await call('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',windowsVirtualKeyCode:32,nativeVirtualKeyCode:32});
    await call('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32,nativeVirtualKeyCode:32});
    if(!(await js("document.querySelector('.peer[data-peer=laptop]').getAttribute('aria-pressed')==='true' && document.querySelector('#demo-target').textContent==='To Laptop'"))) throw new Error('Keyboard recipient selection failed');
    const first=await js("document.querySelector('#demo-send').click(); ({phase:document.querySelector('#demo').dataset.phase, animation:getComputedStyle(document.querySelector('.packet')).animationName,sendDisabled:document.querySelector('#demo-send').disabled})");
    if(motion==='reduce') {
      if(first.phase!=='done'||first.animation!=='none'||first.sendDisabled) throw new Error('Reduced motion did not complete immediately '+JSON.stringify(first));
    } else {
      if(first.phase!=='sending'||first.animation!=='send-file'||!first.sendDisabled) throw new Error('Sample transfer animation not active '+JSON.stringify(first));
    }
    await until(()=>js("document.querySelector('#demo').dataset.phase==='done' && document.querySelector('#demo-status').textContent==='Demo complete. No actual file was sent.'"),'Sample did not complete');
    await js("document.querySelector('.peer[data-peer=server]').click(); document.querySelector('#demo-send').click()");
    await until(()=>js("document.querySelector('#demo').dataset.phase==='done' && document.querySelector('#demo-target').textContent==='To Server'"),'Second sample did not complete for chosen peer');

    await until(()=>js("!document.querySelector('.download-tabs').hidden && !document.querySelector('#copy-install').hidden"),'Download controls not initialized');
    const activePlatform=()=>js("document.querySelector('.download-tabs [aria-selected=true]').dataset.platform");
    const fits=()=>js("document.documentElement.scrollWidth<=innerWidth");
    if(await activePlatform()!=='android') throw new Error('Wrong default platform');
    await js("document.querySelector('#tab-android').focus()");
    const key=async(name,code,vkey)=>{
      await call('Input.dispatchKeyEvent',{type:'keyDown',key:name,code,windowsVirtualKeyCode:vkey,nativeVirtualKeyCode:vkey});
      await call('Input.dispatchKeyEvent',{type:'keyUp',key:name,code,windowsVirtualKeyCode:vkey,nativeVirtualKeyCode:vkey});
    };
    await key('ArrowRight','ArrowRight',39);
    if(await activePlatform()!=='macos'||!await js("document.activeElement.id==='tab-macos' && !document.querySelector('#download-macos').hidden && document.querySelector('#download-android').hidden")) throw new Error('Keyboard platform navigation failed');
    const macLinks=await js("[...document.querySelectorAll('#download-macos .package-link')].map(a=>a.href)");
    if(!await fits()||macLinks.length!==4||!macLinks.some(x=>x.endsWith('desktop-0.1.0-preview.3-darwin-arm64.zip'))||!macLinks.some(x=>x.endsWith('desktop-0.1.0-preview.3-darwin-amd64.zip'))) throw new Error('Incorrect macOS packages');
    if(process.env.SITE_SCREENSHOT_DIR && ((width===1440&&theme==='light')||(width===390&&theme==='light'))) {
      await js("document.querySelector('#platforms').scrollIntoView({block:'start'}); document.activeElement.blur()");
      const downloadShot=await call('Page.captureScreenshot',{format:'png',fromSurface:true});
      await writeFile(join(process.env.SITE_SCREENSHOT_DIR,`downloads-${width}-${theme}.png`),Buffer.from(downloadShot.data,'base64'));
    }
    await js("document.querySelector('#tab-windows').click()");
    if(await activePlatform()!=='windows') throw new Error('Pointer platform selection failed');
    const windowsLinks=await js("[...document.querySelectorAll('#download-windows .package-link')].map(a=>a.href)");
    if(!await fits()||windowsLinks.length!==3||windowsLinks.some(x=>x.endsWith('desktop-0.1.0-preview.3-windows-arm64.zip'))||!windowsLinks.some(x=>x.endsWith('device-share-0.1.0-preview.3-windows-arm64.zip'))) throw new Error('Incorrect Windows ARM64 scope');
    await js("document.querySelector('#tab-windows').focus()");
    await key('End','End',35);
    if(!await fits()||await activePlatform()!=='linux'||!await js("[...document.querySelectorAll('#download-linux .package-link')].some(a=>a.href.endsWith('linux-arm64.tar.gz'))")) throw new Error('End key and Linux archives failed');
    await key('Home','Home',36);
    if(await activePlatform()!=='android'||!await js("document.querySelector('.download-apk').href.endsWith('MeDrop-0.1.0-preview.3-debug.apk')")) throw new Error('Android APK link or Home key failed');
    // Stub writeText: no test writes to the actual OS clipboard. Check explicit
    // copy action and failure messaging for the visible download command only.
    await js("Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.copiedCommand=text}}}); document.querySelector('#copy-install').click()");
    await until(()=>js("window.copiedCommand===document.querySelector('#install-command').textContent && document.querySelector('#copy-status').textContent==='Download command copied.'"),'Explicit copy failed');
    if(!(await js("window.copiedCommand.includes('/releases/download/v0.1.0-preview.3/install.sh') && !window.copiedCommand.includes(' | ') && !window.copiedCommand.includes('sh install.sh')"))) throw new Error('Unsafe copied installer command');
    await js("Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async()=>{throw Error('denied')}}}); document.querySelector('#copy-install').click()");
    await until(()=>js("document.querySelector('#copy-status').textContent.includes('Select the command')"),'Copy fallback not shown');
    if(!(await js("document.documentElement.scrollWidth<=innerWidth"))) throw new Error('Download controls cause horizontal overflow');
    if(externalRequests.length) throw new Error('Unexpected external request '+externalRequests.join(', '));
    await js("document.querySelector('.peer[data-peer=phone]').click(); document.activeElement.blur(); window.scrollTo(0,0)");
    if(process.env.SITE_SCREENSHOT_DIR && ((width===1440&&theme==='light')||(width===390&&theme==='light')||(width===1440&&theme==='dark'))) {
      await wait(700);
      const shot=await call('Page.captureScreenshot',{format:'png',fromSurface:true});
      await writeFile(join(process.env.SITE_SCREENSHOT_DIR,`landing-${width}-${theme}.png`),Buffer.from(shot.data,'base64'));
      if(width===1440&&theme==='light') {
        await js("document.querySelector('#interface').scrollIntoView({block:'start'})");
        const preview=await call('Page.captureScreenshot',{format:'png',fromSurface:true});
        await writeFile(join(process.env.SITE_SCREENSHOT_DIR,'landing-interface.png'),Buffer.from(preview.data,'base64'));
      }
    }
    console.log(`Chromium ${width}px ${theme} ${motion}: keyboard, selection, transfer replay, reduced-motion policy, local-only requests, platform downloads, keyboard and command copy passed`);
  }

} finally {
  try {
    // Prefer a graceful Chromium shutdown, so profile-writing helpers finish.
    // Send the close command without awaiting a CDP reply: the browser itself
    // may close the socket before replying.
    if(!browserClosed && socket?.readyState===WebSocket.OPEN) {
      socket.send(JSON.stringify({id:++seq,method:'Browser.close'}));
    }
    socket?.close();
    if(!(await waitForBrowserClose(3000))) {
      child.kill('SIGTERM');
      if(!(await waitForBrowserClose(3000))) {
        child.kill('SIGKILL');
        if(!(await waitForBrowserClose(3000))) throw new Error('Chromium did not shut down: '+log);
      }
    }
    // Chromium/Crashpad helpers can still release directory handles just after
    // the browser closes. Node's bounded retries handle transient ENOTEMPTY,
    // EBUSY or EPERM without suppressing a persistent cleanup failure.
    await rm(profile,{recursive:true,force:true,maxRetries:10,retryDelay:100});
  } finally {
    // Even on a persistent profile-cleanup error, close our loopback server.
    await new Promise(ok=>{server.close(ok);server.closeAllConnections();});
  }
}
