import {useEffect,useRef,useState} from 'react';

export type PNGReview={key:string,width:number,height:number,size:number,expires:string};
export type PNGReviewAPI={
 ReviewClipboardPNG(peer:string,pin:string):Promise<PNGReview>;
 SaveReviewedClipboardPNG(key:string):Promise<boolean>;
 DiscardClipboardPNGReview(key:string):Promise<void>;
};

export function ClipboardPNGReviewPanel({api,peer,pin,busy}:{api:()=>PNGReviewAPI,peer:string,pin:string,busy:boolean}) {
 const [open,setOpen]=useState(false);
 return <details onToggle={e=>setOpen(e.currentTarget.open)} className="permission-panel">
  <summary>Review offered PNG before saving</summary>
  {open&&<PNGReviewView api={api} peer={peer} pin={pin} busy={busy}/>}
 </details>;
}

function PNGReviewView({api,peer,pin,busy}:{api:()=>PNGReviewAPI,peer:string,pin:string,busy:boolean}) {
 const [review,setReview]=useState<PNGReview>();
 const [working,setWorking]=useState(false);
 const [notice,setNotice]=useState('');
 const alive=useRef(false);
 const held=useRef('');
 const occupied=useRef(false);
 const discard=(key:string)=>{if(key)void Promise.resolve().then(()=>api().DiscardClipboardPNGReview(key)).catch(()=>{});};
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;discard(held.current);held.current='';};},[]);
 useEffect(()=>{
  if(!review)return;
  const timeout=window.setTimeout(()=>{
   if(held.current===review.key){discard(review.key);held.current='';setReview(undefined);setNotice('Review expired. No export file was saved by the review.');}
  },Math.max(0,Date.parse(review.expires)-Date.now()));
  return()=>window.clearTimeout(timeout);
 },[review]);
 async function inspect(){
  if(busy||occupied.current||held.current)return;
  occupied.current=true;setWorking(true);setNotice('');
  try{
   const result=await api().ReviewClipboardPNG(peer,pin);
   if(!alive.current){discard(result.key);return;}
   held.current=result.key;setReview(result);
  }catch{if(alive.current)setNotice('PNG review unavailable. No export file was saved; the offer may have been consumed.');}
  finally{occupied.current=false;if(alive.current)setWorking(false);}
 }
 async function save(){
  if(busy||occupied.current||!review||held.current!==review.key)return;
  occupied.current=true;setWorking(true);setNotice('');
  try{
   const saved=await api().SaveReviewedClipboardPNG(review.key);
   if(alive.current)setNotice(saved?'Verified PNG saved.':'Save canceled. No export file was saved.');
  }catch{if(alive.current)setNotice('Could not confirm the PNG was saved. Check the chosen folder before trying again.');}
  finally{
   discard(review.key);held.current='';occupied.current=false;
   if(alive.current){setWorking(false);setReview(undefined);}
  }
 }
 return <>
  <p>Pulling consumes the one-time offer from the selected device, even if you cancel afterward. This shows verified size and dimensions, not the image. Review does not export a file. Normal clipboard history settings still apply.</p>
  {!review&&<button disabled={busy||working} onClick={()=>void inspect()}>Pull and review offered PNG</button>}
  {review&&<>
   <p role="status">Verified PNG: {review.width} × {review.height} px, {review.size} bytes. No export file has been saved.</p>
   <button disabled={busy||working} onClick={()=>void save()}>Save verified PNG…</button>
   <button disabled={working} onClick={()=>{discard(review.key);held.current='';setReview(undefined);setNotice('Review discarded. No export file was saved.');}}>Discard PNG review</button>
  </>}
  {notice&&<p role="status">{notice}</p>}
 </>;
}
