import {useEffect, useRef, useState} from 'react';
import {PairCamera} from './pair-camera';
import {NativePairCamera,type NativePairingCameraAPI} from './native-pair-camera';
import type {PairingPixels} from './qr-image';

export type PrivatePeer={name:string,address:string,fingerprint:string};
type Offer={id:string,code:string,offer_card:string,expires_at:string,qr_png?:string};
type Status={status:string,peer?:PrivatePeer,expires_at?:string};
export type PrivatePairAPI=NativePairingCameraAPI & {
 StartPrivatePairing(allow:boolean):Promise<Offer>;
 RedeemPrivatePairing(raw:string,allow:boolean):Promise<Status>;
 PrivatePairingStatus(id:string):Promise<Status>;
 CancelPrivatePairing(id:string):Promise<void>;
 CopyText(text:string):Promise<void>;
 ChoosePairingPNG():Promise<PairingPixels|null>;
};
type LiveOffer={id:string,api:PrivatePairAPI};

export function isPrivateDraft(raw:string){
 if(new TextEncoder().encode(raw).length>1024)return false;
 try{
  const url=new URL(raw),keys=['v','name','addr','sha256','code','exp','claim_addr'];
  return url.protocol==='deviceshare:'&&url.host==='pair'&&!url.pathname&&!url.username&&!url.password&&!url.hash
    &&url.searchParams.size===keys.length&&keys.every(key=>url.searchParams.getAll(key).length===1)&&url.searchParams.get('v')==='3';
 }catch{return false;}
}

function cancelQuietly(lease?:LiveOffer){
 if(lease)void lease.api.CancelPrivatePairing(lease.id).catch(()=>{});
}

function isLegacyDraft(raw:string){
 try {const u=new URL(raw);return raw.length<=1024&&u.protocol==='deviceshare:'&&u.host==='pair'&&(u.searchParams.get('v')==='1'||u.searchParams.get('v')==='2')}catch{return false}
}
export function PrivatePair({getAPI,disabled,localPin,onReview,onLegacyCard,initialCard='',cameraOpen,nativeAvailable,nativeCamera,onCameraChange}:{getAPI:()=>PrivatePairAPI,disabled:boolean,localPin:string,onReview:(p:PrivatePeer)=>void,onLegacyCard:(raw:string)=>void,initialCard?:string,cameraOpen:boolean,nativeAvailable:boolean,nativeCamera:boolean,onCameraChange:(open:boolean,native?:boolean)=>void}){
 const [offer,setOffer]=useState<Offer>(),[peer,setPeer]=useState<PrivatePeer>(),[card,setCard]=useState(initialCard),[busy,setBusy]=useState(false),[notice,setNotice]=useState('');
 const [more,setMore]=useState(false);
 const generation=useRef(0), live=useRef<LiveOffer|undefined>(undefined);
 useEffect(()=>()=>{generation.current++;const lease=live.current;live.current=undefined;cancelQuietly(lease);},[]);
 const clear=(message:string, reportFailure=false)=>{
  const g=++generation.current,lease=live.current;live.current=undefined;
  onCameraChange(false);setOffer(undefined);setPeer(undefined);setCard('');setBusy(false);setNotice(message);
  if(lease)void lease.api.CancelPrivatePairing(lease.id).catch(()=>{
   if(reportFailure&&g===generation.current)setNotice('Could not confirm cancellation. The offer is still bounded by its expiry.');
  });
 };
 useEffect(()=>{
  if(!offer)return;
  const expires=Date.parse(offer.expires_at), g=generation.current, lease=live.current;
  if(!lease||!Number.isFinite(expires))return;
  let stopped=false,timer:ReturnType<typeof setTimeout>|undefined;
  const active=()=>!stopped&&g===generation.current;
  const expiry=setTimeout(()=>{if(active())clear('Private offer expired.');},Math.max(0,expires-Date.now()));
  const poll=async()=>{
   try{
    const result=await lease.api.PrivatePairingStatus(lease.id);
    if(!active())return;
    if(result.status==='waiting'){timer=setTimeout(()=>void poll(),750);return;}
    if(result.status==='verify_fingerprints_on_both_devices'&&result.peer){setPeer(result.peer);setOffer(current=>current&&{...current,code:'',offer_card:'',qr_png:undefined});return;}
    clear('Private offer is no longer available.');
   }catch{if(active())clear('Private offer status could not be confirmed.');}
  };
  if(offer.code)timer=setTimeout(()=>void poll(),400);
  return()=>{stopped=true;if(timer!==undefined)clearTimeout(timer);clearTimeout(expiry);};
 },[offer]);
 const start=async()=>{
  const g=++generation.current;setBusy(true);setNotice('');setCard('');
  try{
   const api=getAPI(),result=await api.StartPrivatePairing(true);
   if(g!==generation.current){cancelQuietly({id:result.id,api});return;}
   live.current={id:result.id,api};setOffer(result);
  }catch{if(g===generation.current)setNotice('Could not start the temporary listener. Check the daemon’s private address.');}
  finally{if(g===generation.current)setBusy(false);}
 };
 const importPNG=async(file?:File)=>{
  const g=++generation.current;setBusy(true);if(file)setCard('');setNotice('');
  try{
   const {readPairingPNG,readPairingPixels}=await import('./qr-image');
   let value:string;
   if(file)value=await readPairingPNG(file);
   else {
    const pixels=await getAPI().ChoosePairingPNG();
    if(g!==generation.current||!pixels)return;
    setCard('');
    value=readPairingPixels(pixels);
   }
   const raw=value.trim();
   if(g!==generation.current)return;
   if(!isPrivateDraft(raw)){if(isLegacyDraft(raw)){onLegacyCard(raw);return;}setNotice('Choose a MeDrop pairing QR.');return;}
   setCard(raw);setNotice('Private card loaded. Review it and choose Connect.');
  }catch{if(g===generation.current){setCard('');setNotice('Could not read a private pairing card. Paste the text instead.');}}
  finally{if(g===generation.current)setBusy(false);}
 };
 const scanned=(raw:string)=>{
  onCameraChange(false);
  if(!isPrivateDraft(raw)){if(isLegacyDraft(raw)){onLegacyCard(raw);return;}setCard('');setNotice('This is not a MeDrop pairing QR. Use an image or paste its text.');return;}
  setCard(raw);setNotice('Private card loaded. Review it and choose Connect.');
 };
 const connect=async()=>{
  const raw=card.trim();if(isLegacyDraft(raw)){onLegacyCard(raw);return;}if(!isPrivateDraft(raw)){setNotice('Choose a valid MeDrop pairing card.');return;}
  const g=++generation.current;setCard('');setBusy(true);setNotice('');
  try{
   const result=await getAPI().RedeemPrivatePairing(raw,true);
   if(g!==generation.current)return;
   if(result.status!=='verify_fingerprints_on_both_devices'||!result.peer){setNotice('Private pairing claim unavailable.');return;}
   setPeer(result.peer);
  }catch{if(g===generation.current)setNotice('Private pairing claim unavailable.');}
  finally{if(g===generation.current)setBusy(false);}
 };
 const copy=async(text:string)=>{
  if(!text||!offer||Date.now()>=Date.parse(offer.expires_at))return;
  const g=generation.current;
  try{await getAPI().CopyText(text);if(g===generation.current)setNotice('Copied. Share only with the intended device.');}
  catch{if(g===generation.current)setNotice('Could not copy.');}
 };
 const draft=isPrivateDraft(card.trim())?new URL(card.trim()):undefined;
 return <section className="permission-panel primary-pair" aria-label="Private pairing">
  {!offer&&!peer&&<>
   <div className="pair-choice">
    <h3>Show my QR</h3><p>Opens a temporary private pairing listener. Trust still requires both devices to confirm.</p>
    <button className="primary" type="button" disabled={disabled||busy||cameraOpen} onClick={()=>void start()}>Show my QR</button>
   </div>
   <div className="pair-choice">
    <h3>Scan the other device</h3>
    <div className="actions">
     <button type="button" disabled={!cameraOpen&&(disabled||busy)} onClick={()=>{onCameraChange(!cameraOpen);setNotice('');}}>{cameraOpen?'Close private camera':'Scan private QR with camera'}</button>
     <button type="button" disabled={disabled||busy||cameraOpen} onClick={()=>void importPNG()}>Choose private QR PNG (native picker)</button>
    </div>
    {cameraOpen&&!disabled&&(nativeCamera?<NativePairCamera getAPI={getAPI} onCard={scanned}/>:<PairCamera onCard={scanned}/>)}
    <button className="text-button" type="button" aria-expanded={more} onClick={()=>setMore(v=>!v)}>Paste card or more QR options</button>
    <div className="pair-paste" hidden={!more}>
     <label>Private pairing card<textarea value={card} maxLength={1024} spellCheck={false} autoComplete="off" disabled={busy||disabled||cameraOpen} onChange={e=>setCard(e.target.value)}/></label>
     <label>Load private QR PNG<input type="file" accept="image/png" disabled={busy||disabled||cameraOpen} onChange={e=>{
      const file=e.currentTarget.files?.[0];e.currentTarget.value='';if(file)void importPNG(file);
     }}/></label>
     {nativeAvailable&&!cameraOpen&&<button type="button" disabled={disabled||busy} onClick={()=>{onCameraChange(true,true);setNotice('');}}>Scan private QR with native camera</button>}
    </div>
    {draft&&<div className="saved-state"><strong>{draft.searchParams.get('name')}</strong><small>{draft.searchParams.get('addr')} · Unverified</small></div>}
    <button type="button" disabled={disabled||busy||cameraOpen||!card.trim()} onClick={()=>void connect()}>Connect using private card</button>
   </div>
  </>}
  {offer?.code&&<><p>Expires at <time dateTime={offer.expires_at}>{new Date(offer.expires_at).toLocaleTimeString()}</time></p><code>{offer.code}</code>
   {offer.qr_png&&/^[A-Za-z0-9+/=]{8,32768}$/.test(offer.qr_png)&&<img alt="Temporary private pairing QR" width={192} height={192} src={`data:image/png;base64,${offer.qr_png}`}/>}
   <button type="button" disabled={disabled} onClick={()=>void copy(offer.code)}>Copy code</button>
   <button type="button" disabled={disabled} onClick={()=>void copy(offer.offer_card)}>Copy private card</button></>}
  {peer&&<><h3>Verify both devices</h3><p>Compare both full fingerprints on a separate trusted channel, then save on each device.</p>
   <p>This device: <code style={{overflowWrap:'anywhere'}}>{localPin||'Unavailable'}</code></p>
   <p>{peer.name}: <code style={{overflowWrap:'anywhere'}}>{peer.fingerprint}</code></p>
   <button type="button" disabled={disabled||!/^([0-9a-f]{64})$/i.test(localPin)} onClick={()=>{if(offer&&Date.now()>=Date.parse(offer.expires_at)){clear('Private offer expired.');return;}onReview(peer);clear('Continue in the manual trust form below.');}}>Review in manual trust form</button></>}
  {(offer||peer||busy||cameraOpen)&&<button type="button" onClick={()=>clear('Private pairing closed.',true)}>Cancel private pairing</button>}
  {notice&&<p role="status">{notice}</p>}
 </section>;
}
