import {useEffect,useRef,useState} from 'react';

type RequestState='pending'|'approved'|'declined';
export type IncomingRequest={
 id:string;peer:string;fingerprint:string;name:string;relative:string;kind:string;sha256:string;size_bytes:string;
 mtime:string;mode:string;conflict_policy:string;receiving_directory:string;preserve_times:boolean;preserve_permissions:boolean;
 state:RequestState;expires:string;
};
type PolicyMode='inherit'|'manual'|'automatic';
type PeerPolicy={peer:string,display_peer:string,fingerprint:string,mode:PolicyMode,require_approval:boolean};
type IncomingPolicy={revision:string,default_require_approval:boolean,peers:PeerPolicy[]};
export type IncomingAPI={
 IncomingRequests():Promise<IncomingRequest[]>;
 ReviewIncomingRequest(id:string,action:'approve'|'decline'):Promise<boolean>;
 IncomingPolicy():Promise<IncomingPolicy>;
 ReviewPeerIncomingPolicy(peer:string,pin:string,revision:string,expected:PolicyMode,mode:PolicyMode):Promise<boolean>;
};

export function IncomingApprovalPanel({getAPI,offline}:{getAPI:()=>IncomingAPI,offline:boolean}){
 const [open,setOpen]=useState(false),[requests,setRequests]=useState<IncomingRequest[]|null>(null);
 const [busy,setBusy]=useState(false),[error,setError]=useState(''),[notice,setNotice]=useState('');
 const generation=useRef(0),working=useRef(false);
 const load=async()=>{
  if(offline||working.current)return;
  const g=++generation.current;
  working.current=true;setBusy(true);setError('');
  try{
   const rows=await getAPI().IncomingRequests();
   if(g===generation.current)setRequests(rows);
  }catch{if(g===generation.current){setRequests(null);setError('Incoming requests unavailable. Use a matching daemon and reload.');}}
  finally{if(g===generation.current){working.current=false;setBusy(false);}}
 };
 useEffect(()=>{
  if(open&&!offline)void load();
  return()=>{generation.current++;working.current=false;setBusy(false);};
 },[open,offline]);
 const decision=async(id:string,action:'approve'|'decline')=>{
  if(offline||working.current||!/^[0-9a-f]{64}$/.test(id))return;
  const g=++generation.current;
  working.current=true;setBusy(true);setNotice('');setError('');
  try{
   const accepted=await getAPI().ReviewIncomingRequest(id,action);
   if(g!==generation.current)return;
   if(!accepted){setNotice('Decision cancelled. Nothing was changed.');return;}
   setNotice(action==='approve'?'Approved this exact item. Delivery is not yet confirmed.':'Declined this exact request.');
   // Never reuse a reviewed list after decision.
   setRequests(null);
  }catch{if(g===generation.current){setRequests(null);setError('Decision unconfirmed or request changed. Reload before retrying.');}}
  finally{if(g===generation.current){working.current=false;setBusy(false);}}
 };
 return <details className="permission-panel feature-panel" onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary>Incoming transfer requests</summary>
  <p className="muted">The default and per-device approval policies determine which permitted trusted incoming items are held for review. Approving one item does not grant trust or confirm delivery. Declining does not undo completed files.</p>
  <button type="button" onClick={()=>void load()} disabled={offline||busy}>Reload incoming requests</button>
  {error&&<p role="alert" className="error">{error}</p>}
  {notice&&<p role="status">{notice}</p>}
  {!requests?<p className="muted">{busy?'Loading or reviewing requests…':'No current request list. Reload to check.'}</p>:requests.length===0?<p className="muted">No incoming requests.</p>:
   <ul className="route-list">{requests.map(r=><li key={r.id}>
    <strong>{r.name} ({r.state})</strong>
    <dl className="facts">
     <dt>Sender</dt><dd>{r.peer}</dd>
     <dt>Full fingerprint</dt><dd><code>{r.fingerprint}</code></dd>
     <dt>Relative path</dt><dd>{r.relative}</dd>
     <dt>Kind / size</dt><dd>{r.kind} · {r.size_bytes} bytes</dd>
     <dt>SHA-256</dt><dd><code>{r.sha256}</code></dd>
     <dt>Receiving folder</dt><dd>{r.receiving_directory}</dd>
     <dt>Conflict policy</dt><dd>{r.conflict_policy}</dd>
     <dt>Preserve modification times</dt><dd>{r.preserve_times?'Yes':'No'} · {r.mtime}</dd>
     <dt>Preserve permissions</dt><dd>{r.preserve_permissions?'Yes':'No'} · {r.mode}</dd>
     <dt>Expires</dt><dd>{r.expires}</dd>
    </dl>
    {r.conflict_policy==='replace'&&r.state==='pending'&&<p className="muted">Replace policy permits overwriting an existing destination file if this exact request is approved.</p>}
    <div className="actions">
     {r.state==='pending'&&<button type="button" disabled={offline||busy||Date.now()>=Date.parse(r.expires)} onClick={()=>void decision(r.id,'approve')}>Review and approve</button>}
     {(r.state==='pending'||r.state==='approved')&&<button type="button" disabled={offline||busy||Date.now()>=Date.parse(r.expires)} onClick={()=>void decision(r.id,'decline')}>Review and decline</button>}
    </div>
   </li>)}</ul>}
 </details>;
}

export function IncomingPeerPolicyPanel({getAPI,offline}:{getAPI:()=>IncomingAPI,offline:boolean}){
 const [policy,setPolicy]=useState<IncomingPolicy|null>(null);
 const [drafts,setDrafts]=useState<Map<string,PolicyMode>>(new Map());
 const [busy,setBusy]=useState(false),[notice,setNotice]=useState(''),[error,setError]=useState('');
 const active=useRef(false);
 const load=async()=>{
  if(offline||active.current)return;
  active.current=true;setBusy(true);setError('');setNotice('');
  try{const value=await getAPI().IncomingPolicy();setPolicy(value);setDrafts(new Map());}
  catch{setPolicy(null);setError('Incoming approval policy unavailable. Use a matching daemon and reload.');}
  finally{active.current=false;setBusy(false);}
 };
 const apply=async(row:PeerPolicy,mode:PolicyMode)=>{
  if(offline||active.current||!policy||mode===row.mode)return;
  active.current=true;setBusy(true);setError('');setNotice('');
  try{
   const accepted=await getAPI().ReviewPeerIncomingPolicy(row.peer,row.fingerprint,policy.revision,row.mode,mode);
   if(!accepted){setNotice('Policy change cancelled. Nothing was saved.');return;}
   setPolicy(null);setDrafts(new Map());setNotice('Exact incoming approval policy saved. Reload to review current policies.');
  }catch{setPolicy(null);setError('Incoming policy changed or was not confirmed. Reload before retrying.');}
  finally{active.current=false;setBusy(false);}
 };
 return <details className="permission-panel feature-panel">
  <summary>Per-device incoming approval policies</summary>
  <p className="muted">Inherit follows the receiving default. Manual holds permitted trusted items for approval; Automatic permits them without a separate review. Trust and content permissions are unchanged.</p>
  <button type="button" disabled={busy||offline} onClick={()=>void load()}>Load per-device approval policies</button>
  {notice&&<p role="status">{notice}</p>}
  {error&&<p role="alert" className="error">{error}</p>}
  {policy&&<><p>Default: {policy.default_require_approval?'Manual approval':'Automatic acceptance'}</p>
   {policy.peers.length===0?<p>No trusted devices.</p>:<ul className="route-list">{policy.peers.map(row=>{
    const key=row.peer+'|'+row.fingerprint;
    const chosen=drafts.get(key)??row.mode;
    return <li key={key}><strong>{row.display_peer||row.peer}</strong><small>Full fingerprint: <code>{row.fingerprint}</code></small>
     <p>Current: {row.mode} · {row.require_approval?'Manual approval':'Automatic acceptance'}</p>
     <label>Approval mode for {row.display_peer||row.peer}<select value={chosen} disabled={busy||offline} onChange={e=>{
      const mode=e.target.value as PolicyMode;setDrafts(old=>new Map(old).set(key,mode));
     }}><option value="inherit">Inherit default</option><option value="manual">Manual approval</option><option value="automatic">Automatic acceptance</option></select></label>
     <button type="button" disabled={busy||offline||chosen===row.mode} onClick={()=>void apply(row,chosen)}>Review policy change</button>
    </li>;
   })}</ul>}
  </>}
 </details>;
}
