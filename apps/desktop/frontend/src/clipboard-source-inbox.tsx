import {useEffect,useRef,useState} from 'react';

type SourceItem={generation:string,received:string,expires:string,format:'text',size:number,digest:string};
type SourceView={enabled:boolean,peer?:string,fingerprint?:string,format?:'text',runtime:'volatile_application_inbox',current?:SourceItem};
type SourceReceipt={state:'enabled'|'paused'|'cleared'|'cancelled',status:SourceView};
type SourcePreview=Pick<SourceItem,'generation'|'expires'|'format'|'size'|'digest'>&{state:'received',text:string};
export type SourceInboxAPI={
 SourceInboxStatus():Promise<SourceView>;
 EnableSourceInbox(peer:string,pin:string):Promise<SourceReceipt>;
 PauseSourceInbox(peer:string,pin:string):Promise<SourceReceipt>;
 ClearSourceInbox(peer:string,pin:string,generation:string):Promise<SourceReceipt>;
 ReadSourceInbox(peer:string,pin:string,generation:string):Promise<SourcePreview>;
 CopySourceInbox(peer:string,pin:string,generation:string,digest:string):Promise<void>;
};

type VisiblePreview=SourcePreview & {peer:string,pin:string};
function sameItem(v:SourceView|undefined,p:VisiblePreview){return !!v?.enabled&&v.peer===p.peer&&v.fingerprint===p.pin&&v.current?.generation===p.generation&&v.current.digest===p.digest&&v.current.expires===p.expires&&Date.parse(p.expires)>Date.now();}

// Poll only local metadata while this explicitly opened panel has an enabled
// receiver. Text is never fetched until Reveal, and Copy is a separate action.
export function SourceInboxPanel({api,selected,offline}:{api:()=>SourceInboxAPI,selected?:{name:string,pin:string},offline:boolean}){
 const [open,setOpen]=useState(false);
 const [data,setData]=useState<SourceView>();
 const [preview,setPreview]=useState<VisiblePreview>();
 const [working,setWorking]=useState(false);
 const [statusError,setStatusError]=useState('');
 const [actionError,setActionError]=useState('');
 const [notice,setNotice]=useState('');
 const active=useRef(false),version=useRef(0),writing=useRef(false),reading=useRef(false),poll=useRef(false);
 function apply(v:SourceView){setData(v);poll.current=v.enabled;setPreview(old=>old&&sameItem(v,old)?old:undefined);}
 async function refresh(){
  if(!active.current||offline||reading.current||writing.current)return;
  const attempt=++version.current;reading.current=true;
  try{const v=await api().SourceInboxStatus();if(active.current&&version.current===attempt){apply(v);setStatusError('');}}
  catch{if(active.current&&version.current===attempt){setData(undefined);setPreview(undefined);setStatusError('Application inbox status unavailable. Refresh to check again.');poll.current=false;}}
  finally{reading.current=false;}
 }
 useEffect(()=>{
  active.current=open&&!offline;version.current++;setData(undefined);setPreview(undefined);setStatusError('');setActionError('');setNotice('');poll.current=active.current;
  if(!active.current)return;
  void refresh();
  const timer=setInterval(()=>{if(poll.current)void refresh()},1700);
  return ()=>{active.current=false;version.current++;poll.current=false;clearInterval(timer);};
 },[open,offline,api]);
 useEffect(()=>{
  if(!preview)return;
  const gen=preview.generation;
  const timer=setTimeout(()=>setPreview(old=>old?.generation===gen?undefined:old),Math.max(0,Date.parse(preview.expires)-Date.now()));
  return ()=>clearTimeout(timer);
 },[preview]);
 async function run(operation:(attempt:number)=>Promise<void>){
  if(!active.current||offline||writing.current)return;
  const attempt=++version.current;writing.current=true;setWorking(true);setActionError('');setNotice('');
  try{await operation(attempt);}
  catch{if(active.current&&version.current===attempt){setPreview(undefined);setActionError('Application inbox action not confirmed. Refresh the exact item or sender.');}}
  finally{writing.current=false;setWorking(false);if(active.current){poll.current=true;void refresh();}}
 }
 const latest=data?.current;
 const visible=preview&&sameItem(data,preview)?preview:undefined;
 const enabled=data?.enabled===true;
 const change=(action:'enable'|'pause'|'clear')=>{
  const chosen=action==='enable'?selected:data?.peer&&data.fingerprint?{name:data.peer,pin:data.fingerprint}:undefined;
  if(!chosen||(action==='clear'&&!latest))return;
  const gen=latest?.generation;
  void run(async attempt=>{
   const b=api();const result=action==='enable'?await b.EnableSourceInbox(chosen.name,chosen.pin):action==='pause'?await b.PauseSourceInbox(chosen.name,chosen.pin):await b.ClearSourceInbox(chosen.name,chosen.pin,gen!);
   if(!active.current||version.current!==attempt)return;
   apply(result.status);
   if(result.state==='cancelled'){setNotice('Application inbox unchanged.');return;}
   if(result.state!==({enable:'enabled',pause:'paused',clear:'cleared'} as const)[action])throw new Error('Unexpected receipt');
   setNotice(result.state==='enabled'?'Application inbox enabled for '+chosen.name+'.':result.state==='paused'?'Application inbox paused; volatile text cleared.':'Exact volatile item cleared.');
  });
 };
 const reveal=()=>{
  if(!latest||!data?.peer||!data.fingerprint)return;
  const peer=data.peer,pin=data.fingerprint,gen=latest.generation;
  void run(async attempt=>{
   const v=await api().ReadSourceInbox(peer,pin,gen);
   if(!active.current||version.current!==attempt)return;
   if(v.state!=='received'||v.generation!==gen||v.digest!==latest.digest||v.format!=='text'||v.expires!==latest.expires||Date.parse(v.expires)<=Date.now())throw new Error('Stale item');
   setPreview({...v,peer,pin});
  });
 };
 const copy=()=>{
  if(!visible)return;
  const selectedPreview=visible;
  void run(async attempt=>{
   await api().CopySourceInbox(selectedPreview.peer,selectedPreview.pin,selectedPreview.generation,selectedPreview.digest);
   if(active.current&&version.current===attempt)setNotice('Reviewed app inbox text copied to the local clipboard.');
  });
 };
 return <details className="permission-panel" open={open}>
  <summary onClick={e=>{e.preventDefault();active.current=!open&&!offline;version.current++;setOpen(!open);if(open){setData(undefined);setPreview(undefined);setNotice('');setStatusError('');setActionError('');}}}>Application text inbox</summary>
  {open&&<div>
   <p className="muted">Receive application-authored text from one explicitly selected trusted sender into the latest in-memory item for up to 60 seconds. No OS clipboard monitoring or automatic copy. Off after daemon restart.</p>
   <button disabled={working||offline} onClick={()=>void refresh()}>Refresh app inbox</button>
   {data&&<>
    {enabled?<><p><strong>Receiving from {data.peer}</strong></p><code style={{overflowWrap:'anywhere'}}>{data.fingerprint}</code><div className="actions"><button disabled={working||offline} onClick={()=>change('pause')}>Review and pause app inbox…</button></div></>:<>
      <p className="muted">Application inbox is off.</p>
      {selected?<p>Selected sender: {selected.name}</p>:<p>Select a trusted sender above.</p>}
      <button disabled={working||offline||!selected} onClick={()=>change('enable')}>Review and enable text inbox…</button>
    </>}
    {enabled&&!latest&&<p className="muted">No current app inbox text.</p>}
    {enabled&&latest&&<div className="permission-panel"><p><strong>Latest text</strong> · {latest.size} bytes</p><p className="muted">Expires at {new Date(latest.expires).toLocaleTimeString()}. A new authorized item replaces this volatile item.</p>
     <div className="actions"><button disabled={working||offline} onClick={reveal}>Reveal app inbox text</button><button disabled={working||offline} onClick={()=>change('clear')}>Review and clear app inbox item…</button></div>
     {visible&&<><pre className="inbox-preview">{visible.text}</pre><div className="actions"><button disabled={working||offline} onClick={copy}>Copy reviewed app inbox text</button><button disabled={working} onClick={()=>setPreview(undefined)}>Dismiss app inbox preview</button></div></>}
    </div>}
   </>}
   {!data&&!statusError&&!offline&&<p className="muted">Loading local inbox metadata…</p>}
   {statusError&&<p role="alert" className="error">{statusError}</p>}
   {actionError&&<p role="alert" className="error">{actionError}</p>}
   {notice&&<p role="status" className="announcement">{notice}</p>}
  </div>}
 </details>;
}
