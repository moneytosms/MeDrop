import {useEffect,useRef,useState} from 'react';

type ArchivedReceipt={transfer_key:string,digest:string,name:string,kind:string,sender:string,size_bytes:string,received:string};
export type ArchiveAPI={ArchivedInboxReceipts():Promise<ArchivedReceipt[]>;RestoreInboxReceipt(key:string,digest:string):Promise<boolean>};

export function InboxArchivePanel({api,offline,onRestored}:{api:()=>ArchiveAPI,offline:boolean,onRestored:(key:string)=>void}){
 const [rows,setRows]=useState<ArchivedReceipt[]>();
 const [open,setOpen]=useState(false);
 const [busy,setBusy]=useState(false);
 const [message,setMessage]=useState('');
 const [error,setError]=useState('');
 const generation=useRef(0);
 const flight=useRef(false);
 const live=useRef(false);
 const connected=useRef(!offline);
 connected.current=!offline;
 useEffect(()=>{if(offline){generation.current++;setRows(undefined);setError('Archived inbox unavailable while disconnected.');}},[offline]);
 async function load(){
  if(!live.current||!connected.current||flight.current)return;
  const id=++generation.current;
  setBusy(true);flight.current=true;setError('');setRows(undefined);
  try{
   const items=await api().ArchivedInboxReceipts();
   if(generation.current===id&&live.current&&connected.current)setRows(items);
  }catch{
   if(generation.current===id&&live.current)setError('Archived inbox unavailable. Reload using the matching daemon.');
  }finally{flight.current=false;setBusy(false)}
 }
 async function restore(record:ArchivedReceipt){
  if(!live.current||!connected.current||flight.current||!rows?.some(r=>r.transfer_key===record.transfer_key&&r.digest===record.digest))return;
  flight.current=true;setBusy(true);setError('');setMessage('');
  const id=++generation.current;
  try{
   const restored=await api().RestoreInboxReceipt(record.transfer_key,record.digest);
   if(restored)onRestored(record.transfer_key);
   if(generation.current!==id||!live.current)return;
   if(restored){
    setMessage('Receipt visibility restored. No saved file was changed or verified.');
    setRows(old=>old?.filter(r=>r.transfer_key!==record.transfer_key));
   }else setMessage('Restoration cancelled. Receipt remains archived.');
  }catch{
   if(generation.current===id&&live.current){setRows(undefined);setError('Restoration not confirmed. Reload archived receipts before trying again.');}
  }finally{flight.current=false;setBusy(false)}
 }
 return <details className="permission-panel" onToggle={e=>{
  const next=e.currentTarget.open;
  live.current=next;setOpen(next);
  if(next){setMessage('');void load()}else{generation.current++;setRows(undefined);setError('');setMessage('')}
 }}>
  <summary>Archived inbox receipts</summary>
  {open&&<>
   <p className="muted">Hidden inbox records only. Restoring a receipt does not move, delete, read, verify or recreate its saved file.</p>
   <button disabled={offline||busy} onClick={()=>void load()}>Reload archived receipts</button>
   {busy&&<p role="status">Working…</p>}
   {error&&<p role="alert">{error}</p>}
   {message&&<p role="status">{message}</p>}
   {rows?.length===0&&<p className="muted">No archived receipts.</p>}
   {!!rows?.length&&<ul className="transfer">{rows.map(r=><li key={r.transfer_key} style={{overflowWrap:'anywhere'}}>
    <strong>{r.name}</strong><small>Sender: {r.sender} · {r.kind} · {r.size_bytes} bytes</small><small>Received: {r.received}</small>
    <details><summary>Exact receipt identity</summary><small>Transfer key: <code>{r.transfer_key}</code></small><small>SHA-256: <code>{r.digest}</code></small></details>
    <button disabled={offline||busy} onClick={()=>void restore(r)}>Review and restore receipt</button>
   </li>)}</ul>}
  </>}
 </details>;
}
