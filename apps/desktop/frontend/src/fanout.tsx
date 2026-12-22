import {useRef,useState} from 'react';

type FanoutPeer={name:string,fingerprint:string};
type FanoutReceipt={peer:string,state:'queued'|'unconfirmed'|'not_attempted',id?:string};
type FanoutResult={state:'queued'|'partial'|'source_changed'|'cancelled'|'stale',receipts:FanoutReceipt[]};
export type FanoutAPI={ShareOneToMany(kind:'file'|'folder',peers:FanoutPeer[]):Promise<FanoutResult>};
const key=(p:FanoutPeer)=>JSON.stringify([p.name,p.fingerprint]);
const limit=8;

export function FanoutPanel({api,peers,disabled,onQueued}:{api:()=>FanoutAPI,peers:FanoutPeer[],disabled:boolean,onQueued:()=>void}){
 const [selected,setSelected]=useState<FanoutPeer[]>([]);
 const [result,setResult]=useState<FanoutResult>();
 const [error,setError]=useState('');
 const [busy,setBusy]=useState(false);
 const flight=useRef(false);
 const live=new Set(peers.map(key));
 const stale=selected.some(p=>!live.has(key(p)));
 const toggle=(p:FanoutPeer,enabled:boolean)=>setSelected(old=>{
  if(!enabled)return old.filter(x=>key(x)!==key(p));
  if(old.length>=limit||old.some(x=>x.name===p.name||x.fingerprint===p.fingerprint))return old;
  return [...old,{name:p.name,fingerprint:p.fingerprint}];
 });
 async function share(kind:'file'|'folder'){
  if (flight.current||disabled||selected.length<2||stale||result||error)return;
  flight.current=true;setBusy(true);
  const reviewed=selected.map(p=>({...p}));
  try{
   const receipt=await api().ShareOneToMany(kind,reviewed);
   setResult(receipt);setSelected([]);
   if(receipt.receipts.some(r=>r.state==='queued'||r.state==='unconfirmed'))onQueued();
  }catch{
   setError('Sharing was not confirmed. Check the transfer queue before starting another batch.');
   setSelected([]);onQueued();
  }finally{flight.current=false;setBusy(false)}
 }
 return <details className="permission-panel">
  <summary>Share one file or folder with multiple devices</summary>
  <p className="muted">Select 2–8 exact trusted devices, then choose one local file or folder. Each gets a separate queued job. No saved group is selected automatically.</p>
  <fieldset disabled={disabled||busy||!!result||!!error}><legend>Choose recipients</legend>
   {peers.map(p=><label key={key(p)} style={{display:'block',overflowWrap:'anywhere'}}>
    <input type="checkbox" checked={selected.some(x=>key(x)===key(p))} disabled={!selected.some(x=>key(x)===key(p))&&(selected.length>=limit||selected.some(x=>x.name===p.name||x.fingerprint===p.fingerprint))} onChange={e=>toggle(p,e.target.checked)}/>{p.name}
    <small style={{display:'block'}}><code>{p.fingerprint}</code></small>
   </label>)}
   {peers.length<2&&<p className="muted">At least two paired devices are needed.</p>}
   <button type="button" disabled={!selected.length} onClick={()=>setSelected([])}>Clear multi-device selection</button>
  </fieldset>
  {stale&&<p role="alert">A selected device changed. Clear your selection and review the current identities; nothing will be sent automatically.</p>}
  <p role="status">{selected.length} selected</p>
  <div className="actions"><button disabled={disabled||busy||!!result||!!error||stale||selected.length<2} onClick={()=>void share('file')}>Choose one file for selected devices…</button>
  <button disabled={disabled||busy||!!result||!!error||stale||selected.length<2} onClick={()=>void share('folder')}>Choose one folder for selected devices…</button></div>
  {result&&<div aria-live="polite">
   <p>{result.state==='queued'?'All jobs queued; delivery not yet confirmed.':result.state==='cancelled'?'Sharing cancelled.':result.state==='stale'?'The recipient identities changed or are unavailable. No jobs were attempted.':result.state==='source_changed'?'The source changed. Stopped remaining jobs.':'Stopped before all jobs were confirmed. Check the transfer queue before starting another batch.'}</p>
   <ul>{result.receipts.map(r=><li key={r.peer}><strong>{r.peer}</strong>: {r.state==='queued'?'Queued (not delivered)':r.state==='unconfirmed'?'Unconfirmed; check queue':'Not attempted'}{r.id&&<small style={{display:'block',overflowWrap:'anywhere'}}>{r.id}</small>}</li>)}</ul>
  </div>}
  {error&&<p role="alert">{error}</p>}
  {(result||error)&&<button onClick={()=>{setResult(undefined);setError('')}}>Dismiss batch result</button>}
 </details>;
}
