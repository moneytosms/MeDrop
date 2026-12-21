import {useEffect,useRef,useState} from 'react';

export type FileRequest = {id:string,peer:string,expires:string,file_ref:{name:string,size_bytes:number}};
type Approval = {queued:boolean,transfer_id?:string};
export type FileRequestAPI = {
 ClipboardFileRequests():Promise<FileRequest[]>;
 ApproveClipboardFileRequest(noticeID:string):Promise<Approval>;
};

export function FileRequestsPanel({api,offline}:{api:()=>FileRequestAPI,offline:boolean}) {
 const [open,setOpen]=useState(false);
 const [rows,setRows]=useState<FileRequest[]>();
 const [busy,setBusy]=useState(false);
 const [status,setStatus]=useState('');
 const [error,setError]=useState('');
 const live=useRef(false), running=useRef(false), revision=useRef(0);
 useEffect(()=>()=>{live.current=false;revision.current++;},[]);
 function toggle(e:React.MouseEvent){
  e.preventDefault();
  live.current=!live.current;
  setOpen(live.current);
  revision.current++;
  setRows(undefined);setStatus('');setError('');
  setBusy(running.current);
 }
 async function run(task:(attempt:number)=>Promise<void>, message:string){
  if(offline||!live.current||running.current)return;
  const attempt=++revision.current;
  running.current=true;setBusy(true);setStatus('');setError('');
  try{await task(attempt);}
  catch{if(live.current&&revision.current===attempt)setError(message);}
  finally{running.current=false;if(live.current)setBusy(false);}
 }
 function load(){
  setRows(undefined);
  void run(async attempt=>{
   const values=await api().ClipboardFileRequests();
   if(live.current&&revision.current===attempt)setRows(values);
  },'File requests are unavailable.');
 }
 function approve(row:FileRequest){
  if(Date.now()>=Date.parse(row.expires)){setError('This file request expired. Reload requests.');return;}
  void run(async attempt=>{
   const reply=await api().ApproveClipboardFileRequest(row.id);
   if(!live.current||revision.current!==attempt)return;
   if(reply.queued){
    setRows(current=>current?.filter(v=>v.id!==row.id));
    setStatus('Queued for sending. Not yet delivered.');
   }else setStatus('No file was queued.');
  },'Could not confirm queuing. Check the queue before retrying.');
 }
 return <details className="permission-panel" open={open}>
  <summary onClick={toggle}>Clipboard file requests</summary>
  {open&&<>
   <p className="muted">A request doesn’t send a file. Choose the matching local file and confirm to queue it.</p>
   <button type="button" disabled={offline||busy} onClick={load}>{rows?'Reload file requests':'Load file requests'}</button>
   {status&&<p role="status">{status}</p>}
   {error&&<p role="alert">{error}</p>}
   {rows?.length===0&&<p>No pending file requests.</p>}
   {rows&&rows.length>0&&<ul className="transfer">{rows.map(row=><li key={row.id}>
    <div><strong>{row.file_ref.name}</strong><small>{row.peer} · {row.file_ref.size_bytes.toLocaleString()} bytes</small></div>
    <button type="button" disabled={offline||busy} onClick={()=>approve(row)}>Choose and review file</button>
   </li>)}</ul>}
  </>}
 </details>;
}
