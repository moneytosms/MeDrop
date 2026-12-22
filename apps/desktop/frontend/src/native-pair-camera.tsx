import {useEffect,useEffectEvent,useState} from 'react';

export type NativePairingCameraAPI = {
 NativePairingCameraAvailable():Promise<boolean>;
 ReserveNativePairingCamera():Promise<string>;
 ScanNativePairingCamera(token:string):Promise<string>;
 CancelNativePairingCamera(token:string):Promise<void>;
};

export function NativePairCamera({getAPI,onCard}:{
 getAPI:()=>NativePairingCameraAPI;
 onCard:(raw:string)=>void;
}){
 const [status,setStatus]=useState('Preparing local camera…');
 const preview=useEffectEvent(onCard);
 useEffect(()=>{
  let active=true;
  let token='';
  let api:NativePairingCameraAPI|undefined;
  const stop=(message?:string)=>{
   if(!active)return;
   active=false;
   if(token&&api)void api.CancelNativePairingCamera(token).catch(()=>{});
   if(message)setStatus(message);
  };
  const hide=()=>{if(document.hidden)stop('Camera stopped when the window was hidden. Use a PNG or text.');};
  const leave=()=>stop();
  document.addEventListener('visibilitychange',hide);
  window.addEventListener('pagehide',leave);
  const timer=window.setTimeout(()=>stop('Camera timed out. Use a PNG or text.'),60_000);
  void (async()=>{
   try{
    api=getAPI();
    token=await api.ReserveNativePairingCamera();
    if(!active){
     if(token)await api.CancelNativePairingCamera(token);
     return;
    }
    if(!/^[0-9a-f]{32}$/.test(token))throw Error('Invalid reservation');
    setStatus('Confirm the native prompt, then point the local camera at the QR code.');
    const raw=await api.ScanNativePairingCamera(token);
    if(!active)return;
    if(!raw){stop('Camera cancelled. Use a PNG or text.');return;}
    if(!raw.startsWith('deviceshare://pair?')||new TextEncoder().encode(raw).length>1024||/[\u0000-\u001f\u007f-\u009f]/.test(raw)){
     stop('No supported pairing card scanned. Use a PNG or text.');return;
    }
    stop();
    preview(raw);
   }catch{if(active)stop('Native camera unavailable or scan failed. Use a PNG or text.');}
  })();
  return ()=>{
   stop();
   window.clearTimeout(timer);
   document.removeEventListener('visibilitychange',hide);
   window.removeEventListener('pagehide',leave);
  };
 },[]);
 return <p role="status">{status}</p>;
}
