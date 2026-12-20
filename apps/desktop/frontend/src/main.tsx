import {useCallback, useEffect, useRef, useState} from 'react';
import {createRoot} from 'react-dom/client';
import './style.css';

type Permissions = {files:boolean,text:boolean,clipboard:boolean};
type Peer = {name:string,address:string,fingerprint:string,endpoints?:string[],permissions?:Permissions};
type QueueAction = "cancel"|"retry"|"prioritize"|"discard"|"pause"|"resume";
type Theme = "system"|"light"|"dark";
type Entry = {progress?:unknown,id?:string,peer?:string,name?:string,path?:string,paths?:string[],sender?:string,filename?:string,kind?:string,text?:string,status?:string,state?:string,error?:string};
type Snapshot = {status:Peer,peers:Peer[]|null,inbox:Entry[]|null,queue:Entry[]|null};
type PeerBook = {favorites:string[], groups:Record<string,string[]>};
type OfferReceipt = {offer_id:string,expires:string};
type Backend = {
 PeerBook():Promise<PeerBook>; SetFavorite(peer:string,pin:string,enabled:boolean):Promise<void>;
 OfferClipboard(peer:string,pin:string,text:string):Promise<OfferReceipt>; CancelClipboardOffer(id:string):Promise<boolean>; PullClipboard(peer:string,pin:string):Promise<string>;
 Snapshot():Promise<Snapshot>; Send(peer:string,pin:string, paths:string[], text:string):Promise<void>;
 SendClipboard(peer:string,pin:string,text:string):Promise<void>;
 StartClipboardForwarding(peer:string,pin:string):Promise<void>; StopClipboardForwarding():Promise<void>; PollClipboardForwarding():Promise<void>;
 ChooseFiles():Promise<string[]>; ChooseFolder():Promise<string>; PasteClipboard():Promise<string>;
 SaveInbox(path:string):Promise<boolean>; InboxText(path:string):Promise<string>; CopyText(text:string):Promise<void>; Pair(name:string,address:string,fingerprint:string):Promise<void>;
 PreviewPairCard(raw:string):Promise<{name:string,address:string,fingerprint:string}>;
 Revoke(name:string,fingerprint:string):Promise<void>;
 QueueAction(id:string,action:QueueAction):Promise<void>;
 QuickShare():Promise<boolean>;
 CanStartDaemon():Promise<boolean>;
 StartLocalDaemon():Promise<void>;
 SetPeerPermissions(name:string,fingerprint:string,p:Permissions):Promise<void>;
};
declare global { interface Window {
 go?:{main:{App:Backend}};
 runtime?:{OnFileDrop?(fn:(x:number,y:number,paths:string[])=>void, targetOnly:boolean):void;OnFileDropOff?():void};
}}
const bridge=()=>{const b=window.go?.main.App;if(!b)throw new Error('Open the installed desktop application to connect to the local daemon.');return b};
const displayPath=(s:string)=>s.split(/[\\/]/).at(-1)||s;
const entryLabel=(entry:Entry)=>entry.name||entry.filename||(entry.path?displayPath(entry.path):'')||((entry.paths||[]).map(displayPath).join(", "))||entry.kind||'Transfer';
const errorText=(e:unknown)=>e instanceof Error?e.message:String(e);
const phaseLabel={preparing:'Preparing transfer',streaming:'Streaming data',awaiting_receipt:'Confirming receipt'};
const byteCount=(n:unknown):n is number=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=0;
function formatBytes(n:number) {
 const units=['B','KiB','MiB','GiB','TiB','PiB'];
 const band=n===0?0:Math.min(units.length-1,Math.floor(Math.log(n)/Math.log(1024)));
 return new Intl.NumberFormat(undefined,{maximumSignificantDigits:3}).format(n/(1024**band))+' '+units[band]!;
}
function QueueProgress({entry}:{entry:Entry}) {
 if(entry.status!=='sending')return null;
 const p=entry.progress as Record<string,unknown>|undefined;
 if(!p||typeof p!=='object'||!(p.phase==='preparing'||p.phase==='streaming'||p.phase==='awaiting_receipt'))return null;
 const {phase,total_bytes:total,streamed_bytes:streamed,acknowledged_bytes:ack,bytes_per_second:rate,eta_seconds:eta}=p;
 const validBytes=byteCount(total)&&byteCount(streamed)&&byteCount(ack)&&ack<=streamed&&streamed<=total;
 const bounded=validBytes&&total>0&&phase!=='preparing';
 const showRate=phase==='streaming'&&bounded&&typeof rate==='number'&&Number.isFinite(rate)&&rate>=1&&rate<=Number.MAX_SAFE_INTEGER;
 const showEta=showRate&&streamed<total&&typeof eta==='number'&&Number.isFinite(eta)&&eta>=0&&eta<86400;
 return <div className="queue-progress">
  <strong>{phaseLabel[phase]}</strong>
  {bounded&&<><progress aria-label="Transfer data streamed, pending final confirmation" max={100} value={Math.min(99,Math.floor(streamed/total*100))}/>
   <small>{formatBytes(streamed)} streamed (may include resumed data) · {formatBytes(ack)} confirmed of {formatBytes(total)}</small></>}
  {showRate&&<small>{formatBytes(rate)}/s{showEta?` · About ${Math.max(1,Math.ceil(eta))} s left to stream`:''}</small>}
 </div>;
}
function App(){
 const [outgoingOffer,setOutgoingOffer]=useState<OfferReceipt & {peer:string}>();
 const [book,setBook]=useState<PeerBook>();const [pulled,setPulled]=useState<{pin:string,peer:string,text:string}>();
 const [data,setData]=useState<Snapshot>();const [connectionError,setConnectionError]=useState('');
 const [actionError,setActionError]=useState('');const [announcement,setAnnouncement]=useState('');
 const [selected,setSelected]=useState('');const [selectedPin,setSelectedPin]=useState('');const [filter,setFilter]=useState('');const search=useRef<HTMLInputElement>(null);const [paths,setPaths]=useState<string[]>([]);
 const [message,setMessage]=useState('');const [compose,setCompose]=useState<'files'|'text'|'clipboard'>('files');
 const [panel,setPanel]=useState<'inbox'|'queue'>('queue');const [showPair,setShowPair]=useState(false);
 const [preview,setPreview]=useState<{path:string,text:string}>();
 const [name,setName]=useState('');const [addr,setAddr]=useState('');const [pin,setPin]=useState('');
 const [card,setCard]=useState('');const [verified,setVerified]=useState(false);
 const [forward,setForward]=useState<{name:string,pin:string}>();
 const [busy,setBusy]=useState(false);const [canStart,setCanStart]=useState(false);
 useEffect(()=>{void window.go?.main.App?.CanStartDaemon?.().then(setCanStart).catch(()=>{})},[]);
 const [theme,setTheme]=useState<Theme>(()=>{try{const t=localStorage.getItem('device-share-theme');return t==='light'||t==='dark'?t:'system'}catch{return 'system'}});
 useEffect(()=>{document.documentElement.dataset.theme=theme;try{localStorage.setItem('device-share-theme',theme)}catch{/* unavailable in this WebView */}},[theme]);
 useEffect(()=>{let mounted=true;const b=window.go?.main.App;if(b?.QuickShare)void b.QuickShare().then(quick=>{if(quick&&mounted)search.current?.focus()}).catch(()=>{});return()=>{mounted=false}},[]);
 const add=useCallback((next:string[])=>{setPaths(current=>[...new Set([...current,...next])]);setCompose('files')},[]);
 const refreshId=useRef(0);const fastQueue=useRef(false);
 const update=useCallback(async()=>{
   const id=++refreshId.current;
   try{const snapshot=await bridge().Snapshot();
    if(id!==refreshId.current)return;
    setData(snapshot);setConnectionError('');
    fastQueue.current=snapshot.queue?.some(item=>item.status==='sending'&&!!item.progress)??false;
    try{const nextBook=await bridge().PeerBook();if(id===refreshId.current)setBook(nextBook);}
    catch{if(id===refreshId.current)setBook(undefined);}}
   catch(e){if(id===refreshId.current){fastQueue.current=false;setConnectionError(errorText(e));}}
 },[]);
 useEffect(()=>{let active=true;let task:ReturnType<typeof setTimeout>;const loop=async()=>{await update();if(active) task=setTimeout(loop,fastQueue.current&&document.visibilityState==='visible'?600:1800);};void loop();return()=>{active=false;clearTimeout(task);}},[update]);
 useEffect(()=>{window.runtime?.OnFileDrop?.((_x,_y,dropped)=>add(dropped),true);
   return()=>window.runtime?.OnFileDropOff?.();},[add]);
 async function act(operation:()=>Promise<void>){
  if(busy)return;setBusy(true);setActionError('');setAnnouncement('');
  try{await operation();await update()}catch(e){setActionError(errorText(e))}finally{setBusy(false)}
 }
 useEffect(()=>{
   const shortcut=(e:KeyboardEvent)=>{if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){e.preventDefault();search.current?.focus();search.current?.select();}};
   window.addEventListener('keydown',shortcut);return()=>window.removeEventListener('keydown',shortcut);
 },[]);
 const peers=[...(data?.peers??[])].sort((a,b)=>(Number(book?.favorites.includes(b.name)??false)-Number(book?.favorites.includes(a.name)??false))||a.name.localeCompare(b.name));const peer=peers.find(p=>p.name===selected&&p.fingerprint===selectedPin);
 const permissions=peer?.permissions??{files:true,text:true,clipboard:true};
 const stopForward=async()=>{await bridge().StopClipboardForwarding();setForward(undefined);};
 useEffect(()=>{
  if(!forward)return;
  let alive=true;let timer:ReturnType<typeof setTimeout>;
  const poll=async()=>{
   try{
    if(document.visibilityState==='visible'&&document.hasFocus())await bridge().PollClipboardForwarding();
   }catch(e){
    if(alive){void bridge().StopClipboardForwarding().catch(()=>{});setForward(undefined);setActionError('Clipboard forwarding stopped: '+errorText(e));}
   }
   if(alive)timer=setTimeout(poll,1600);
  };
  timer=setTimeout(poll,1600);
  return()=>{alive=false;clearTimeout(timer);};
 },[forward]);
 const forwardPeer=data?.peers?.find(p=>p.name===forward?.name&&p.fingerprint===forward?.pin);
 useEffect(()=>{if(forward&&data&&!forwardPeer){void bridge().StopClipboardForwarding().catch(()=>{});setForward(undefined);}},[forward,data,forwardPeer]);

 const setPermission=(key:keyof Permissions,value:boolean)=>{if(peer)void act(async()=>{
   await bridge().SetPeerPermissions(peer.name,peer.fingerprint,{...permissions,[key]:value});setAnnouncement('Receive permissions updated.');
 });};
 const queueAct=(id:string,action:QueueAction)=>{
   if(action==='cancel'&&!window.confirm('Cancel this transfer? Completed files remain in the recipient inbox.'))return;
   if(action==='discard'&&!window.confirm('Remove this record from the queue? Received files are not affected.'))return;
   void act(async()=>{await bridge().QueueAction(id,action);setAnnouncement({cancel:'Transfer cancelled.',retry:'Transfer queued for retry.',prioritize:'Transfer moved to the front.',discard:'Queue record removed.',pause:'Transfer paused.',resume:'Transfer queued to resume.'}[action]);});
 };
 const previewCard=(image?:File)=>{setVerified(false);void act(async()=>{
    const raw=image ? await (await import('./qr-image')).readPairingPNG(image) : card;
    const v=await bridge().PreviewPairCard(raw);
    setCard(raw);setName(v.name);setAddr(v.address);setPin(v.fingerprint);setVerified(false);
    setAnnouncement('Card preview loaded. No trust has been granted.');
 });};
 const visiblePeers=peers.filter(p=>p.name.toLowerCase().includes(filter.trim().toLowerCase()));
 const displayed=(panel==='inbox'?data?.inbox:data?.queue)??[];
 const send=()=>act(async()=>{
   if(!peer)return;
   if(compose==='clipboard')await bridge().SendClipboard(peer.name,peer.fingerprint,message);
   else await bridge().Send(peer.name,peer.fingerprint,compose==='files'?paths:[],compose==='text'?message:'');
   setPaths([]);setMessage('');setPanel('queue');setAnnouncement('Added to the transfer queue.');
 });
 return <div className="app">
  <header><span className="glyph" aria-hidden="true">⇄</span><div><h1>Device Share</h1><small>{data?.status.name||'Your local workspace'}</small></div>
   <span className={'status '+(data&&!connectionError?'online':'')}>{connectionError?'Disconnected':data?'Daemon online':'Connecting'}</span><label className="appearance"><span className="sr">Appearance</span><select value={theme} onChange={e=>setTheme(e.target.value as Theme)}><option value="system">System</option><option value="light">Light</option><option value="dark">Dark</option></select></label></header>
  {connectionError&&<aside role="status" className="connection">{connectionError} <button onClick={()=>void update()}>Retry</button>{canStart&&<button disabled={busy} onClick={()=>{if(window.confirm('Start the configured local daemon? It listens only on this computer and may remain running after you close the window.'))void act(async()=>{await bridge().StartLocalDaemon();setAnnouncement('Local daemon is running.')})}}>Start local daemon</button>}</aside>}
  {forward&&<aside className="connection" role="status">Clipboard forwarding to {forward.name} while this window is focused. <button disabled={busy} onClick={()=>void act(stopForward)}>Stop forwarding</button></aside>}
  <main>
   <section className="devices" aria-labelledby="devices">
    <div className="section-title"><div><small className="eyebrow">01 · DESTINATION</small><h2 id="devices">Choose a device</h2></div><button onClick={()=>{setShowPair(x=>!x);setVerified(false)}} disabled={busy} aria-expanded={showPair}>{showPair?'Close pairing':'＋ Pair'}</button></div>
    {showPair&&<form onSubmit={e=>{e.preventDefault();if(!verified)return;void act(async()=>{await bridge().Pair(name.trim(),addr.trim(),pin.trim());setShowPair(false);setSelected(name.trim());setSelectedPin(pin.trim().toLowerCase());setName('');setAddr('');setPin('');setCard('');setVerified(false);setAnnouncement('Peer saved. Pair back on the other device.');})}}>
     <p>Compare fingerprints on a trusted channel before pairing. Both devices must add each other.</p>
     <label>Pairing card text<input value={card} maxLength={1024} onChange={e=>{setCard(e.target.value);setVerified(false)}} spellCheck={false} placeholder="deviceshare://pair?…" /></label>
     <label>Pairing QR image (PNG)<input type="file" accept="image/png,.png" disabled={busy||!!connectionError} onChange={e=>{
       const image=e.currentTarget.files?.[0];e.currentTarget.value='';if(image)previewCard(image);
     }}/></label>
     <button type="button" disabled={!card.trim()||busy||!!connectionError} onClick={()=>previewCard()}>Preview pairing card</button>

     <label>Device name<input value={name} onChange={e=>{setName(e.target.value);setVerified(false)}} required /></label>
     <label>Address and port<input value={addr} placeholder="192.168.1.20:42000" onChange={e=>{setAddr(e.target.value);setVerified(false)}} spellCheck={false} required /></label>
     <label>Certificate fingerprint<input value={pin} onChange={e=>{setPin(e.target.value);setVerified(false)}} spellCheck={false} required /></label>
     <label><input type="checkbox" checked={verified} disabled={busy} onChange={e=>setVerified(e.target.checked)} /> I compared the complete fingerprint on a separate trusted channel</label>
     <button className="primary" disabled={busy||!!connectionError||!verified||!/^([0-9a-f]{64})$/i.test(pin.trim())}>Save trusted device</button>
    </form>}
    <label className="sr" htmlFor="device-filter">Find a device</label><input className="filter" type="search" id="device-filter" ref={search} value={filter} onChange={e=>setFilter(e.target.value)} placeholder="Find a device" aria-keyshortcuts="Control+K Meta+K"/><div className="device-field"><div className="device-orbit" aria-hidden="true"><span>⇄</span></div><fieldset className="peer-list"><legend className="sr">Transfer destination</legend>
    {visiblePeers.map(p=><label key={p.name} className={peer?.name===p.name?'peer active':'peer'}>
      <input type="radio" name="peer" checked={peer?.name===p.name} onChange={()=>{setPulled(undefined);setSelected(p.name);setSelectedPin(p.fingerprint)}}/>
      <span className="peer-icon" aria-hidden="true">{p.name.trim().slice(0,1).toUpperCase()}</span><span className="peer-label"><strong>{p.name}{book?.favorites.includes(p.name)?' ★':''}</strong><small title={p.address}>Trusted</small></span>
    </label>)}
    {peers.length>0&&visiblePeers.length===0&&<p className="muted">No matching devices.</p>}{peers.length===0&&<p className="muted">No trusted devices yet. Pair one to start sharing.</p>}</fieldset><p className="device-note">Trust is saved. Reachability is checked when you send.</p></div>
    {book&&Object.keys(book.groups).length>0&&<details className="permission-panel"><summary>Saved device groups</summary><ul>{Object.entries(book.groups).map(([group,names])=><li key={group}>{group}: {names.join(', ')}</li>)}</ul><p className="muted">Listing a group does not send anything.</p></details>}
    {peer&&book&&<button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{await bridge().SetFavorite(peer.name,peer.fingerprint,!book.favorites.includes(peer.name));setAnnouncement('Favorite updated.');})}>{book.favorites.includes(peer.name)?'Remove favorite':'Add favorite'}</button>}
    {peer&&<details className="permission-panel"><summary>One-time clipboard sharing</summary>
    <p className="muted">Offer only the text already in the Clipboard composer. The selected device can retrieve the text once for a short time. Pull shows a preview. Copy is optional.</p>
    <button disabled={busy||!!connectionError||compose!=='clipboard'||!message} onClick={()=>{if(window.confirm('Offer the text currently in the composer to '+peer.name+'? This replaces any previous offer on this device.'))void act(async()=>{const receipt=await bridge().OfferClipboard(peer.name,peer.fingerprint,message);setOutgoingOffer({...receipt,peer:peer.name});setAnnouncement('One-time offer created for '+peer.name+'.');})}}>Offer composer text</button>
    <button disabled={busy||!!connectionError} onClick={()=>{setPulled(undefined);void act(async()=>{const text=await bridge().PullClipboard(peer.name,peer.fingerprint);setPulled({peer:peer.name,pin:peer.fingerprint,text});});}}>Pull offered text</button>
    {pulled?.peer===peer.name&&pulled.pin===peer.fingerprint&&<><pre className="inbox-preview">{pulled.text}</pre><button disabled={busy} onClick={()=>void act(async()=>{await bridge().CopyText(pulled.text);setPulled(undefined);setAnnouncement('Offered text copied.');})}>Copy offered text</button><button disabled={busy} onClick={()=>setPulled(undefined)}>Dismiss preview</button></>}
    </details>}
    {outgoingOffer&&<div className="permission-panel"><p><strong>Last clipboard offer: {outgoingOffer.peer}</strong></p><p className="muted">Expires at {new Date(outgoingOffer.expires).toLocaleTimeString()}. Cancelling cannot recall text already retrieved.</p><button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{
      const cancelled=await bridge().CancelClipboardOffer(outgoingOffer.offer_id);
      setOutgoingOffer(current=>current?.offer_id===outgoingOffer.offer_id?undefined:current);
      setAnnouncement(cancelled?'Clipboard offer for '+outgoingOffer.peer+' cancelled.':'Clipboard offer for '+outgoingOffer.peer+' is no longer available. It may have expired, been replaced, or already been retrieved.');
    })}>Cancel clipboard offer</button></div>}
    {peer&&!forward&&<details className="permission-panel"><summary>Automatic clipboard forwarding</summary><p className="muted">Sends new plain text up to 4 KiB to this device’s inbox only while this window is focused. Off on restart. Clipboard apps can put passwords on the clipboard; there is no reliable secret detection.</p><button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{await bridge().StartClipboardForwarding(peer.name,peer.fingerprint);setForward({name:peer.name,pin:peer.fingerprint});})}>Start forwarding new clipboard text</button></details>}
    {peer&&<details className="permission-panel"><summary>Receive permissions</summary><p className="muted">Choose what {peer.name} can send to this device. This does not change what you can send to them.</p><fieldset disabled={busy||!!connectionError}><legend className="sr">Allow incoming content</legend>{(['files','text','clipboard'] as const).map(key=><label key={key}><input type="checkbox" checked={permissions[key]} onChange={e=>setPermission(key,e.target.checked)}/>{key==='files'?'Files and folders':key==='text'?'Text and URLs':'Clipboard'}</label>)}</fieldset></details>}
    {peer&&<button className="danger" disabled={busy||!!connectionError} onClick={()=>{if(window.confirm('Remove trust for '+peer.name+'?'))void act(async()=>{await bridge().Revoke(peer.name,peer.fingerprint);setSelected('');setAnnouncement('Device trust removed.')})}}>Remove trust</button>}
    {data?.status.fingerprint&&<details><summary>This device’s identity</summary><small>{data.status.address}</small><code>{data.status.fingerprint}</code><button onClick={()=>void act(async()=>{await bridge().CopyText(data.status.fingerprint);setAnnouncement('Fingerprint copied.')})}>Copy fingerprint</button></details>}
   </section>
   <div className="workspace">
    <section aria-labelledby="share">
      <div className="section-title"><div><small className="eyebrow">02 · CONTENT</small><h2 id="share">What are you sharing?</h2></div><div className="switch" role="group" aria-label="Content type">
       <button aria-pressed={compose==='files'} onClick={()=>setCompose('files')}>Files</button><button aria-pressed={compose==='text'} onClick={()=>setCompose('text')}>Text</button><button aria-pressed={compose==='clipboard'} onClick={()=>setCompose('clipboard')}>Clipboard</button>
      </div></div>
      {compose==='files'?<div className="drop" style={{'--wails-drop-target':'drop'} as React.CSSProperties}>
        <span aria-hidden="true" className="drop-icon">↓</span><strong>Drop files or folders here</strong><p>Or pick something from your device.</p>
        <div className="actions"><button disabled={busy} onClick={()=>void act(async()=>add(await bridge().ChooseFiles()||[]))}>Choose files</button>
        <button disabled={busy} onClick={()=>void act(async()=>{const p=await bridge().ChooseFolder();if(p)add([p])})}>Choose folder</button></div>
      </div>:<div className="text-zone"><label>{compose==='clipboard'?'Clipboard text to send':'Text to send'}<textarea value={message} onChange={e=>setMessage(e.target.value)} placeholder="Paste a URL, a snippet, or a note…" /></label>
      <button disabled={busy} onClick={()=>void act(async()=>{setMessage(await bridge().PasteClipboard())})}>Use clipboard text</button></div>}
      {compose==='files'&&paths.length>0&&<ul className="picked">{paths.map(p=><li key={p}><span title={p}>{displayPath(p)}</span><button aria-label={'Remove '+displayPath(p)} onClick={()=>setPaths(old=>old.filter(x=>x!==p))}>×</button></li>)}</ul>}
      <div className="submit"><span>{peer?'Destination: '+peer.name:'Select a device to continue'}</span>
      <button className="primary" disabled={busy||!!connectionError||!peer||(compose==='files'?!paths.length:!message)} onClick={()=>void send()}>{busy?'Working…':'Send'}</button></div>
      {actionError&&<p role="alert" className="error">{actionError}</p>}<p className="announcement" role="status">{announcement}</p>
    </section>
    <section className="activity" aria-labelledby="activity"><div className="section-title"><div><small className="eyebrow">03 · HISTORY</small><h2 id="activity">Activity</h2></div><div className="switch" role="group" aria-label="Activity view">
     <button aria-pressed={panel==='queue'} onClick={()=>{setPreview(undefined);setPanel('queue')}}>Queue</button><button aria-pressed={panel==='inbox'} onClick={()=>setPanel('inbox')}>Inbox</button>
    </div></div>
    {displayed.length?<ul className="transfer">{displayed.map((e,i)=><li key={e.id||i}><div><strong>{entryLabel(e)}</strong><small>{[e.peer||e.sender,e.status||e.state,e.error].filter(Boolean).join(' · ')}</small></div>
      {panel==='queue'&&!connectionError&&<QueueProgress entry={e}/>}
      {panel==='queue'&&e.id&&<div className="actions queue-actions" role="group" aria-label="Transfer actions">
        {(['queued','sending','paused'].includes(e.status||''))&&<button disabled={busy||!!connectionError} onClick={()=>queueAct(e.id!,'cancel')}>Cancel</button>}
        {['queued','sending'].includes(e.status||'')&&<button disabled={busy||!!connectionError} onClick={()=>queueAct(e.id!,'pause')}>Pause</button>}
        {e.status==='paused'&&<button disabled={busy||!!connectionError} onClick={()=>queueAct(e.id!,'resume')}>Resume</button>}
        {e.status==='queued'&&<button disabled={busy||!!connectionError} onClick={()=>queueAct(e.id!,'prioritize')}>Prioritize</button>}
        {(e.status==='failed'||e.status==='cancelled')&&<button disabled={busy||!!connectionError} onClick={()=>queueAct(e.id!,'retry')}>Retry</button>}
        {['failed','cancelled','complete','expired'].includes(e.status||'')&&<button disabled={busy||!!connectionError} onClick={()=>queueAct(e.id!,'discard')}>Remove record</button>}
      </div>}
      {panel==="inbox"&&e.path&&<button disabled={busy} onClick={()=>void act(async()=>{if(await bridge().SaveInbox(e.path!))setAnnouncement("File saved.")})}>Save as</button>}
      {panel==="inbox"&&e.path&&["text","clipboard","url"].includes(e.kind||"")&&<div className="actions"><button disabled={busy} aria-expanded={preview?.path===e.path} onClick={()=>{if(preview?.path===e.path)setPreview(undefined);else void act(async()=>{setPreview({path:e.path!,text:await bridge().InboxText(e.path!)})})}}>{preview?.path===e.path?'Hide text':'Preview text'}</button><button disabled={busy} onClick={()=>void act(async()=>{await bridge().CopyText(await bridge().InboxText(e.path!));setAnnouncement('Text copied.')})}>Copy</button></div>}{panel==='inbox'&&preview?.path===e.path&&preview&&<pre className="inbox-preview">{preview.text}</pre>}</li>)}</ul>:<p className="muted">{panel==='queue'?'No queued transfers.':'Nothing received yet.'}</p>}
    </section>
   </div>
  </main>
 </div>
}
createRoot(document.getElementById('app')!).render(<App/>);
