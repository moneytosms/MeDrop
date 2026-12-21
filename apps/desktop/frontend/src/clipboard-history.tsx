import {useEffect,useRef,useState} from 'react';

type HistoryEntry = {peer:string,format:string,size:number,received:string,preview?:string,removal_key?:string};
export type ClipboardHistoryView = {enabled:boolean,entries:HistoryEntry[]};
export type ClipboardHistoryClear = {cleared:boolean,deleted:number};
export type ClipboardHistoryRemoval = {removed:boolean};

export function ClipboardHistoryPanel({load,clearSaved,removeEntry,offline}:{load:()=>Promise<ClipboardHistoryView>,clearSaved:()=>Promise<ClipboardHistoryClear>,removeEntry:(key:string)=>Promise<ClipboardHistoryRemoval>,offline:boolean}) {
 const [open,setOpen]=useState(false);
 const [working,setWorking]=useState(false);
 const [failed,setFailed]=useState(false);
 const [data,setData]=useState<ClipboardHistoryView>();
 const [revealed,setRevealed]=useState<number>();
 const [deleting,setDeleting]=useState(false);
 const [clearState,setClearState]=useState<'cleared'|'empty'|'unknown'|'removed'|'removal-unknown'>();
 const version=useRef(0);
 const active=useRef(false);
 const occupied=useRef(false);
 const clearing=useRef(false);
 useEffect(()=>()=>{version.current++;active.current=false;},[]);
 function clear(){
  version.current++;
  occupied.current=false;
  setData(undefined);setRevealed(undefined);setFailed(false);setWorking(false);setClearState(undefined);
 }
 async function inspect(){
  if(offline||!active.current||occupied.current||clearing.current)return;
  clear();
  const attempt=version.current;
  occupied.current=true;setWorking(true);
  try{
   const value=await load();
   if(version.current===attempt&&active.current)setData(value);
  }catch{
   if(version.current===attempt&&active.current)setFailed(true);
  }finally{
   if(version.current===attempt){occupied.current=false;setWorking(false);}
  }
 }
 async function erase(){
  if(offline||!active.current||occupied.current||clearing.current||!data?.enabled||!data.entries.length)return;
  const attempt=++version.current;
  clearing.current=true;setDeleting(true);setRevealed(undefined);setClearState(undefined);
  try{
   const result=await clearSaved();
   if(result.cleared&&version.current===attempt&&active.current){
    setData(undefined);
    setClearState(result.deleted===0?'empty':'cleared');
   }
  }catch{
   if(version.current===attempt&&active.current){
    setData(undefined);
    setClearState('unknown');
   }
  }finally{
   clearing.current=false;setDeleting(false);
  }
 }
 async function eraseEntry(key:string){
  if(offline||!active.current||occupied.current||clearing.current||!data?.enabled||
     !data.entries.some(entry=>entry.removal_key===key))return;
  const attempt=++version.current;
  clearing.current=true;setDeleting(true);setRevealed(undefined);setClearState(undefined);
  try{
   const result=await removeEntry(key);
   if(result.removed&&version.current===attempt&&active.current){
    setData(current=>current&&{...current,entries:current.entries.filter(entry=>entry.removal_key!==key)});
    setClearState('removed');
   }
  }catch{
   if(version.current===attempt&&active.current){
    setData(undefined);
    setClearState('removal-unknown');
   }
  }finally{
   clearing.current=false;setDeleting(false);
  }
 }
 return <details className="permission-panel" open={open}>
  <summary onClick={event=>{
   event.preventDefault();
   active.current=!active.current;
   setOpen(active.current);
   if(!active.current)clear();
  }}>Saved clipboard history</summary>
  {open&&<>
   <p className="muted">History is off by default. Saved excerpts can contain private text. This view doesn’t read your current clipboard.</p>
   <button type="button" disabled={offline||working||deleting} onClick={()=>void inspect()}>{data||failed?'Reload saved history':'Load saved history'}</button>
   {data?.enabled&&data.entries.length>0&&<button type="button" disabled={offline||working||deleting} onClick={()=>void erase()}>Clear saved history…</button>}
   {clearState==='cleared'&&<p role="status">Saved clipboard history cleared.</p>}
   {clearState==='empty'&&<p role="status">There was no saved clipboard history to clear.</p>}
   {clearState==='unknown'&&<p role="alert">Could not confirm the saved clipboard history was cleared. Reload to check.</p>}
   {clearState==='removed'&&<p role="status">Saved clipboard entry removed.</p>}
   {clearState==='removal-unknown'&&<p role="alert">Could not confirm the saved clipboard entry was removed. Reload to check.</p>}
   {working&&<p role="status">Loading saved history…</p>}
   {failed&&<p role="alert">Saved clipboard history is unavailable.</p>}
   {data&&!data.enabled&&<p role="status">Clipboard history is off.</p>}
   {data?.enabled&&(data.entries.length===0?<p role="status">No saved clipboard entries.</p>:
    <ul className="transfer">{data.entries.map((entry,i)=><li key={entry.removal_key??i}>
     <div><strong>{entry.peer||'Paired device'}</strong><small>{entry.format.toUpperCase()} · {entry.size.toLocaleString()} bytes · {new Date(entry.received).toLocaleString()}</small></div>
     {entry.preview&&entry.format!=='png'&&<button type="button" disabled={deleting} aria-expanded={revealed===i} onClick={()=>setRevealed(revealed===i?undefined:i)}>
      {revealed===i?'Hide saved excerpt':'Reveal saved excerpt'}
     </button>}
     {entry.removal_key&&<button type="button" disabled={offline||working||deleting} onClick={()=>void eraseEntry(entry.removal_key!)}>Remove saved entry…</button>}
     {revealed===i&&entry.preview&&entry.format!=='png'&&<pre className="inbox-preview">{entry.preview}</pre>}
    </li>)}</ul>)}
  </>}
 </details>;
}
