import {useCallback, useEffect, useRef, useState} from 'react';
import {createRoot} from 'react-dom/client';
import './style.css';
import {ClipboardPNGReviewPanel,type PNGReviewAPI} from './clipboard-png-review';
import {PairCamera} from './pair-camera';
import {NativePairCamera} from './native-pair-camera';
import {IncomingApprovalPanel,IncomingPeerPolicyPanel,type IncomingAPI} from './incoming-approval';
import {PairOffer, type PairingOffer} from './pair-offer';
import {PrivatePair,isPrivateDraft, type PrivatePairAPI} from './private-pair';
import {ClipboardHistoryPanel, type ClipboardHistoryView, type ClipboardHistoryClear, type ClipboardHistoryRemoval} from './clipboard-history';
import {FileRequestsPanel, type FileRequestAPI} from './clipboard-file-requests';
import {SourceInboxPanel,type SourceInboxAPI} from './clipboard-source-inbox';
import {InboxArchivePanel,type ArchiveAPI} from './inbox-archive';
import {FanoutPanel,type FanoutAPI} from './fanout';

type Permissions = {files:boolean,text:boolean,clipboard:boolean};
type Peer = {name:string,address:string,fingerprint:string,endpoints?:string[],permissions?:Permissions};
type QueueAction = "cancel"|"retry"|"prioritize"|"discard"|"pause"|"resume";
type Theme = "system"|"light"|"dark";
type Screen = 'devices'|'share'|'activity'|'inbox'|'settings'|'device-controls';
type PairMode = 'add'|'show'|'private';
type TailscaleCandidate = {name:string,address:string,alternate_addresses?:string[],source?:'Nearby'|'Tailscale'};
type TailscaleGrant = {peer:string,fingerprint:string,enabled:boolean};
type PrivateInterface = {name:string,address:string,vpn:boolean};
type TailscaleInventory = {available:boolean,candidates:TailscaleCandidate[],message:string};
const screenNames:Record<Screen,string>={devices:'Devices',share:'Send',activity:'Activity',inbox:'Inbox',settings:'Settings','device-controls':'Device settings'};
function NavIcon({name}:{name:Screen}){
 const paths:Record<Screen,string>={
 devices:'M3 5h12v9H3z M6 17h6 M18 8h3v10h-3z',
 share:'M12 16V3m-5 5 5-5 5 5 M5 13v7h14v-7',
 activity:'M4 4h16v16H4z M7 9h10 M7 13h8 M7 17h5',
 inbox:'M4 4h16l2 10v6H2v-6z M2 14h6l2 3h4l2-3h6',
 settings:'M4 7h16 M4 12h16 M4 17h16 M8 5v4 M15 10v4 M11 15v4',
 'device-controls':'M4 7h16 M4 12h16 M4 17h16 M8 5v4 M15 10v4 M11 15v4'
 };
 return <svg className="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={paths[name]}/></svg>;
}
function PairingDialog({onClose,children,title='Pair a device',subtitle='Connect another device once to start sharing.'}:{onClose:()=>void,children:React.ReactNode,title?:string,subtitle?:string}){
 const ref=useRef<HTMLDialogElement>(null);
 const closeRef=useRef(onClose);closeRef.current=onClose;
 useEffect(()=>{
  const dialog=ref.current;if(!dialog)return;
  const previous=document.activeElement instanceof HTMLElement?document.activeElement:null;
  dialog.showModal();
  return()=>{if(dialog.open)dialog.close();previous?.focus();};
 },[]);
 return <dialog className="pair-dialog" ref={ref} aria-labelledby="pair-dialog-title" onCancel={e=>{e.preventDefault();closeRef.current()}} onClick={e=>{if(e.target===e.currentTarget)closeRef.current()}}>
  <div className="dialog-content">
   <div className="dialog-head"><div><h2 id="pair-dialog-title">{title}</h2><p className="muted">{subtitle}</p></div><button className="dialog-close" aria-label={title==='Pair a device'?'Close pairing':'Close connection setup'} title="Close dialog" onClick={onClose}><svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg></button></div>
   {children}
  </div>
 </dialog>;
}
type Entry = {progress?:unknown,id?:string,peer?:string,name?:string,path?:string,paths?:string[],sender?:string,filename?:string,kind?:string,text?:string,status?:string,state?:string,error?:string,transfer_key?:string,received?:string,digest?:string,size?:number};
type Snapshot = {status:Peer,peers:Peer[]|null,inbox:Entry[]|null,queue:Entry[]|null};
type PeerBook = {favorites:string[], groups:Record<string,string[]>};
type OfferReceipt = {offer_id:string,expires:string};
type OfferFormat = 'text'|'html'|'url';
type ClipPreview = {format:OfferFormat,text:string};
const offerFormatName:Record<OfferFormat,string> = {text:'Plain text',html:'HTML source',url:'HTTP(S) URL'};
type Config = {
 receiving:{conflict_policy:string,default_dir:string,preserve_times:boolean,preserve_permissions:boolean,require_approval?:boolean};
 per_peer:Record<string,{receiving_dir:string}>;
};
type SyncGrant = {name:string,peer:string,root:string,fingerprint?:string,revision?:string};
type SyncFile = {path:string,status:string,bytes:number};
type SyncResult = {files:SyncFile[],bytes:number,error?:string};
type SyncWatch = {id:string,peer:string,grant:string,source:string,fingerprint?:string,interval_seconds:number,paused:boolean,next?:string,last_ok?:string,last_error?:string,failures:number};
type DaemonStatus = {name?:string,address?:string,fingerprint?:string,version?:string};
type DiagnosticPeer = {name:string,address:string,endpoints?:string[],fingerprint:string};
type Diagnostics = {
 app_version:string,daemon_reachable:boolean,daemon_error?:string,daemon_version?:string,state_dir:string,
 os:string,arch:string,status:DaemonStatus,peers:DiagnosticPeer[],optional_tools:Record<string,boolean>;
};
type AutostartStatus = {supported:boolean,installed:boolean,path:string,platform:string,message:string};
type Backend = PrivatePairAPI & FileRequestAPI & PNGReviewAPI & IncomingAPI & SourceInboxAPI & FanoutAPI & ArchiveAPI & {
 SetRequestNotifications?(enabled:boolean):Promise<void>;
 SetWindowHidden?(hidden:boolean):Promise<boolean>;
 WindowIsHidden?():Promise<boolean>;
 ClipboardHistory():Promise<ClipboardHistoryView>;
 ClearClipboardHistory():Promise<ClipboardHistoryClear>;
 RemoveClipboardHistoryEntry(key:string):Promise<ClipboardHistoryRemoval>;
 PeerBook():Promise<PeerBook>; SetFavorite(peer:string,pin:string,enabled:boolean):Promise<void>;
 OfferClipboard(peer:string,pin:string,text:string):Promise<OfferReceipt>;
 OfferTypedClipboard(peer:string,pin:string,format:OfferFormat,text:string):Promise<OfferReceipt>;
 OfferClipboardPNG(peer:string,pin:string):Promise<OfferReceipt|null>;
 CancelClipboardOffer(id:string):Promise<boolean>; PullClipboardPreview(peer:string,pin:string):Promise<ClipPreview>;
 SaveClipboardPNG(peer:string,pin:string):Promise<{saved:boolean,preview?:ClipPreview}>;
 Snapshot():Promise<Snapshot>; TailscaleCandidates():Promise<TailscaleInventory>; NearbyCandidates():Promise<TailscaleInventory>; TailscaleGrants():Promise<TailscaleGrant[]>; SetTailscaleGrant(peer:string,pin:string,enabled:boolean):Promise<TailscaleGrant>; Send(peer:string,pin:string, paths:string[], text:string):Promise<void>;
 SendClipboard(peer:string,pin:string,text:string):Promise<void>;
 StartDraftClipboardForwarding(peer:string,pin:string):Promise<string>; StartDraftClipboardDelivery(peer:string,pin:string):Promise<string>; StopDraftClipboardForwarding(id:string):Promise<void>;
 EnableDraftClipboardPolicy(peer:string,pin:string):Promise<{state:"enabled"|"cancelled"}>; PauseDraftClipboardPolicy(peer:string,pin:string):Promise<{state:"paused"|"cancelled"}>;
 OfferCopiedDraft(id:string,text:string):Promise<{state:"offered"|"skipped",offer_id?:string,expires?:string,auto_delivery?:"received"|"not_confirmed"}>;
 ChooseFiles():Promise<string[]>; ChooseFolder():Promise<string>; PasteClipboard():Promise<string>;
 DismissInboxItem(key:string,digest:string):Promise<boolean>;
 ForwardInboxItem(key:string,digest:string,peer:string,pin:string):Promise<string>;
 SaveInbox(path:string):Promise<boolean>; InboxText(path:string):Promise<string>; CopyText(text:string):Promise<void>; Pair(name:string,address:string,fingerprint:string):Promise<void>;
 StartPairingOffer():Promise<PairingOffer>; CancelPairingOffer(id:string):Promise<void>;
 PreviewPairCard(raw:string):Promise<{name:string,address:string,fingerprint:string}>;
 Revoke(name:string,fingerprint:string):Promise<void>;
 QueueAction(id:string,action:QueueAction):Promise<void>;
 QuickShare():Promise<boolean>;
 InitialShareSelection():Promise<string[]>;
 OpenInboxOnLaunch():Promise<boolean>;
 CanStartDaemon():Promise<boolean>;
 StartLocalDaemon():Promise<void>; DaemonExecutable():Promise<string>; PrivateInterfaces():Promise<PrivateInterface[]>; StartPrivateDaemon(address:string):Promise<boolean>;
 SetPeerPermissions(name:string,fingerprint:string,p:Permissions):Promise<void>;
 GetConfig():Promise<Config>; UpdateConfig(partialJson:string):Promise<void>;
 SyncGrants():Promise<SyncGrant[]>; AddSyncGrant(name:string,peer:string,root:string):Promise<SyncGrant>; RevokeSyncGrant(name:string):Promise<void>;
 SyncWatches():Promise<SyncWatch[]>; AddSyncWatch(peer:string,grant:string,source:string,intervalSeconds:number):Promise<SyncWatch>;
 SyncWatchAction(id:string,action:"pause"|"resume"|"remove"):Promise<SyncWatch>;
 RunSync(peer:string,grant:string,source:string,dryRun:boolean):Promise<SyncResult>;
 Diagnostics():Promise<Diagnostics>;
 Notify(title:string,body:string):Promise<void>;
 RevealInbox(path:string):Promise<void>;
 GetAutostart():Promise<AutostartStatus>; InstallAutostart():Promise<void>; RemoveAutostart():Promise<void>;
};
declare global { interface Window {
 go?:{main:{App:Backend}};
 runtime?:{OnFileDrop?(fn:(x:number,y:number,paths:string[])=>void, targetOnly:boolean):void;OnFileDropOff?():void;EventsOn?(name:string,fn:(files:string[])=>void):()=>void};
}}
const bridge=()=>{const b=window.go?.main.App;if(!b)throw new Error('Open the installed desktop application to connect to the local daemon.');return b};
const displayPath=(s:string)=>s.split(/[\\/]/).at(-1)||s;
const entryLabel=(entry:Entry)=>entry.name||entry.filename||(entry.path?displayPath(entry.path):'')||((entry.paths||[]).map(displayPath).join(", "))||entry.kind||'Transfer';
const errorText=(e:unknown)=>e instanceof Error?e.message:String(e);
const phaseLabel={preparing:'Preparing transfer',streaming:'Streaming data',awaiting_receipt:'Confirming receipt'};
const byteCount=(n:unknown):n is number=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=0;
const CONFLICT_POLICIES=['reject','rename','skip','replace','compare'] as const;
const RECENT_KEY='device-share-recent';
const NOTIFY_KEY='device-share-notifications';
function formatBytes(n:number) {
 const units=['B','KiB','MiB','GiB','TiB','PiB'];
 const band=n===0?0:Math.min(units.length-1,Math.floor(Math.log(n)/Math.log(1024)));
 return new Intl.NumberFormat(undefined,{maximumSignificantDigits:3}).format(n/(1024**band))+' '+units[band]!;
}
function orderPeers(peers:Peer[], favorites:string[], recents:string[]):Peer[] {
 const fav=new Set(favorites);
 const rank=new Map(recents.map((fp,i)=>[fp,i] as const));
 const group=(p:Peer)=>fav.has(p.name)?0:rank.has(p.fingerprint)?1:2;
 return [...peers].sort((a,b)=>{
  const ga=group(a), gb=group(b);
  if(ga!==gb)return ga-gb;
  if(ga===1)return (rank.get(a.fingerprint)!).valueOf()-(rank.get(b.fingerprint)!).valueOf();
  return a.name.localeCompare(b.name);
 });
}
function loadRecents():string[] {
 try{
  const raw=JSON.parse(localStorage.getItem(RECENT_KEY)||'[]');
  if(Array.isArray(raw))return raw.filter((x):x is string=>typeof x==='string'&&x.length>0&&x.length<=256).slice(0,6);
 }catch{/* unavailable or invalid */}
 return [];
}
function formatStamp(value?:string):string {
 if(!value)return 'Not reported';
 const d=new Date(value);
 if(Number.isNaN(d.getTime())||d.getUTCFullYear()<=1)return 'Not scheduled';
 return d.toLocaleString();
}
function validFolderInput(value:string):boolean {
 if(value==='')return true;
 if(/[\x00-\x1f\x7f]/.test(value))return false;
 return value.startsWith('/')||/^[A-Za-z]:[\\/]/.test(value);
}
function folderRule(field:string):string {
 return field+' must be an absolute folder path starting with / (or a drive letter on Windows), or empty to clear it.';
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

function ShareMark({className}: {className?:string}) {
 return <img className={className} src="/mark.svg" alt="" aria-hidden="true" draggable={false}/>;
}
function PeerAvatar({name}: {name:string}) {
 // The control API does not guarantee an OS or form factor; initials never pretend to identify hardware.
 return <span className="peer-icon" aria-hidden="true">{name.trim().slice(0,1).toUpperCase()||'?'}</span>;
}
function QuickPalette({peers,favorites,recents,drafts,onSelect,onClose}:{
 peers:Peer[],favorites:string[],recents:string[],drafts:number,onSelect:(p:Peer)=>void,onClose:()=>void;
}) {
 const [query,setQuery]=useState('');
 const [active,setActive]=useState(0);
 const input=useRef<HTMLInputElement>(null);
 const listId='palette-options';
 const ordered=orderPeers(peers.filter(p=>p.name.toLowerCase().includes(query.trim().toLowerCase())),favorites,recents);
 const bounded=ordered.length?Math.min(active,ordered.length-1):-1;
 useEffect(()=>{input.current?.focus();input.current?.select();},[]);
 useEffect(()=>{setActive(0);},[query]);
 const move=(delta:number)=>{
  if(!ordered.length)return;
  setActive(current=>{const base=Math.min(current,ordered.length-1);return (base+delta+ordered.length)%ordered.length;});
 };
 const keyDown=(e:React.KeyboardEvent<HTMLDivElement>)=>{
  if(e.key==='ArrowDown'){e.preventDefault();move(1);}
  else if(e.key==='ArrowUp'){e.preventDefault();move(-1);}
  else if(e.key==='Home'){e.preventDefault();setActive(0);}
  else if(e.key==='End'){e.preventDefault();setActive(ordered.length-1);}
  else if(e.key==='Enter'){e.preventDefault();if(bounded>=0)onSelect(ordered[bounded]!);}
  else if(e.key==='Escape'){e.preventDefault();e.stopPropagation();onClose();}
 };
 return <div className="palette-backdrop" onMouseDown={e=>{if(e.target===e.currentTarget)onClose();}}>
  <div className="palette" role="dialog" aria-modal="true" aria-label="Quick device palette" onKeyDown={keyDown}>
   <div className="palette-head">
    <strong>Quick Share</strong>
    <span className="palette-hint">↑ ↓ move · Enter select · Esc close</span>
    <button type="button" className="palette-close" aria-label="Close quick palette" onClick={onClose}>×</button>
   </div>
   {drafts>0&&<p role="status">{drafts} selected {drafts===1?"item":"items"} ready. Choose a trusted device, then review and Send.</p>}
   <label className="sr" htmlFor="palette-search">Find a device</label>
   <input id="palette-search" ref={input} className="palette-input" value={query} onChange={e=>setQuery(e.target.value)}
    placeholder="Filter trusted devices" role="combobox" aria-expanded="true" aria-controls={listId}
    aria-activedescendant={bounded>=0?`palette-option-${bounded}`:undefined} aria-autocomplete="list" autoComplete="off" spellCheck={false}/>
   {ordered.length?<ul id={listId} className="palette-list" role="listbox" aria-label="Trusted devices">
    {ordered.map((p,i)=><li key={p.name} role="presentation">
     <button id={`palette-option-${i}`} type="button" role="option" aria-selected={i===bounded}
      className={i===bounded?'palette-option active':'palette-option'} onMouseEnter={()=>setActive(i)} onFocus={()=>setActive(i)}
      onClick={()=>onSelect(p)}>
      <PeerAvatar name={p.name}/>
      <span className="peer-label"><strong>{p.name}</strong><small>{[favorites.includes(p.name)?'☆ Favorite':'',recents.includes(p.fingerprint)?'Recent':'','Trusted'].filter(Boolean).join(' · ')}</small></span>
     </button>
    </li>)}
   </ul>:<p className="muted palette-empty">{peers.length?'No matching devices.':'No trusted devices yet. Pair one to start sharing.'}</p>}
  </div>
 </div>;
}

function SyncPanel(){
 const [grants,setGrants]=useState<SyncGrant[]>([]);
 const [watches,setWatches]=useState<SyncWatch[]>([]);
 const [peers,setPeers]=useState<Peer[]>([]);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState('');
 const [message,setMessage]=useState('');
 const [grantName,setGrantName]=useState('');
 const [grantPeer,setGrantPeer]=useState('');
 const [grantRoot,setGrantRoot]=useState('');
 const [watchPeer,setWatchPeer]=useState('');
 const [watchGrant,setWatchGrant]=useState('');
 const [watchSource,setWatchSource]=useState('');
 const [watchInterval,setWatchInterval]=useState('60');
 const [syncPeer,setSyncPeer]=useState('');
 const [syncGrantName,setSyncGrantName]=useState('');
 const [syncSource,setSyncSource]=useState('');
 const [result,setResult]=useState<{dryRun:boolean,peer:string,grant:string,source:string,result:SyncResult}|null>(null);
 const refresh=useCallback(async()=>{
  try{
   const [g,w,snap]=await Promise.all([bridge().SyncGrants(),bridge().SyncWatches(),bridge().Snapshot()]);
   setGrants(g??[]);setWatches(w??[]);setPeers(snap.peers??[]);
  }catch(e){setError(errorText(e));}
 },[]);
 useEffect(()=>{void refresh();},[refresh]);
 const run=async(operation:()=>Promise<string>)=>{
  if(busy)return;
  setBusy(true);setError('');setMessage('');
  try{const note=await operation();await refresh();if(note)setMessage(note);}
  catch(e){setError(errorText(e));}
  finally{setBusy(false);}
 };
 const addGrant=(e:React.FormEvent)=>{
  e.preventDefault();
  if(!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$/.test(grantName.trim())){setError('Grant name must start with a letter or digit and use up to 48 letters, digits, dots, dashes or underscores.');return;}
  if(!grantPeer){setError('Choose a paired device for the grant.');return;}
  if(!grantRoot.trim()||!validFolderInput(grantRoot.trim())){setError('Enter an absolute local destination folder for the grant.');return;}
  void run(async()=>{await bridge().AddSyncGrant(grantName.trim(),grantPeer,grantRoot.trim());setGrantName('');setGrantRoot('');return 'Sync grant saved.';});
 };
 const revokeGrant=(g:SyncGrant)=>{
  if(!window.confirm('Revoke sync grant '+g.name+' for '+g.peer+'? That device will stop accepting syncs for this grant.'))return;
  void run(async()=>{await bridge().RevokeSyncGrant(g.name);return 'Sync grant revoked.';});
 };
 const addWatch=(e:React.FormEvent)=>{
  e.preventDefault();
  if(!watchPeer){setError('Choose a paired device for the watch.');return;}
  if(!watchGrant){setError('Choose a grant for the watch.');return;}
  if(!watchSource.trim()||!validFolderInput(watchSource.trim())){setError('Enter an absolute local source folder for the watch.');return;}
  if(!/^\d+$/.test(watchInterval.trim())||Number(watchInterval)<60||Number(watchInterval)>86400){setError('Watch interval must be a whole number between 60 and 86400 seconds.');return;}
  void run(async()=>{await bridge().AddSyncWatch(watchPeer,watchGrant,watchSource.trim(),Number(watchInterval));setWatchSource('');return 'Sync watch started.';});
 };
 const watchAction=(w:SyncWatch,action:'pause'|'resume'|'remove')=>{
  if(action==='remove'&&!window.confirm('Remove watch '+w.id+' for grant '+w.grant+' on '+w.peer+'? Scheduled syncs for this watch will stop.'))return;
  void run(async()=>{await bridge().SyncWatchAction(w.id,action);return action==='pause'?'Sync watch paused.':action==='resume'?'Sync watch resumed.':'Sync watch removed.';});
 };
 const runSync=(dryRun:boolean)=>{
  if(!syncPeer){setError('Choose a paired device for sync.');return;}
  if(!syncGrantName){setError('Choose a grant for sync.');return;}
  if(!syncSource.trim()||!validFolderInput(syncSource.trim())){setError('Enter an absolute local source folder to sync.');return;}
  if(!dryRun&&!window.confirm('Apply sync from '+syncSource.trim()+' to '+syncPeer+' using grant '+syncGrantName+'? Files will be written on the remote device and existing files may be replaced according to its conflict policy.'))return;
  setResult(null);
  void run(async()=>{
   const answer=await bridge().RunSync(syncPeer,syncGrantName,syncSource.trim(),dryRun);
   setResult({dryRun,peer:syncPeer,grant:syncGrantName,source:syncSource.trim(),result:answer});
   return dryRun?'Dry-run preview complete. No files were written.':'Sync applied.';
  });
 };
 const sortedPeers=[...peers].sort((a,b)=>a.name.localeCompare(b.name));
 return <details className="permission-panel feature-panel">
  <summary>Sync grants, watches and dry-run</summary>
  <p className="muted">Grants approve a destination folder on this device for one paired device. Watches run that sync on an interval. Dry-run previews changes without writing; apply writes files on the remote device.</p>
  {error&&<p role="alert" className="error">{error}</p>}
  {message&&<p role="status" className="announcement">{message}</p>}
  <h3>Grants</h3>
  {grants.length?<ul className="sync-list">{grants.map(g=><li key={g.name}>
   <strong>{g.name}</strong>
   <span>Paired device: {g.peer}</span>
   <span>Destination folder: <code>{g.root}</code></span>
   <small>Fingerprint: {g.fingerprint||'Not reported'}</small>
   {g.revision&&<small>Revision: {g.revision}</small>}
   <div className="row-actions"><button type="button" className="danger" disabled={busy} onClick={()=>revokeGrant(g)}>Revoke</button></div>
  </li>)}</ul>:<p className="muted">No sync grants saved.</p>}
  <form onSubmit={addGrant}>
   <label>New grant name<input value={grantName} onChange={e=>setGrantName(e.target.value)} placeholder="docs" spellCheck={false}/></label>
   <label>New grant device<select value={grantPeer} onChange={e=>setGrantPeer(e.target.value)}>
    <option value="">Choose device</option>{sortedPeers.map(p=><option key={p.name} value={p.name}>{p.name}</option>)}
   </select></label>
   <label>New grant destination folder<input value={grantRoot} onChange={e=>setGrantRoot(e.target.value)} placeholder="/absolute/path/on/receiver" spellCheck={false}/></label>
   <button type="submit" disabled={busy||!grantName.trim()||!grantPeer||!grantRoot.trim()}>Add grant</button>
  </form>
  <h3>Watches</h3>
  {watches.length?<ul className="sync-list">{watches.map(w=><li key={w.id}>
   <strong>{w.grant} → {w.peer}</strong>
   <span>Source folder: <code>{w.source}</code></span>
   <span>Interval: {w.interval_seconds} seconds · Status: {w.paused?'Paused':'Active'}</span>
   <small>Next check: {formatStamp(w.next)} · Last success: {formatStamp(w.last_ok)} · Failures: {w.failures}</small>
   {w.last_error&&<small role="alert" className="error">Last error: {w.last_error}</small>}
   <div className="row-actions">
    {w.paused?<button type="button" disabled={busy} onClick={()=>watchAction(w,'resume')}>Resume watch</button>:<button type="button" disabled={busy} onClick={()=>watchAction(w,'pause')}>Pause watch</button>}
    <button type="button" className="danger" disabled={busy} onClick={()=>watchAction(w,'remove')}>Remove watch</button>
   </div>
  </li>)}</ul>:<p className="muted">No sync watches saved.</p>}
  <form onSubmit={addWatch}>
   <label>Watch device<select value={watchPeer} onChange={e=>setWatchPeer(e.target.value)}>
    <option value="">Choose device</option>{sortedPeers.map(p=><option key={p.name} value={p.name}>{p.name}</option>)}
   </select></label>
   <label>Watch grant<select value={watchGrant} onChange={e=>setWatchGrant(e.target.value)}>
    <option value="">Choose grant</option>{grants.map(g=><option key={g.name} value={g.name}>{g.name}</option>)}
   </select></label>
   <label>Watch source folder<input value={watchSource} onChange={e=>setWatchSource(e.target.value)} placeholder="/absolute/local/source" spellCheck={false}/></label>
   <label>Watch interval (seconds)<input value={watchInterval} onChange={e=>setWatchInterval(e.target.value)} inputMode="numeric" spellCheck={false}/></label>
   <button type="submit" disabled={busy||!watchPeer||!watchGrant||!watchSource.trim()}>Start watch</button>
  </form>
  <h3>Run sync</h3>
  <p className="muted">Preview first. Applying writes files to the selected grant's destination on the paired device.</p>
  <div className="sync-form">
   <label>Sync device<select value={syncPeer} onChange={e=>setSyncPeer(e.target.value)}>
    <option value="">Choose device</option>{sortedPeers.map(p=><option key={p.name} value={p.name}>{p.name}</option>)}
   </select></label>
   <label>Sync grant<select value={syncGrantName} onChange={e=>setSyncGrantName(e.target.value)}>
    <option value="">Choose grant</option>{grants.map(g=><option key={g.name} value={g.name}>{g.name}</option>)}
   </select></label>
   <label>Sync source folder<input value={syncSource} onChange={e=>setSyncSource(e.target.value)} placeholder="/absolute/local/source" spellCheck={false}/></label>
   <div className="row-actions">
    <button type="button" disabled={busy||!syncPeer||!syncGrantName||!syncSource.trim()} onClick={()=>runSync(true)}>Preview sync (dry run)</button>
    <button type="button" disabled={busy||!syncPeer||!syncGrantName||!syncSource.trim()} onClick={()=>runSync(false)}>Apply sync</button>
   </div>
  </div>
  {result&&<div className="sync-result" role="status">
   <strong>{result.dryRun?'Dry-run preview':'Applied sync'}: {result.grant} → {result.peer}</strong>
   <small>Source: {result.source}</small>
   {result.result.error&&<p role="alert" className="error">{result.result.error}</p>}
   {result.result.files?.length?<ul className="sync-files">{result.result.files.map((f,i)=><li key={f.path+'-'+i}>
    <span><strong>{f.path}</strong> — {f.status}</span><small>{f.bytes} bytes ({formatBytes(f.bytes)})</small>
   </li>)}</ul>:<p className="muted">No files reported for this sync.</p>}
   <small>Transmitted bytes: {result.result.bytes}</small>
  </div>}
 </details>;
}

function ReceivingPanel(){
 const [config,setConfig]=useState<Config|null>(null);
 const [peers,setPeers]=useState<Peer[]>([]);
 const [policy,setPolicy]=useState('reject');
 const [defaultDir,setDefaultDir]=useState('');
 const [preserveTimes,setPreserveTimes]=useState(false);
 const [preservePermissions,setPreservePermissions]=useState(false);
 const [requireApproval,setRequireApproval]=useState<boolean|undefined>(undefined);
 const [peerDirs,setPeerDirs]=useState<Record<string,string>>({});
 const [savedState,setSavedState]=useState('');
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState('');
 const [message,setMessage]=useState('');
 const applyConfig=(cfg:Config)=>{
  setConfig(cfg);
  setPolicy(cfg.receiving?.conflict_policy??'reject');
  setDefaultDir(cfg.receiving?.default_dir??'');
  setPreserveTimes(!!cfg.receiving?.preserve_times);
  setPreservePermissions(!!cfg.receiving?.preserve_permissions);
  setRequireApproval(typeof cfg.receiving?.require_approval==='boolean'?cfg.receiving.require_approval:undefined);
  const dirs:Record<string,string>={};
  for(const [name,value] of Object.entries(cfg.per_peer??{}))dirs[name]=value?.receiving_dir??'';
  setPeerDirs(dirs);
  const r=cfg.receiving;
  const savedDirs=Object.entries(dirs).filter(([,value])=>value).map(([name,value])=>name+'='+value).join(', ')||'none';
  setSavedState('Saved conflict policy: '+(r?.conflict_policy||'unknown')+' · Default receiving dir: '+(r?.default_dir||'not set')+' · Preserve times: '+(r?.preserve_times?'on':'off')+' · Preserve permissions: '+(r?.preserve_permissions?'on':'off')+' · Default incoming approvals: '+(typeof r?.require_approval==='boolean'?(r.require_approval?'on':'off'):'unavailable')+' · Per-device receiving dirs: '+savedDirs);
 };
 const fetchState=useCallback(async()=>{
  try{
   const [cfg,snap]=await Promise.all([bridge().GetConfig(),bridge().Snapshot().catch(()=>null)]);
   applyConfig(cfg);
   setPeers(snap?.peers??[]);
   setError('');
  }catch(e){setError(errorText(e));}
 },[]);
 useEffect(()=>{void fetchState();},[fetchState]);
 const saveReceiving=(e:React.FormEvent)=>{
  e.preventDefault();
  setMessage('');
  if(!CONFLICT_POLICIES.includes(policy as (typeof CONFLICT_POLICIES)[number])){setError('Conflict policy must be one of reject, rename, skip, replace or compare.');return;}
  if(!validFolderInput(defaultDir)){setError(folderRule('Default receiving dir'));return;}
  const approvalChanged=typeof requireApproval==='boolean'&&requireApproval!==config?.receiving?.require_approval;
  if(approvalChanged&&!requireApproval&&!window.confirm('Turn off default incoming approvals? Queued permitted transfers from devices inheriting the default may proceed without a separate review. Per-device manual overrides remain separate.'))return;
  setError('');
  setBusy(true);
  void (async()=>{
   try{
    await bridge().UpdateConfig(JSON.stringify({receiving:{conflict_policy:policy,default_dir:defaultDir,preserve_times:preserveTimes,preserve_permissions:preservePermissions,...(approvalChanged?{require_approval:requireApproval}:{})}}));
    const cfg=await bridge().GetConfig();
    if(approvalChanged&&cfg.receiving?.require_approval!==requireApproval)throw Error('Incoming approval setting was not confirmed. Reload settings and check before retrying.');
    applyConfig(cfg);
    setMessage('Receiving settings saved.');
   }catch(e){setError(errorText(e));}
   finally{setBusy(false);}
  })();
 };
 const savePeerDir=(name:string)=>{
  const value=peerDirs[name]??'';
  setMessage('');
  if(!validFolderInput(value)){setError(folderRule('Receiving dir for '+name));return;}
  setError('');
  setBusy(true);
  void (async()=>{
   try{
    await bridge().UpdateConfig(JSON.stringify({per_peer:{[name]:{receiving_dir:value}}}));
    const cfg=await bridge().GetConfig();
    applyConfig(cfg);
    setMessage('Receiving folder saved for '+name+'.');
   }catch(e){setError(errorText(e));}
   finally{setBusy(false);}
  })();
 };
 const names=Array.from(new Set([...peers.map(p=>p.name),...Object.keys(config?.per_peer??{})])).sort((a,b)=>a.localeCompare(b));
 return <details className="permission-panel feature-panel">
  <summary>Receiving and conflict settings</summary>
  <p className="muted">These settings are stored only through the local daemon API. conflict_policy is one of reject, rename, skip, replace or compare. Leave a folder empty to use the daemon default.</p>
  {error&&<p role="alert" className="error">{error}</p>}
  {message&&<p role="status" className="announcement">{message}</p>}
  {savedState&&<p className="saved-state" role="status">{savedState}</p>}
  {config?<>
   <form onSubmit={saveReceiving}>
    <label>Conflict policy<select value={policy} onChange={e=>setPolicy(e.target.value)}>
     {CONFLICT_POLICIES.map(p=><option key={p} value={p}>{p}</option>)}
     {!CONFLICT_POLICIES.includes(policy as (typeof CONFLICT_POLICIES)[number])&&<option value={policy}>{policy}</option>}
    </select></label>
    <label>Default receiving dir<input value={defaultDir} onChange={e=>setDefaultDir(e.target.value)} placeholder="/absolute/received" spellCheck={false}/></label>
    <label className="check-line"><input type="checkbox" checked={preserveTimes} onChange={e=>setPreserveTimes(e.target.checked)}/> Preserve modification times</label>
    <label className="check-line"><input type="checkbox" checked={preservePermissions} onChange={e=>setPreservePermissions(e.target.checked)}/> Preserve file permissions</label>
    {typeof requireApproval==='boolean'&&<label className="check-line"><input type="checkbox" checked={requireApproval} onChange={e=>setRequireApproval(e.target.checked)}/> Require approval by default for incoming items from trusted devices</label>}
    {typeof requireApproval!=='boolean'&&<p className="muted">Incoming approval mode is unavailable in this daemon version.</p>}
    <button type="submit" disabled={busy}>Save receiving settings</button>
   </form>
   <h3>Per-device receiving folder</h3>
   {names.length?<div className="peer-dirs">{names.map(name=><div className="peer-dir" key={name}>
    <label>Receiving dir for {name}<input aria-label={'Receiving dir for '+name} value={peerDirs[name]??''} onChange={e=>setPeerDirs(old=>({...old,[name]:e.target.value}))} placeholder="/absolute/folder/for/device" spellCheck={false}/></label>
    <button type="button" disabled={busy} aria-label={'Save receiving folder for '+name} onClick={()=>savePeerDir(name)}>Save folder</button>
   </div>)}</div>:<p className="muted">Pair a device to set a per-device receiving folder.</p>}
  </>:<p className="muted">Receiving settings are unavailable until the daemon responds.</p>}
 </details>;
}

function DiagnosticsPanel(){
 const [diag,setDiag]=useState<Diagnostics|null>(null);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState('');
 const load=useCallback(async()=>{
  setBusy(true);
  try{const next=await bridge().Diagnostics();setDiag(next);setError('');}
  catch(e){setError(errorText(e));}
  finally{setBusy(false);}
 },[]);
 useEffect(()=>{void load();},[load]);
 return <details className="permission-panel feature-panel">
  <summary>Network diagnostics and device details</summary>
  <p className="muted">Shows the local daemon status, saved peer routes and optional tool availability. This panel does not probe remote devices for reachability.</p>
  <button type="button" disabled={busy} onClick={()=>void load()}>Refresh diagnostics</button>
  {error&&<p role="alert" className="error">{error}</p>}
  {diag&&<div className="diagnostics">
   <h3>Daemon status</h3>
   <dl className="facts">
    <dt>Daemon reachable</dt><dd>{diag.daemon_reachable?'Yes':'No'}</dd>
    {diag.daemon_error&&<><dt>Daemon detail</dt><dd role="alert" className="error">{diag.daemon_error}</dd></>}
    <dt>Daemon name</dt><dd>{diag.status?.name||'Not reported'}</dd>
    <dt>Daemon address</dt><dd>{diag.status?.address||'Not reported'}</dd>
    <dt>Fingerprint</dt><dd><code>{diag.status?.fingerprint||'Not reported'}</code></dd>
    <dt>Daemon version</dt><dd>{diag.daemon_version||'Not reported by daemon'}</dd>
    <dt>Desktop version</dt><dd>{diag.app_version}</dd>
    <dt>State directory</dt><dd><code>{diag.state_dir||'Not selected'}</code></dd>
    <dt>Platform</dt><dd>{diag.os}/{diag.arch}</dd>
   </dl>
   <h3>Peer routes</h3>
   {diag.peers?.length?<ul className="route-list">{diag.peers.map(p=><li key={p.fingerprint||p.name}>
    <strong>{p.name}</strong>
    <small>Fingerprint: {p.fingerprint}</small>
    <span>Preferred route: {p.address||'Not saved'}</span>
    <span>Fallback routes: {p.endpoints?.length?p.endpoints.join(', '):'None saved'}</span>
   </li>)}</ul>:<p className="muted">No trusted devices with saved routes.</p>}
   <p className="muted">The preferred route is tried first and fallback endpoints are tried in order. A saved route does not prove the device is online.</p>
   <h3>Optional tools (doctor check)</h3>
   <ul className="tools-list">{Object.entries(diag.optional_tools??{}).map(([tool,ok])=><li key={tool}>
    <code>{tool}</code><span>{ok?'Available':'Not found'}</span>
   </li>)}</ul>
  </div>}
 </details>;
}

function NativePanel({notifyEnabled,onNotifyChange,nativeMessage}:{
 notifyEnabled:boolean,onNotifyChange:(value:boolean)=>void,nativeMessage:string;
}) {
 const [auto,setAuto]=useState<AutostartStatus|null>(null);
 const [autoError,setAutoError]=useState('');
 const [autoBusy,setAutoBusy]=useState(false);
 const loadAuto=useCallback(async()=>{
  try{const status=await bridge().GetAutostart();setAuto(status);setAutoError('');}
  catch(e){setAutoError(errorText(e));}
 },[]);
 useEffect(()=>{void loadAuto();},[loadAuto]);
 const install=()=>{
  if(!auto||!window.confirm('Install a per-user login launch entry at '+auto.path+'? This only opens the desktop window when you sign in. It does not start the daemon automatically.'))return;
  setAutoBusy(true);setAutoError('');
  void bridge().InstallAutostart().then(loadAuto).catch(e=>setAutoError(errorText(e))).finally(()=>setAutoBusy(false));
 };
 const remove=()=>{
  if(!auto||!window.confirm('Remove the per-user login launch entry at '+auto.path+'?'))return;
  setAutoBusy(true);setAutoError('');
  void bridge().RemoveAutostart().then(loadAuto).catch(e=>setAutoError(errorText(e))).finally(()=>setAutoBusy(false));
 };
 return <details className="permission-panel feature-panel">
  <summary>Notifications, file manager and login launch</summary>
  <p className="muted">Native notification and file manager appearance must be verified on each operating system.</p>
  <label className="check-line"><input type="checkbox" checked={notifyEnabled} onChange={e=>onNotifyChange(e.target.checked)}/> Show desktop notifications for requests and received items</label>
  <p className="muted">Notifications use this computer's operating system and are requested only while Receiving is on.</p>
  {nativeMessage&&<p role="status" className="announcement">{nativeMessage}</p>}
  {autoError&&<p role="alert" className="error">{autoError}</p>}
  {auto&&<div className="autostart">
   {auto.supported?<>
    <p><strong>Login launch:</strong> {auto.installed?'Installed':'Not installed'}</p>
    <p className="muted">Entry path: <code className="inline-code">{auto.path}</code></p>
    <p className="muted">{auto.message}</p>
    {auto.installed
     ?<button type="button" disabled={autoBusy} onClick={remove}>Remove login launch</button>
     :<button type="button" disabled={autoBusy} onClick={install}>Install login launch</button>}
   </>:<p className="muted">{auto.message||'Login launch is not supported on this platform.'}</p>}
  </div>}
  <p className="muted">Quick Share hotkey: this app does not register a system-wide hotkey. Bind your desktop launcher to run this executable with --quick-share, or launch Quick Share from the optional tray helper. Use the in-app Quick palette (Control+K or Command+K) while the window is focused.</p>
 </details>;
}

function App(){
 const [outgoingOffer,setOutgoingOffer]=useState<OfferReceipt & {peer:string}>();
 const [book,setBook]=useState<PeerBook>();const [pulled,setPulled]=useState<ClipPreview & {pin:string,peer:string}>();
 const [offerFormat,setOfferFormat]=useState<OfferFormat>('text');
 const [data,setData]=useState<Snapshot>();const [connectionError,setConnectionError]=useState('');
 const [actionError,setActionError]=useState('');const [announcement,setAnnouncement]=useState('');
 const [clipboardOpen,setClipboardOpen]=useState(false);
 const [selected,setSelected]=useState('');const [selectedPin,setSelectedPin]=useState('');const [filter,setFilter]=useState('');const search=useRef<HTMLInputElement>(null);const [paths,setPaths]=useState<string[]>([]);
 const [message,setMessage]=useState('');const [compose,setCompose]=useState<'files'|'text'|'clipboard'>('files');
 const [panel,setPanel]=useState<'inbox'|'queue'>('queue');const [showPair,setShowPair]=useState(false);
 const [screen,setScreen]=useState<Screen>('devices');
 const [pairMode,setPairMode]=useState<PairMode>('private');
 const [privateInitial,setPrivateInitial]=useState('');
 const [toolsOpen,setToolsOpen]=useState(false);
 const [tailscale,setTailscale]=useState<TailscaleInventory>();
 const [nearby,setNearby]=useState<TailscaleInventory>();
 const [grantState,setGrantState]=useState<TailscaleGrant[]>();
 const [pairedReceipt,setPairedReceipt]=useState<{name:string,pin:string}>();
 const [receiptEligible,setReceiptEligible]=useState(false);
 const [discoveryRefresh,setDiscoveryRefresh]=useState(0);
 const [connectionDialog,setConnectionDialog]=useState(false);
 const [receiveChoice,setReceiveChoice]=useState(false);
 const [candidate,setCandidate]=useState<TailscaleCandidate>();
 const [interfaceChoices,setInterfaceChoices]=useState<PrivateInterface[]>([]);
 const [interfaceLoaded,setInterfaceLoaded]=useState(false);
 const [privateIP,setPrivateIP]=useState('');
 const [privatePort,setPrivatePort]=useState('49821');
 const [daemonPath,setDaemonPath]=useState('');
 const [manualDetails,setManualDetails]=useState(false);
 const [qrAlternatives,setQrAlternatives]=useState(false);
 const [pastePair,setPastePair]=useState(false);
 const refreshInterfaces=async()=>{
  try{const next=await bridge().PrivateInterfaces();setInterfaceChoices(next||[]);setPrivateIP(current=>next?.some(i=>i.address===current)?current:'')}
  catch{setInterfaceChoices([]);setPrivateIP('')}
  finally{setInterfaceLoaded(true)}
 };
 useEffect(()=>{if(screen==='settings'||screen==='devices'||connectionDialog||connectionError)void refreshInterfaces()},[screen,connectionError,connectionDialog]);
 const [announceRevision,setAnnounceRevision]=useState(0);
 const navigate=(next:Screen)=>{
  setScreen(next);if(next!=='devices')setPairedReceipt(undefined);if(next!=='share'){setToolsOpen(false);setClipboardOpen(false)}if(next==='inbox'){setPreview(undefined);setPanel('inbox');}else if(next==='activity'){setPreview(undefined);setPanel('queue');}
 };
 const goScreen=(next:Screen)=>{navigate(next);setAnnounceRevision(x=>x+1);};
 const activeHeading=useRef<HTMLHeadingElement>(null);
 useEffect(()=>{if(announceRevision){activeHeading.current?.focus();window.scrollTo(0,0);}},[announceRevision]);
 useEffect(()=>{
   if(screen!=='devices'||connectionError||!data){setTailscale(undefined);setNearby(undefined);return;}
   let active=true,timer:ReturnType<typeof setTimeout>|undefined;
   const poll=async()=>{
    await Promise.allSettled([
      Promise.resolve().then(()=>bridge().TailscaleCandidates()).then(next=>{if(active)setTailscale(next)},()=>{if(active)setTailscale(undefined)}),
      Promise.resolve().then(()=>bridge().NearbyCandidates()).then(next=>{if(active)setNearby(next)},()=>{if(active)setNearby(undefined)})
    ]);
    if(active)timer=setTimeout(poll,15000);
   };void poll();return()=>{active=false;clearTimeout(timer);};
 },[screen,connectionError,!!data,discoveryRefresh]);
 useEffect(()=>{
   setGrantState(undefined);
   if(screen!=='device-controls'||connectionError)return;
   let active=true,timer:ReturnType<typeof setTimeout>|undefined;
   const read=async()=>{try{const grants=await bridge().TailscaleGrants();if(active)setGrantState(grants||[])}catch{if(active)setGrantState(undefined)}
    finally{if(active)timer=setTimeout(read,5000)}
   };void read();return()=>{active=false;clearTimeout(timer)};
 },[screen,connectionError,selected,selectedPin]);
 useEffect(()=>{
  let active=true;
  void window.go?.main.App?.OpenInboxOnLaunch?.().then(open=>{if(active&&open){setPanel('inbox');setScreen('inbox');}}).catch(()=>{});
  return()=>{active=false};
 },[]);
 const [camera,setCamera]=useState(false);
 const [privateCamera,setPrivateCamera]=useState(false);
 const [nativeAvailable,setNativeAvailable]=useState(false);
 const [nativeCamera,setNativeCamera]=useState(false);
 const [privateNativeCamera,setPrivateNativeCamera]=useState(false);
 useEffect(()=>{
  let active=true;
  void window.go?.main.App?.NativePairingCameraAvailable?.().then(available=>{if(active)setNativeAvailable(available)}).catch(()=>{});
  return ()=>{active=false};
 },[]);
 const [preview,setPreview]=useState<{path:string,text:string}>();
 const [name,setName]=useState('');const [addr,setAddr]=useState('');const [pin,setPin]=useState('');
 const [card,setCard]=useState('');const [verified,setVerified]=useState(false);
 const [forward,setForward]=useState<{name:string,pin:string,id:string,deliver?:boolean}>();
 const [busy,setBusy]=useState(false);const [canStart,setCanStart]=useState(false);
 const [paletteOpen,setPaletteOpen]=useState(false);const [forwardChoosing,setForwardChoosing]=useState(false);
 useEffect(()=>{if(!paletteOpen)setForwardChoosing(false)},[paletteOpen]);
 const [recents,setRecents]=useState<string[]>(loadRecents);
 const [notifications,setNotifications]=useState<boolean>(()=>{try{return localStorage.getItem(NOTIFY_KEY)!=='0';}catch{return true;}});
 const [nativeMessage,setNativeMessage]=useState('');
 const notificationsRef=useRef(notifications);const seenInbox=useRef<Set<string>|null>(null);
 useEffect(()=>{notificationsRef.current=notifications;},[notifications]);
 useEffect(()=>{try{localStorage.setItem(NOTIFY_KEY,notifications?'1':'0');}catch{/* unavailable in this WebView */}},[notifications]);
 useEffect(()=>{void window.go?.main.App?.CanStartDaemon?.().then(setCanStart).catch(()=>{});void window.go?.main.App?.DaemonExecutable?.().then(setDaemonPath).catch(()=>{})},[]);
 const [theme,setTheme]=useState<Theme>(()=>{try{const t=localStorage.getItem('device-share-theme');return t==='light'||t==='dark'?t:'system'}catch{return 'system'}});
 useEffect(()=>{document.documentElement.dataset.theme=theme;try{localStorage.setItem('device-share-theme',theme)}catch{/* unavailable in this WebView */}},[theme]);
 useEffect(()=>{let mounted=true;const b=window.go?.main.App;if(b?.QuickShare)void b.QuickShare().then(quick=>{if(quick&&mounted)setPaletteOpen(true)}).catch(()=>{});return()=>{mounted=false}},[]);
 const add=useCallback((next:string[])=>{setPaths(current=>[...new Set([...current,...next])]);setCompose('files')},[]);
 useEffect(()=>{
  let active=true;
  const api=window.go?.main.App;
  if(api?.InitialShareSelection)void api.InitialShareSelection().then(selected=>{
   if(active&&Array.isArray(selected)&&selected.length>0&&selected.length<=256&&selected.every(p=>typeof p==='string'&&p.length>0)){
    add(selected);
    setAnnouncement('File manager selection loaded. Review the items and choose a trusted device before sending.');
   }
  }).catch(()=>{if(active)setActionError('Could not load the startup file selection. Choose files again.');});
  return()=>{active=false};
 },[add]);
 const refreshId=useRef(0);const fastQueue=useRef(false);
 const inboxKey=(item:Entry)=>item.transfer_key||item.path||[item.sender,item.received,item.name,item.filename,item.kind,item.status].filter(Boolean).join('|');
 const update=useCallback(async()=>{
   const id=++refreshId.current;
   try{const snapshot=await bridge().Snapshot();
    if(id!==refreshId.current)return;
    setData(snapshot);setConnectionError('');
    fastQueue.current=snapshot.queue?.some(item=>item.status==='sending'&&!!item.progress)??false;
    const inbox=snapshot.inbox??[];
    const keys=inbox.map(inboxKey);
    if(seenInbox.current===null){
     seenInbox.current=new Set(keys);
    }else{
     const fresh=inbox.filter(item=>!seenInbox.current!.has(inboxKey(item)));
     keys.forEach(k=>seenInbox.current!.add(k));
     // While the window is hidden the app itself sends the notifications.
     if(notificationsRef.current&&fresh.length&&!(await bridge().WindowIsHidden?.())){
      for(const item of fresh){
       const title='New item received';
       const body=[entryLabel(item),item.sender?'from '+item.sender:'',item.kind?'('+item.kind+')':''].filter(Boolean).join(' ');
       void bridge().Notify(title,body).then(()=>{if(id===refreshId.current)setNativeMessage('Desktop notification requested for '+entryLabel(item)+'.');}).catch(e=>{if(id===refreshId.current)setNativeMessage('Desktop notification failed: '+errorText(e));});
      }
     }
    }
    try{const nextBook=await bridge().PeerBook();if(id===refreshId.current)setBook(nextBook);}
    catch{if(id===refreshId.current)setBook(undefined);}}
   catch(e){if(id===refreshId.current){fastQueue.current=false;setConnectionError(errorText(e));}}
 },[]);
 useEffect(()=>{let active=true;let task:ReturnType<typeof setTimeout>;const loop=async()=>{await update();if(active) task=setTimeout(loop,fastQueue.current&&document.visibilityState==='visible'?600:1800);};void loop();return()=>{active=false;clearTimeout(task);}},[update]);
 useEffect(()=>{
  const report=()=>{void window.go?.main.App?.SetWindowHidden?.(document.hidden);};
  window.addEventListener('focus',report);window.addEventListener('blur',report);document.addEventListener('visibilitychange',report);
  return()=>{window.removeEventListener('focus',report);window.removeEventListener('blur',report);document.removeEventListener('visibilitychange',report);};
 },[]);
 useEffect(()=>{window.runtime?.OnFileDrop?.((_x,_y,dropped)=>add(dropped),true);
  const off=window.runtime?.EventsOn?.('share-selection',add);
   return()=>{off?.();window.runtime?.OnFileDropOff?.();};},[add]);
 async function act(operation:()=>Promise<void>){
  if(busy)return;setBusy(true);setActionError('');setAnnouncement('');setPairedReceipt(undefined);
  try{await operation();await update()}catch(e){setActionError(errorText(e))}finally{setBusy(false)}
 }
 useEffect(()=>{
   const shortcut=(e:KeyboardEvent)=>{
    if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){e.preventDefault();setPaletteOpen(open=>!open);}
    else if(e.key==='Escape'){setPaletteOpen(open=>open?false:open);}
   };
   window.addEventListener('keydown',shortcut);return()=>window.removeEventListener('keydown',shortcut);
 },[]);
 const favorites=book?.favorites??[];
 const peers=orderPeers([...(data?.peers??[])],favorites,recents);
 const peer=peers.find(p=>p.name===selected&&p.fingerprint===selectedPin); const receiptPeer=!!pairedReceipt&&peers.some(p=>p.name===pairedReceipt.name&&p.fingerprint===pairedReceipt.pin);
 useEffect(()=>{
   setReceiptEligible(false);
   if(connectionError||screen!=='devices'||!pairedReceipt||!receiptPeer||showPair)return;
   let active=true,timer:ReturnType<typeof setTimeout>|undefined;
   const read=async()=>{
    try{
     const [inventory,grants]=await Promise.all([bridge().TailscaleCandidates(),bridge().TailscaleGrants()]);
     if(active)setReceiptEligible(!!inventory.available&&(grants||[]).some(g=>g.peer===pairedReceipt.name&&g.fingerprint===pairedReceipt.pin&&!g.enabled));
    }catch{if(active)setReceiptEligible(false)}
    finally{if(active)timer=setTimeout(read,5000)}
   };void read();return()=>{active=false;clearTimeout(timer)}
 },[pairedReceipt,receiptPeer,screen,connectionError,showPair]);
 useEffect(()=>{if(connectionError)setPairedReceipt(undefined)},[connectionError]);
 const changeSuggestionGrant=(target:{name:string,pin:string},enabled:boolean,fromReceipt=false)=>{
   if(enabled&&!window.confirm('Share Tailscale device names and IP addresses with '+target.name+' for this session? This does not grant trust or permission to send files.'))return;
   void act(async()=>{
    if(fromReceipt){
     const [inventory,grants]=await Promise.all([bridge().TailscaleCandidates(),bridge().TailscaleGrants()]);
     if(!inventory.available||!(grants||[]).some(g=>g.peer===target.name&&g.fingerprint===target.pin&&!g.enabled))throw Error('Device suggestions are no longer available for this paired device.');
    }
    const receipt=await bridge().SetTailscaleGrant(target.name,target.pin,enabled);
    if(receipt.peer!==target.name||receipt.fingerprint!==target.pin||receipt.enabled!==enabled)throw Error('The sharing change was not confirmed.');
    setGrantState(await bridge().TailscaleGrants()||[]);setAnnouncement(enabled?'Device suggestions shared with '+target.name+' for this session.':'Device suggestions sharing disabled.');
   });
 };

 const permissions=peer?.permissions??{files:true,text:true,clipboard:true};
 const stopForward=async()=>{const id=forward?.id;setForward(undefined);if(id)await bridge().StopDraftClipboardForwarding(id);};
 const changeDraftPolicy=(action:'enable'|'pause',target:{name:string,pin:string})=>void act(async()=>{
  const result=action==='enable'?await bridge().EnableDraftClipboardPolicy(target.name,target.pin):await bridge().PauseDraftClipboardPolicy(target.name,target.pin);
  if(result.state==='cancelled'){setAnnouncement('Automatic policy unchanged.');return;}
  if(action==='enable'&&result.state==='enabled'){setAnnouncement('Automatic policy enabled for '+target.name+'. Start draft copy offers separately.');return;}
  if(action==='pause'&&result.state==='paused'){if(forward?.name===target.name&&forward.pin===target.pin)await stopForward();setAnnouncement('Automatic policy paused for '+target.name+'.');return;}
  throw new Error('Automatic policy update unavailable.');
 });
 const forwardPeer=data?.peers?.find(p=>p.name===forward?.name&&p.fingerprint===forward?.pin);
 useEffect(()=>{if(forward&&(screen!=='share'||!toolsOpen||compose!=='clipboard'||selected!==forward.name||selectedPin!==forward.pin||!!connectionError||(data&&!forwardPeer))){
   setForward(undefined);void bridge().StopDraftClipboardForwarding(forward.id).catch(()=>{});
 }},[forward,data,forwardPeer,compose,selected,selectedPin,connectionError,screen,toolsOpen]);
 const offerCopiedDraft=(e:React.ClipboardEvent<HTMLTextAreaElement>)=>{
  if(!e.nativeEvent.isTrusted||!forward||!peer||peer.name!==forward.name||peer.fingerprint!==forward.pin||compose!=='clipboard'||busy||connectionError)return;
  const field=e.currentTarget;const chosen=field.value.slice(field.selectionStart,field.selectionEnd);
  if(!chosen)return;
  const source=forward;
  void act(async()=>{
   try{
    const result=await bridge().OfferCopiedDraft(source.id,chosen);
    if(result.state==='offered'&&result.offer_id&&result.expires){
     if(source.deliver&&result.auto_delivery==='received'){setOutgoingOffer(undefined);setAnnouncement('Draft delivered to '+source.name+'’s volatile application inbox.');}
     else if(source.deliver&&result.auto_delivery==='not_confirmed'){setOutgoingOffer({peer:source.name,offer_id:result.offer_id,expires:result.expires});setAnnouncement('Automatic delivery not confirmed. Check the recipient’s app inbox; the manual offer may still be available. Do not replay automatically.');}
     else if(!source.deliver&&!result.auto_delivery){setOutgoingOffer({peer:source.name,offer_id:result.offer_id,expires:result.expires});setAnnouncement('Copied draft offered once to '+source.name+'.');}
     else{throw new Error('Draft delivery receipt unavailable.');}
    }
    else if(result.state==='skipped'){setAnnouncement('Draft copy kept local under the automatic source policy.');}
    else{throw new Error('Draft offer receipt unavailable.');}
   }catch(e){setForward(undefined);void bridge().StopDraftClipboardForwarding(source.id).catch(()=>{});throw e;}
  });
 };
 const choosePeer=(p:Peer)=>{
  setPulled(undefined);setOfferFormat('text');setSelected(p.name);setSelectedPin(p.fingerprint);
  setRecents(prev=>{const next=[p.fingerprint,...prev.filter(fp=>fp!==p.fingerprint)].slice(0,6);try{localStorage.setItem(RECENT_KEY,JSON.stringify(next));}catch{/* unavailable */}return next;});
 };
 const changeNotifications=(value:boolean)=>{
  setNotifications(value);
  void window.go?.main.App?.SetRequestNotifications?.(value);
  setNativeMessage(value?'Desktop notifications enabled for requests and received items.':'Desktop notifications disabled.');
 };
 const setPermission=(key:keyof Permissions,value:boolean)=>{if(peer)void act(async()=>{
   await bridge().SetPeerPermissions(peer.name,peer.fingerprint,{...permissions,[key]:value});setAnnouncement('Receive permissions updated.');
  });};
 const queueAct=(id:string,action:QueueAction)=>{
   if(action==='cancel'&&!window.confirm('Cancel this transfer? Completed files remain in the recipient inbox.'))return;
   if(action==='discard'&&!window.confirm('Remove this record from the queue? Received files are not affected.'))return;
   void act(async()=>{await bridge().QueueAction(id,action);setAnnouncement({cancel:'Transfer cancelled.',retry:'Transfer queued for retry.',prioritize:'Transfer moved to the front.',discard:'Queue record removed.',pause:'Transfer paused.',resume:'Transfer queued to resume.'}[action]);});
  };
 const previewCard=(image?:File, scanned?:string, native=false)=>{setCamera(false);setPrivateCamera(false);setVerified(false);void act(async()=>{
    let raw:string;
    if(native){
      const selected=await bridge().ChoosePairingPNG();
      if(!selected)return;
      raw=(await import('./qr-image')).readPairingPixels(selected);
    }else raw=image ? await (await import('./qr-image')).readPairingPNG(image) : scanned ?? card;
    if(isPrivateDraft(raw.trim())){setPrivateInitial(raw.trim());setPairMode('private');setAnnouncement('QR loaded. Review and connect.');return;}
    const v=await bridge().PreviewPairCard(raw);
    setCard(raw);setName(v.name);setAddr(v.address);setPin(v.fingerprint);setVerified(false);setManualDetails(true);
    setAnnouncement('Card preview loaded. No trust has been granted.');
  });};
 useEffect(()=>{if(connectionError||busy){setCamera(false);setPrivateCamera(false);setVerified(false);}},[connectionError,busy]);
 const visiblePeers=peers.filter(p=>p.name.toLowerCase().includes(filter.trim().toLowerCase()));
 const displayed=(panel==='inbox'?data?.inbox:data?.queue)??[];
 const send=()=>act(async()=>{
   if(!peer)return;
   if(compose==='clipboard')await bridge().SendClipboard(peer.name,peer.fingerprint,message);
   else await bridge().Send(peer.name,peer.fingerprint,compose==='files'?paths:[],compose==='text'?message:'');
   setPaths([]);setMessage('');navigate('activity');setAnnouncement('Added to the transfer queue.');
 });
 const dismissPair=()=>{setShowPair(false);setCamera(false);setPrivateCamera(false);setVerified(false);setCandidate(undefined);setPrivateInitial('');};
 const openPair=(discovered?:TailscaleCandidate) => {
  setCamera(false);setPrivateCamera(false);setVerified(false);setPairMode(discovered?'add':'private');setPrivateInitial('');setCard('');setPin('');
  setName(discovered?.name||'');setAddr(discovered?.address||'');setCandidate(discovered);setManualDetails(!!discovered);setQrAlternatives(false);setPastePair(false);setShowPair(true);setActionError('');setAnnouncement('');setPairedReceipt(undefined);
 };
 const selectPairMode=(mode:PairMode)=>{setCamera(false);setPrivateCamera(false);setVerified(false);setPrivateInitial('');setPairMode(mode);};
 const chooseDestination=(p:Peer)=>{choosePeer(p);goScreen('share');};
 const knownAddresses=new Set(peers.flatMap(p=>[p.address,...(p.endpoints||[])]));
 const pairCandidates:TailscaleCandidate[]=[];
 if(!connectionError)for(const [inventory,source] of [[nearby,'Nearby'],[tailscale,'Tailscale']] as const){
  if(!inventory?.available)continue;
  for(const c of inventory.candidates||[]){
   const addresses=[c.address,...(c.alternate_addresses||[])];
   if(addresses.some(address=>knownAddresses.has(address)))continue;
   addresses.forEach(address=>knownAddresses.add(address));
   if(c.name.toLowerCase().includes(filter.trim().toLowerCase()))pairCandidates.push({...c,source});
  }
 }
 const selectedGrant=grantState?.find(g=>g.peer===peer?.name&&g.fingerprint===peer?.fingerprint);
 const boundLocal=data?.status.address?.startsWith('127.')||data?.status.address?.startsWith('[::1]');
 const canShare=!!data&&!connectionError;
 const selectedAddress=privateIP.includes(':')?'['+privateIP+']:'+privatePort:privateIP+':'+privatePort;
 const startPrivate=(address:string)=>void act(async()=>{const started=await bridge().StartPrivateDaemon(address);setAnnouncement(started?'Private sharing started on '+address+'.':'Sharing not started.');if(started)setConnectionDialog(false);});
 const startLocal=()=>{if(window.confirm('Start the local-only engine? '+(daemonPath?'\nExecutable: '+daemonPath:'')+'\nIt may keep running after closing MeDrop.'))void act(async()=>{await bridge().StartLocalDaemon();setAnnouncement('Ready to find devices.');setConnectionDialog(false)})};
 const privatePortValid=/^\d{1,5}$/.test(privatePort)&&Number(privatePort)>0&&Number(privatePort)<=65535;
 const networkSettings=<div className="network-settings">
  <div className="setting-row"><span><strong>{canShare?'Listening address':'Sharing is off'}</strong><small>{canShare?(data?.status.address||'Unknown'):'Choose a private network to receive.'}</small></span><button onClick={()=>void refreshInterfaces()}>Refresh networks</button></div>
  {canShare?<p className="muted">{boundLocal?'Local-only engine is running. Stop it from the terminal (share daemon stop, using the same state) before choosing a LAN or VPN address.':'Sharing on the selected address. To change it, stop the engine explicitly before restarting.'}</p>:<>
   <label>Network address<select aria-label="Private network address" value={privateIP} disabled={busy||!canStart} onChange={e=>setPrivateIP(e.target.value)}>
    <option value="">Choose a network</option>{interfaceChoices.map(i=><option key={i.address} value={i.address}>{i.name} · {i.address}{i.vpn?' (VPN / mesh)':''}</option>)}
   </select></label>
   <label>Port<input type="number" min="1" max="65535" value={privatePort} disabled={busy||!canStart} onChange={e=>setPrivatePort(e.target.value)}/></label>
   <div className="actions"><button className="primary" disabled={busy||!canStart||!privateIP||!privatePortValid} onClick={()=>startPrivate(selectedAddress)}>Start sharing</button><button disabled={busy||!canStart} onClick={startLocal}>Start local only</button></div>
   {interfaceLoaded&&!interfaceChoices.length&&<p className="muted">No assigned private network addresses found.</p>}
   {!canStart&&<p className="muted">Keep the packaged bin folder beside MeDrop, or launch with --daemon /absolute/path/to/shared.</p>}
  </>}
 </div>;
 return <div className="app">
  <header><button className="text-button" onClick={()=>{location.hash='';location.reload()}}>Back</button><span className="glyph"><ShareMark/></span><div className="app-title"><h1>MeDrop</h1></div>
   <span className={'status '+(canShare?'online':'')}>{canShare?(boundLocal?'Send only':'Ready'):'Not started'}</span>
   {canShare&&<button className="header-pair primary" disabled={busy} onClick={()=>openPair()}>+ Pair</button>}
  </header>
  <div className="app-shell">
   <nav className="app-nav" aria-label="Workspace navigation">{(['devices','share','activity','inbox','settings'] as const).map(item=><a key={item} href={'#'+item} aria-current={screen===item||item==='settings'&&screen==='device-controls'?'page':undefined} onClick={e=>{e.preventDefault();goScreen(item)}}><NavIcon name={item}/><span>{screenNames[item]}</span></a>)}</nav>
   <main className="screen-main">
    {connectionError&&screen!=='devices'&&<aside role="status" className="connection"><span>Sharing engine disconnected.</span><button onClick={()=>goScreen('devices')}>Find devices</button></aside>}
    {forward&&<aside className="connection" role="status"><span>{forward.deliver?'Draft copies may deliver to '+forward.name+'’s opted-in application inbox. No system clipboard monitoring.':'Draft copies may create a one-time offer to '+forward.name+'. No system clipboard monitoring.'}</span> <button disabled={busy} onClick={()=>void act(stopForward)}>Stop draft offers</button> <button disabled={busy||!!connectionError} onClick={()=>changeDraftPolicy('pause',forward)}>Review and pause policy…</button></aside>}
    {(actionError||announcement)&&!showPair&&<div className="feedback"><p role={actionError?'alert':'status'} className={actionError?'error':'announcement'}>{actionError||announcement}</p>{!actionError&&canShare&&screen==='devices'&&receiptPeer&&receiptEligible&&pairedReceipt&&<button className="text-button pair-suggestion-shortcut" disabled={busy} onClick={()=>changeSuggestionGrant(pairedReceipt,true,true)}>Share Tailscale suggestions</button>}<button aria-label="Dismiss message" onClick={()=>{setActionError('');setAnnouncement('');setPairedReceipt(undefined)}}>×</button></div>}
    <section className="devices page" aria-labelledby="devices" hidden={screen!=='devices'}>
    <div className="page-heading"><div><h2 id="devices" tabIndex={-1} ref={screen==='devices'?activeHeading:undefined}>Your devices</h2><p className="muted">Pick a device to send something.</p></div>{canShare&&<button onClick={()=>{setDiscoveryRefresh(x=>x+1);void update()}}>Refresh</button>}</div>
    <div className="local-identity device-orbit"><span className="local-mark"><ShareMark/></span><div><strong>{data?.status.name||'This device'}</strong><small>{canShare?(boundLocal?'Send only':'Ready to receive'):'Not sharing yet'}</small></div>{canShare&&<button onClick={()=>goScreen('settings')}>Network</button>}</div>
    {paths.length>0&&<div className="draft-note"><span>{paths.length} {paths.length===1?'item':'items'} ready to send</span><button onClick={()=>goScreen('share')}>Review draft</button></div>}
    {!canShare?<div className="start-card"><h3>Share with your devices</h3><p className="muted">Find devices on your network, or add a friend with their QR code.</p><button className="primary" disabled={busy} onClick={()=>{setReceiveChoice(false);setConnectionDialog(true)}}>Find devices</button></div>:<>
    <label className="sr" htmlFor="device-filter">Find a device</label>
    <input className="filter" type="search" id="device-filter" ref={search} value={filter} onChange={e=>setFilter(e.target.value)} placeholder="Find a device" aria-keyshortcuts="Control+K Meta+K"/>
    <div className="device-field" style={{'--wails-drop-target':'drop'} as React.CSSProperties}>
    <div className="peer-field-title"><strong>Devices</strong><small>{visiblePeers.length+pairCandidates.length} shown</small></div>
    <div className="unified-devices"><fieldset className="peer-list"><legend className="sr">Transfer destination</legend>
    {visiblePeers.map(p=><label key={p.name} className={peer?.name===p.name?'peer active':'peer'}>
      <input type="radio" name="peer" checked={peer?.name===p.name} onChange={()=>chooseDestination(p)} onClick={()=>{if(peer?.name===p.name)goScreen('share')}} onKeyDown={e=>{if(e.key==='Enter'){e.preventDefault();chooseDestination(p)}}}/>
      <PeerAvatar name={p.name}/><span className="peer-label"><strong>{p.name}{favorites.includes(p.name)?' ★':''}</strong><small title={p.address}>Paired · Send</small></span>
    </label>)}</fieldset>
    <ul className="candidate-list" aria-label="Unpaired device suggestions">{pairCandidates.map(c=><li key={c.address}><button className="peer candidate-peer" disabled={busy} onClick={()=>openPair(c)}><PeerAvatar name={c.name}/><span className="peer-label"><strong>{c.name}</strong><small title={c.address}>{c.source} · Pair</small></span></button></li>)}</ul>
    </div>
    {visiblePeers.length+pairCandidates.length===0&&<div className="empty-devices"><p>{filter.trim()?'No matching devices.':'No devices found yet.'}</p>{!filter.trim()&&<button className="primary" disabled={busy} onClick={()=>openPair()}>Add a device</button>}</div>}
    <p className="device-note">Reachability is checked when you send. Suggestions are not trusted until paired.</p></div>
    {!tailscale?.available&&interfaceChoices.some(i=>i.vpn)&&<p className="muted compact-note">VPN device list unavailable. <button className="text-button" onClick={()=>openPair()}>Add by QR or address</button></p>}
    <div className="device-shortcuts"><button className="text-button" onClick={()=>setPaletteOpen(true)} title="Ctrl/⌘ K">Quick palette</button>
    {peer&&<button className="text-button" onClick={()=>goScreen('device-controls')}>Manage {peer.name}</button>}</div>
    </>}
   </section>
   {connectionDialog&&<PairingDialog onClose={()=>{setConnectionDialog(false);setPrivateIP('');setReceiveChoice(false)}} title="Find devices" subtitle="Choose how to connect.">
    <div className="start-options">
     {!receiveChoice?<><button className="primary" disabled={busy||!canStart} onClick={startLocal}>Find devices (send only)</button>
      <button disabled={busy||!canStart} onClick={()=>setReceiveChoice(true)}>Find and receive</button></>:<>
     <label>Network<select value={privateIP} disabled={busy||!canStart} onChange={e=>setPrivateIP(e.target.value)}>
      <option value="">Choose Wi-Fi or VPN</option>{interfaceChoices.map(i=><option key={i.address} value={i.address}>{i.vpn?'VPN / mesh':i.name} · {i.address}</option>)}
     </select></label>
     <button className="primary" disabled={busy||!canStart||!privateIP||!privatePortValid} onClick={()=>startPrivate(selectedAddress)}>Find and receive</button>
     {interfaceLoaded&&!interfaceChoices.length&&<p className="muted">No private network found.</p>}
     <button className="text-button" onClick={()=>setReceiveChoice(false)}>Back</button></>}
     {!canStart&&<p className="muted">Keep the packaged bin folder beside MeDrop, or configure a daemon.</p>}
    </div>
   </PairingDialog>}
   {showPair&&<PairingDialog onClose={dismissPair}>
    {boundLocal&&<div className="network-info"><span>Local-only listener. Other devices cannot connect until private sharing is enabled.</span><button onClick={()=>{dismissPair();goScreen('settings')}}>Connection settings</button></div>}
    <div className="switch pair-modes"  role="group" aria-label="Pairing method">
     <button aria-pressed={pairMode==='private'} onClick={()=>selectPairMode('private')}>Pair with QR</button>
     <button aria-pressed={pairMode!=='private'} onClick={()=>selectPairMode('add')}>Manual or card</button>
    </div>
    {pairMode==='show'&&<>{boundLocal&&<p className="muted">This code is only reachable on this computer. Enable private sharing for remote pairing.</p>}<PairOffer getAPI={bridge} disabled={busy||!!connectionError} /></>}
    {pairMode==='private'&&<PrivatePair getAPI={bridge} disabled={busy||!!connectionError||!!boundLocal} localPin={data?.status.fingerprint||''} initialCard={privateInitial} onLegacyCard={raw=>{setPairMode('add');setPrivateInitial('');setPastePair(true);previewCard(undefined,raw)}} cameraOpen={privateCamera} nativeAvailable={nativeAvailable} nativeCamera={privateNativeCamera} onCameraChange={(open,native=false)=>{setPrivateCamera(open);setPrivateNativeCamera(native);if(open){setCamera(false);setVerified(false);}}} onReview={p=>{
      setName(p.name);setAddr(p.address);setPin(p.fingerprint);setCard('');setCamera(false);setVerified(false);setManualDetails(true);setPairMode('add');
    }}/>}
    {pairMode==='add'&&<form className="pair-form" onSubmit={e=>{e.preventDefault();if(!manualDetails||!verified||camera||privateCamera)return;void act(async()=>{const target={name:name.trim(),pin:pin.trim().toLowerCase()};await bridge().Pair(target.name,addr.trim(),target.pin);dismissPair();setSelected(target.name);setSelectedPin(target.pin);setPairedReceipt(target);setName('');setAddr('');setPin('');setCard('');setVerified(false);navigate('devices');setAnnouncement('Peer saved. Pair back on the other device.');})}}>
     {candidate&&<div className="saved-state">Suggested via {candidate.source||'Tailscale'}. Verify this device before trusting it.</div>}
     <div className="pair-source"><h3>Scan the other device’s QR</h3>
     <div className="actions">
     <button type="button" disabled={!camera&&(busy||!!connectionError)} onClick={()=>{
       setCamera(!camera);setNativeCamera(false);setPrivateCamera(false);setVerified(false);
     }}>{camera?'Close camera':'Scan with camera'}</button>
     <button type="button" disabled={busy||!!connectionError} onClick={()=>previewCard(undefined,undefined,true)}>Choose QR image</button>
     </div>
     <button type="button" className="text-button" aria-expanded={pastePair} onClick={()=>setPastePair(v=>!v)}>Paste a pairing card</button>
     <div className="pair-paste" hidden={!pastePair}><label>Pairing card text<input value={card} maxLength={1024} onChange={e=>{setCard(e.target.value);setVerified(false)}} spellCheck={false} placeholder="deviceshare://pair?…" /></label><button type="button" disabled={!card.trim()||busy||!!connectionError} onClick={()=>previewCard()}>Preview pairing card</button></div>
     <button type="button" className="text-button" aria-expanded={qrAlternatives} onClick={()=>setQrAlternatives(v=>!v)}>More QR options</button>
     <div hidden={!qrAlternatives}><label>Pairing QR image (PNG)<input type="file" accept="image/png,.png" disabled={busy||!!connectionError} onChange={e=>{
       const image=e.currentTarget.files?.[0];e.currentTarget.value='';if(image)previewCard(image);
     }}/></label>
     {nativeAvailable&&!camera&&<button type="button" disabled={busy||!!connectionError} onClick={()=>{setCamera(true);setNativeCamera(true);setPrivateCamera(false);setVerified(false)}}>Scan pairing QR with native camera</button>}</div>
     {camera&&!connectionError&&(nativeCamera?<NativePairCamera getAPI={bridge} onCard={raw=>previewCard(undefined,raw)}/>:<PairCamera onCard={raw=>previewCard(undefined,raw)} />)}

     </div>
     <button type="button" aria-expanded={manualDetails} onClick={()=>{setManualDetails(v=>!v);setVerified(false)}}>{manualDetails?'Hide device details':'Enter address and fingerprint manually'}</button>
     <div className="pair-review" hidden={!manualDetails}><h3>Confirm device identity</h3><p>Compare both complete fingerprints on a separate trusted channel.</p><details><summary>This device’s fingerprint</summary><code>{data?.status.fingerprint||'Unavailable'}</code><button type="button" disabled={!data?.status.fingerprint} onClick={()=>void act(async()=>{await bridge().CopyText(data!.status.fingerprint);setAnnouncement('Fingerprint copied.')})}>Copy fingerprint</button></details>
     <label>Device name<input value={name} onChange={e=>{setName(e.target.value);setVerified(false)}} required /></label>
     <label>Address and port<input value={addr} placeholder="192.168.1.20:49821" onChange={e=>{setAddr(e.target.value);setVerified(false)}} spellCheck={false} required /></label>
     <label>Certificate fingerprint<input value={pin} onChange={e=>{setPin(e.target.value);setVerified(false)}} spellCheck={false} required /></label>
     <label><input type="checkbox" checked={verified} disabled={busy||camera||privateCamera} onChange={e=>setVerified(e.target.checked)} /> I compared the complete fingerprint on a separate trusted channel</label>
     <button className="primary" disabled={busy||camera||privateCamera||!!connectionError||!manualDetails||!verified||!/^([0-9a-f]{64})$/i.test(pin.trim())}>Save trusted device</button>
     </div>
    </form>}
    {pairMode==='add'&&<button className="text-button" onClick={()=>selectPairMode('show')}>Other one-time code</button>}
    {actionError&&<p role="alert" className="error">{actionError}</p>}{announcement&&<p role="status" className="announcement">{announcement}</p>}
    </PairingDialog>}
    <section className="page compose-page" aria-labelledby="share" hidden={screen!=='share'}>
      <div className="section-title"><div><h2 id="share" tabIndex={-1} ref={screen==='share'?activeHeading:undefined}>Send</h2>{!peer&&<p className="muted">Choose a trusted device to continue.</p>}</div><div className="switch" role="group" aria-label="Content type">
       <button aria-pressed={compose==='files'} onClick={()=>setCompose('files')}>Files</button><button aria-pressed={compose==='text'} onClick={()=>setCompose('text')}>Text</button><button aria-pressed={compose==='clipboard'} onClick={()=>setCompose('clipboard')}>Clipboard</button>
      </div></div>
      <div className="composer-recipient"><span>{peer?<><PeerAvatar name={peer.name}/><strong>{peer.name}</strong><small>Trusted</small></>:<strong>No device selected</strong>}</span><button onClick={()=>goScreen('devices')}>{peer?'Change device':'Choose device'}</button>{peer&&<button onClick={()=>goScreen('device-controls')}>Device settings</button>}</div>
      {compose==='files'?<div className="drop"  style={{'--wails-drop-target':'drop'} as React.CSSProperties}>
        <span aria-hidden="true" className="drop-icon"><svg viewBox="0 0 32 32" fill="none"><path d="M7 10h8l3 3h8v11a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V12a2 2 0 0 1 1-2Z" stroke="currentColor" strokeWidth="1.7" strokeLinejoin="round"/><path d="M16 3v15m-4-4 4 4 4-4" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round"/></svg></span><strong>Drop files or folders here</strong><p>Or pick something from your device.</p>
        <div className="actions"><button disabled={busy} onClick={()=>void act(async()=>add(await bridge().ChooseFiles()||[]))}>Choose files</button>
        <button disabled={busy} onClick={()=>void act(async()=>{const p=await bridge().ChooseFolder();if(p)add([p])})}>Choose folder</button></div>
      </div>:<div className="text-zone"><label>{compose==='clipboard'?'Clipboard text to send':'Text to send'}<textarea value={message} onChange={e=>setMessage(e.target.value)} onCopy={offerCopiedDraft} placeholder="Paste a URL, a snippet, or a note…" /></label>
      <button disabled={busy} onClick={()=>void act(async()=>{setMessage(await bridge().PasteClipboard())})}>Use clipboard text</button></div>}
      {compose==='files'&&paths.length>0&&<ul className="picked">{paths.map(p=><li key={p}><span title={p}>{displayPath(p)}</span><button aria-label={'Remove '+displayPath(p)} onClick={()=>setPaths(old=>old.filter(x=>x!==p))}>×</button></li>)}</ul>}
      <div className="submit"><div className="send-destination">{peer?<PeerAvatar name={peer.name}/>:<span className="destination-empty" aria-hidden="true"><ShareMark/></span>}<span><small>{peer?'Destination':'Before you send'}</small><strong>{peer?peer.name:'Select a device to continue'}</strong></span></div>
      <button className="primary" disabled={busy||!!connectionError||!peer||(compose==='files'?!paths.length:!message)} onClick={()=>void send()}>{busy?'Working…':'Send'}</button></div>
      <div className="more-actions"><button aria-expanded={toolsOpen} onClick={()=>{setToolsOpen(v=>!v);if(!toolsOpen)setCompose('clipboard')}}>Clipboard tools</button><button onClick={()=>goScreen('device-controls')}>Send to multiple devices</button></div>
    </section>
    {screen==='share'&&toolsOpen&&<section className="clipboard-tools page" aria-label="Clipboard tools">
     <div className="page-heading"><h3>Clipboard tools</h3><button onClick={()=>{setToolsOpen(false);setClipboardOpen(false)}}>Close tools</button></div>
     <SourceInboxPanel api={bridge} selected={peer?{name:peer.name,pin:peer.fingerprint}:undefined} offline={!!connectionError}/>
     <ClipboardHistoryPanel load={()=>bridge().ClipboardHistory()} clearSaved={()=>bridge().ClearClipboardHistory()} removeEntry={key=>bridge().RemoveClipboardHistoryEntry(key)} offline={!!connectionError}/>
    {peer&&<details className="permission-panel" onToggle={e=>setClipboardOpen(e.currentTarget.open)}><summary>One-time clipboard sharing</summary>
    <p className="muted">Text offers use only what is already in the Clipboard composer. The selected device can retrieve it once for a short time. URLs and HTML stay as text in the preview. Copy is optional.</p>
    <label className="muted">Offer format <select aria-label="Offer format" value={offerFormat} disabled={busy||!!connectionError}
      onChange={e=>setOfferFormat(e.target.value as OfferFormat)}>
      <option value="text">Plain text</option><option value="html">HTML source</option><option value="url">HTTP(S) URL</option>
    </select></label>
    <button disabled={busy||!!connectionError||compose!=='clipboard'||!message} onClick={()=>{
      if(!window.confirm('Offer the composer as '+offerFormatName[offerFormat]+' to '+peer.name+'? This replaces any previous offer on this device.'))return;
      void act(async()=>{
        const api=bridge();
        const receipt=offerFormat==='text'?await api.OfferClipboard(peer.name,peer.fingerprint,message):
          await api.OfferTypedClipboard(peer.name,peer.fingerprint,offerFormat,message);
        setOutgoingOffer({...receipt,peer:peer.name});setAnnouncement('One-time offer created for '+peer.name+'.');
      });
    }}>{offerFormat==='text'?'Offer composer text':'Offer as '+offerFormatName[offerFormat]}</button>
    <button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{
      const receipt=await bridge().OfferClipboardPNG(peer.name,peer.fingerprint);
      if(receipt){
        setOutgoingOffer({...receipt,peer:peer.name});
        setAnnouncement('One-time PNG offer created for '+peer.name+'.');
      }
    })}>Choose an existing PNG to offer</button>
    <button disabled={busy||!!connectionError} onClick={()=>{setPulled(undefined);void act(async()=>{
      const preview=await bridge().PullClipboardPreview(peer.name,peer.fingerprint);
      setPulled({...preview,peer:peer.name,pin:peer.fingerprint});
    });}}>Pull offered text</button>
    <p className="muted">Choose a new filename before pulling an image offer. If the offer contains text instead, it is previewed and nothing is saved.</p>
    <button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{
      const result=await bridge().SaveClipboardPNG(peer.name,peer.fingerprint);
      if(result.saved){setPulled(undefined);setAnnouncement('Offered PNG saved.');}
      else if(result.preview){
        setPulled({...result.preview,peer:peer.name,pin:peer.fingerprint});
        setAnnouncement('This offer contained text. Nothing was saved.');
      }
    })}>Choose where to save offered PNG</button>
    {clipboardOpen&&<ClipboardPNGReviewPanel key={peer.name+":"+peer.fingerprint} api={bridge} peer={peer.name} pin={peer.fingerprint} busy={busy||!!connectionError}/>}
    {pulled?.peer===peer.name&&pulled.pin===peer.fingerprint&&<>
      <p className="muted">{offerFormatName[pulled.format]} preview</p>
      <pre className="inbox-preview">{pulled.text}</pre>
      <button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{await bridge().CopyText(pulled.text);setPulled(undefined);setAnnouncement('Offered text copied.');})}>Copy offered text</button>
      <button disabled={busy} onClick={()=>setPulled(undefined)}>Dismiss preview</button>
    </>}
    </details>}
    {outgoingOffer&&<div className="permission-panel"><p><strong>Last clipboard offer: {outgoingOffer.peer}</strong></p><p className="muted">Expires at {new Date(outgoingOffer.expires).toLocaleTimeString()}. Cancelling cannot recall content already retrieved.</p><button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{
      const cancelled=await bridge().CancelClipboardOffer(outgoingOffer.offer_id);
      setOutgoingOffer(current=>current?.offer_id===outgoingOffer.offer_id?undefined:current);
      setAnnouncement(cancelled?'Clipboard offer for '+outgoingOffer.peer+' cancelled.':'Clipboard offer for '+outgoingOffer.peer+' is no longer available. It may have expired, been replaced, or already been retrieved.');
    })}>Cancel clipboard offer</button></div>}
    {peer&&!forward&&<details className="permission-panel"><summary>Automatic draft offers</summary><p className="muted">Optional: when you explicitly copy selected text from the Clipboard draft here, offer it once to this trusted device. Other apps’ clipboard contents are never monitored. Review and enable the automatic clipboard policy for this exact peer first. Enabling policy does not start draft offers. App exclusions disable unattributed sources. Off when you change devices or restart. Do not copy secrets; filtering is only best effort.</p><div className="actions"><button disabled={busy||!!connectionError} onClick={()=>changeDraftPolicy('enable',{name:peer.name,pin:peer.fingerprint})}>Review and enable policy…</button><button disabled={busy||!!connectionError} onClick={()=>changeDraftPolicy('pause',{name:peer.name,pin:peer.fingerprint})}>Review and pause policy…</button></div><button disabled={busy||!!connectionError} onClick={()=>{if(!window.confirm('Offer selected text you copy from the Clipboard draft to '+peer.name+'?\nFingerprint: '+peer.fingerprint+'\nNo system clipboard monitoring.'))return;void act(async()=>{const id=await bridge().StartDraftClipboardForwarding(peer.name,peer.fingerprint);setCompose('clipboard');setForward({name:peer.name,pin:peer.fingerprint,id});})}}>Start draft copy offers</button> <button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{const id=await bridge().StartDraftClipboardDelivery(peer.name,peer.fingerprint);if(!id){setAnnouncement('Draft delivery not started.');return;}setCompose('clipboard');setForward({name:peer.name,pin:peer.fingerprint,id,deliver:true});})}>Review and start app-inbox delivery…</button><p className="muted">App-inbox delivery is a separate choice. The receiving device must explicitly enable its text inbox for this sender.</p></details>}
    </section>}
    <section className="activity page" aria-labelledby={panel==='queue'?'activity':'inbox'} hidden={screen!=='activity'&&screen!=='inbox'}><div className="page-heading"><div><h2 id={panel==='queue'?'activity':'inbox'} tabIndex={-1} ref={screen==='activity'||screen==='inbox'?activeHeading:undefined}>{panel==='queue'?'Activity':'Inbox'}</h2><p className="muted">{panel==='queue'?'Track pending and completed transfers.':'Received files and messages.'}</p></div></div>
    {panel==='inbox'&&<div className="composer-recipient"><span><small>Forward to</small><strong>{peer?.name||'No device selected'}</strong></span><button onClick={()=>{setForwardChoosing(true);setPaletteOpen(true)}}>Choose device</button></div>}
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
      {panel==="inbox"&&e.path&&<div className="actions">
        <button disabled={busy} onClick={()=>void act(async()=>{if(await bridge().SaveInbox(e.path!))setAnnouncement("File saved.")})}>Save as</button>
        <button disabled={busy} onClick={()=>void act(async()=>{await bridge().RevealInbox(e.path!);setAnnouncement("Revealed received item in the file manager.")})}>Reveal in folder</button>
        {["text","clipboard","url"].includes(e.kind||"")&&<><button disabled={busy} aria-expanded={preview?.path===e.path} onClick={()=>{if(preview?.path===e.path)setPreview(undefined);else void act(async()=>{setPreview({path:e.path!,text:await bridge().InboxText(e.path!)})})}}>{preview?.path===e.path?'Hide text':'Preview text'}</button><button disabled={busy} onClick={()=>void act(async()=>{await bridge().CopyText(await bridge().InboxText(e.path!));setAnnouncement('Text copied.')})}>Copy</button></>}
      </div>}
      {panel==='inbox'&&/^[a-f0-9]{64}-[a-f0-9]{64}-(0|[1-9][0-9]{0,3})$/.test(e.transfer_key||'')&&/^[a-f0-9]{64}$/.test(e.digest||'')&&
       <button type="button" disabled={busy||!!connectionError} onClick={()=>void act(async()=>{
        if(await bridge().DismissInboxItem(e.transfer_key!,e.digest!)){
         if(preview?.path===e.path)setPreview(undefined);
         setAnnouncement('Inbox record hidden. Stored bytes and the completed transfer receipt remain.');
        }else setAnnouncement('No inbox record was hidden.');
       })}>Hide inbox record</button>}
      {panel==='inbox'&&peer&&/^[a-f0-9]{64}-[a-f0-9]{64}-(0|[1-9][0-9]{0,3})$/.test(e.transfer_key||'')&&/^[a-f0-9]{64}$/.test(e.digest||'')&&
       /^inbox[\\/]/.test(e.path||'')&&['file','text','url','clipboard'].includes(e.kind||'')&&byteCount(e.size)&&e.size<=(e.kind==='file'?512*1024*1024:1024*1024)&&
       <button type="button" disabled={busy||!!connectionError} onClick={()=>void act(async()=>{
        const id=await bridge().ForwardInboxItem(e.transfer_key!,e.digest!,peer.name,peer.fingerprint);
        if(id){navigate('activity');setAnnouncement('Forward queued. Original remains; delivery is not yet confirmed.');}
        else setAnnouncement('No forward queued.');
       })}>Forward to {peer.name}</button>}
      {panel==="inbox"&&preview?.path===e.path&&preview&&<pre className="inbox-preview">{preview.text}</pre>}</li>)}</ul>:<p className="muted">{panel==='queue'?'No queued transfers.':'Nothing received yet.'}</p>}
    {panel==='inbox'&&<><IncomingApprovalPanel getAPI={bridge} offline={!!connectionError}/><FileRequestsPanel api={bridge} offline={!!connectionError}/><InboxArchivePanel api={bridge} offline={!!connectionError} onRestored={key=>{seenInbox.current?.add(key);navigate('inbox');void update()}}/></>}
    </section>
    <section className="device-settings page" aria-labelledby="device-controls" hidden={screen!=='device-controls'}>
     <div className="page-heading"><div><h2 id="device-controls" tabIndex={-1} ref={screen==='device-controls'?activeHeading:undefined}>Device settings</h2><p className="muted">{peer?peer.name:'Choose a trusted device'}</p></div><button onClick={()=>goScreen('devices')}>Choose device</button></div>
    {book&&Object.keys(book.groups).length>0&&<details className="permission-panel"><summary>Saved device groups</summary><ul>{Object.entries(book.groups).map(([group,names])=><li key={group}>{group}: {names.join(', ')}</li>)}</ul><p className="muted">Listing a group does not send anything.</p></details>}
    <FanoutPanel api={bridge} peers={peers} disabled={busy||!!connectionError} onQueued={()=>{setAnnouncement('Batch queued. Check the results below or open Activity.');void update()}}/>
    {peer&&book&&<button disabled={busy||!!connectionError} onClick={()=>void act(async()=>{await bridge().SetFavorite(peer.name,peer.fingerprint,!favorites.includes(peer.name));setAnnouncement('Favorite updated.');})}>{favorites.includes(peer.name)?'Remove favorite':'Add favorite'}</button>}
    {peer&&<details className="permission-panel"><summary>Receive permissions</summary><p className="muted">Choose what {peer.name} can send to this device. This does not change what you can send to them.</p><fieldset disabled={busy||!!connectionError}><legend className="sr">Allow incoming content</legend>{(['files','text','clipboard'] as const).map(key=><label key={key}><input type="checkbox" checked={permissions[key]} onChange={e=>setPermission(key,e.target.checked)}/>{key==='files'?'Files and folders':key==='text'?'Text and URLs':'Clipboard'}</label>)}</fieldset></details>}
    {peer&&selectedGrant&&<div className="setting-row"><span><strong>Share Tailscale device suggestions with this device</strong><small>Help {peer.name} find Tailscale devices. Shares suggested names and IPs for this session only, never trust.</small></span><button disabled={busy||!!connectionError} onClick={()=>changeSuggestionGrant({name:peer.name,pin:peer.fingerprint},!selectedGrant.enabled)}>{selectedGrant.enabled?'Stop sharing':'Allow sharing'}</button></div>}
    {peer&&<button className="danger" disabled={busy||!!connectionError} onClick={()=>{if(window.confirm('Remove trust for '+peer.name+'?'))void act(async()=>{await bridge().Revoke(peer.name,peer.fingerprint);setSelected('');setAnnouncement('Device trust removed.')})}}>Remove trust</button>}
    {data?.status.fingerprint&&<details><summary>This device’s identity</summary><small>{data.status.address}</small><code>{data.status.fingerprint}</code><button onClick={()=>void act(async()=>{await bridge().CopyText(data.status.fingerprint);setAnnouncement('Fingerprint copied.')})}>Copy fingerprint</button></details>}
    </section>
    <section className="settings page" aria-labelledby="settings" hidden={screen!=='settings'}>
     <div className="page-heading"><h2 id="settings" tabIndex={-1} ref={screen==='settings'?activeHeading:undefined}>Settings</h2></div>
     <section className="settings-network" aria-label="Connection settings"><h3>Connection</h3>{screen==='settings'&&networkSettings}</section>
     <div className="setting-row"><span><strong>Appearance</strong><small>Choose a theme</small></span><label className="appearance"><span className="sr">Appearance</span><select value={theme} onChange={e=>setTheme(e.target.value as Theme)}><option value="system">System</option><option value="light">Light</option><option value="dark">Dark</option></select></label></div>
     <div className="setting-row"><span><strong>Devices and permissions</strong><small>Manage saved trust and sharing</small></span><button onClick={()=>goScreen('device-controls')}>Manage</button></div>
     <SyncPanel/>
     <ReceivingPanel/>
     <IncomingPeerPolicyPanel getAPI={bridge} offline={!!connectionError}/>
     <DiagnosticsPanel/>
     <NativePanel notifyEnabled={notifications} onNotifyChange={changeNotifications} nativeMessage={nativeMessage}/>
    </section>
  </main>
  </div>
  {paletteOpen&&<QuickPalette peers={peers} favorites={favorites} recents={recents} drafts={paths.length}
   onSelect={p=>{if(forwardChoosing){choosePeer(p);setForwardChoosing(false)}else chooseDestination(p);setPaletteOpen(false);setAnnouncement('Destination set to '+p.name+'.');}}
   onClose={()=>{setPaletteOpen(false);setForwardChoosing(false)}}/>}
 </div>;
}
createRoot(document.getElementById('app')!).render(<App/>);
