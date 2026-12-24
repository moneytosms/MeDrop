// Open the shipped HTML through HTTP and inspect actual Chromium layout, no browser dependency.
import { spawn } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtemp, readFile, rm, stat, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, extname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = dirname(fileURLToPath(import.meta.url));
const chrome = process.argv[2];
if (!chrome) throw new Error('Usage: node site/check-browser.mjs /path/to/chrome');
const profile = await mkdtemp(join(tmpdir(), 'medrop-site-browser-'));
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
  socket.addEventListener('message',ev=>{const m=JSON.parse(ev.data);if(callbacks.has(m.id)){const cb=callbacks.get(m.id);callbacks.delete(m.id);cb(m);}});
  await call('Page.enable');
  for (const [width,theme] of [[1440,'light'],[760,'light'],[390,'light'],[320,'dark'],[1440,'dark']]) {
    await call('Emulation.setDeviceMetricsOverride',{width,height:960,deviceScaleFactor:1,mobile:false});
    await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]});
    await call('Page.navigate',{url});
    await until(()=>js(`document.readyState==='complete' && !!document.querySelector('h1') && location.href===${JSON.stringify(url)}`),'Page never loaded');
    const layout=await js(`({
      viewport:innerWidth, page:document.documentElement.scrollWidth,
      images:[...document.images].every(x=>x.complete&&x.naturalWidth>0) && document.querySelector(".app-preview img").naturalWidth===1200 && document.querySelector(".app-preview img").naturalHeight===800,
      nav:[...document.querySelectorAll('a[href^="#"]')].every(a=>document.querySelector(a.hash)),
      target:document.querySelector('.download-apk').href.endsWith('/releases/download/v0.1.0-preview.6/MeDrop-0.1.0-preview.6-debug.apk') && [...document.querySelectorAll('.hero .primary,.closing .primary')].every(a=>a.hash==='#platforms'),
      androidQualification:document.querySelector('#download-android').textContent.includes('Android 11+ to receive.') && document.querySelector('#download-android').textContent.includes('Published APK: private QR, text and binary transfers, and file pickers passed on an API 35 emulator.') && document.querySelector('#download-android').textContent.includes('use disposable data only.') && document.querySelector('.download-apk').textContent.includes('test APK') && document.querySelector('.download-apk').classList.contains('primary'),
      theme:getComputedStyle(document.documentElement).getPropertyValue('--bg').trim(),
      disclaimer:document.querySelector('.disclosure').textContent.toLowerCase().includes('not a stable v1')
    })`);
    if(layout.page>width||!layout.images||!layout.nav||!layout.target||!layout.androidQualification||!layout.disclaimer||layout.theme!==(theme==='dark'?'#101722':'#fbfcfe')) {
      throw new Error('Unexpected rendered landing layout '+width+'/'+theme+': '+JSON.stringify(layout));
    }
    const anchor=await js(`document.querySelector('nav a[href="#testing"]').click(); location.hash`);
    if(anchor!=='#testing') throw new Error('Testing section navigation failed');
    // Return to top before taking a screenshot of the actual interface.
    await js('window.scrollTo(0,0)');
    if(process.env.SITE_SCREENSHOT_DIR && ((width===1440&&theme==='light')||(width===390&&theme==='light')||(width===1440&&theme==='dark'))) {
      const shot=await call('Page.captureScreenshot',{format:'png',fromSurface:true});
      await writeFile(join(process.env.SITE_SCREENSHOT_DIR,`landing-${width}-${theme}.png`),Buffer.from(shot.data,'base64'));
    }
    console.log(`Chromium ${width}px ${theme}: no horizontal overflow, local assets, preview label, navigation and release links passed`);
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
