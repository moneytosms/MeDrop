let nativePairingPixels=null;
const handoffSends=[];
const fanoutCalls=[];
let nativeCameraCalls=[], delayNativeReserve=false, finishNativeReserve, nativeScanResult='';
const nativeToken='1234567890abcdef1234567890abcdef';

async function fixturePixels(blob) {
  const bitmap=await createImageBitmap(blob);
  const canvas=document.createElement('canvas');canvas.width=bitmap.width;canvas.height=bitmap.height;
  const ctx=canvas.getContext('2d');ctx.fillStyle='white';ctx.fillRect(0,0,canvas.width,canvas.height);
  ctx.drawImage(bitmap,0,0);bitmap.close();
  const bytes=ctx.getImageData(0,0,canvas.width,canvas.height).data;
  let str='';
  for (let i=0;i<bytes.length;i+=16384) str+=String.fromCharCode(...bytes.subarray(i,i+16384));
  return {width:canvas.width,height:canvas.height,rgba:btoa(str)};
}
const requirePairingFixtures = document.currentScript?.dataset.requirePairingFixtures === '1';
const pairingOfferCalls = [];
const privatePairCalls = [];
let pairPreviewCalls = 0;
let pendingPrivateStart;
const privateFixture = () => ({id:'ABCDEFGHIJKLMNOPQRSTUVWX',code:'23456-ABCDE',offer_card:'deviceshare://pair?'+new URLSearchParams({v:'3',name:'Private fixture',addr:'192.168.1.10:4520',sha256:'f'.repeat(64),code:'23456-ABCDE',exp:String(Math.floor(Date.now()/1000)+60),claim_addr:'192.168.1.10:4521'}).toString(),expires_at:new Date(Date.now()+60000).toISOString()});

const actions = [];
let transfer;
let extraPeers = false;
let disconnected = false, startApproved = false, inventoryReads=0;
const privateStarts=[];
let localStarts=0, grantEnabled=false;
const grantCalls=[];let capturePairs=false,grantSupported=true;const pairedFixtures=[];const fixtureGrants=new Map();

const discoveryFixture = {available:true,message:'Unverified address hints',candidates:[
 {name:'<Remote Lab>',address:'100.64.3.8:49821',alternate_addresses:['[fd00::8]:49821']},
 {name:'Right duplicate',address:'[fd00::b]:49821',alternate_addresses:['127.0.0.1:3456']},
]};
const inboxForwardCalls=[];
let inboxForwardAnswer=false;
let favoriteNames = [];
const inboxDismissCalls=[];
let inboxDismissAnswer=false;
const inboxItems = [{ kind: 'clipboard', path: 'inbox/item', name: 'Received text' }];
const archivedItems=[];let archiveReads=0,restoreAnswer=false;const restoreCalls=[];
let sentOffers = 0;
let clipboardReads = 0;
const draftSourceActions=[];
let deliveryAccepted=false,deliveryState="received";
const sourceInboxActions=[];let sourceInboxStatusCalls=0,sourceInboxEnabled=false,sourceInboxAccept=false,sourceInboxCurrent;
const sourceInboxView=()=>({enabled:sourceInboxEnabled,peer:sourceInboxEnabled?"Right":undefined,fingerprint:sourceInboxEnabled?"b".repeat(64):undefined,format:sourceInboxEnabled?"text":undefined,runtime:"volatile_application_inbox",current:sourceInboxCurrent});
const draftPolicyActions=[];
let draftEnableState="cancelled";
let historyCalls = 0;
let loadedHistory = {enabled:false,entries:[{peer:'stray-while-off',preview:'stray-off-excerpt'}]};
let pendingHistory = null;
let delayHistory = false;
let failHistory = false;
let clearHistoryArgs = [];
let clearHistoryFixture;
const removeHistoryArgs = [];
let removeHistoryFixture;
let requestLoads = 0;
let approveResult;
const approvalArgs = [];
let previewFixture = {format:'html',text:'<b>offered preview</b>'};
let pngSaveFixture = {saved:false};
let finishPNGReview;
const reviewedPNGActions=[];
let pngOfferFixture = null;
const receiptA = "A".repeat(26), receiptB = "B".repeat(26), receiptC = "C".repeat(26);
const syncActions = [];
const configUpdates = [];
const revealCalls = [];
const notifyCalls = [];
const autostartCalls = [];
let diagCalls = 0;
let grants = [];
let watches = [];
let nextWatch = 0x65;
let autostartInstalled = false;
let incomingReads=0,incomingDecisionAnswer=false;
const peerPolicyCalls=[];
let peerPolicyReads=0,peerPolicyAnswer=false;
let peerPolicy={revision:'a'.repeat(64),default_require_approval:false,peers:[{peer:'Right',display_peer:'"Right"',fingerprint:'b'.repeat(64),mode:'inherit',require_approval:false}]};
const incomingDecisions=[];
let incomingFixture={id:'c'.repeat(64),peer:'"Right"',fingerprint:'b'.repeat(64),name:'"literal\nname"',relative:'"folder/file"',kind:'file',sha256:'d'.repeat(64),size_bytes:'9007199254740993',mtime:'Not specified',mode:'Not specified',conflict_policy:'replace',receiving_directory:'"local inbox"',preserve_times:false,preserve_permissions:false,state:'pending',expires:new Date(Date.now()+600000).toISOString()};
let config = {
  receiving: { conflict_policy: 'reject', default_dir: '', preserve_times: false, preserve_permissions: false, require_approval:false },
  per_peer: {},
};
const clone = value => JSON.parse(JSON.stringify(value));
window.confirm = () => true;
window.go = { main: { App: {
  Snapshot: async () => {if(disconnected)throw Error('fixture disconnected');return ({
    status: { name: 'Test', address:'100.64.3.2:49821',fingerprint: 'e'.repeat(64) },
    peers: [{ name: 'Right', address: '127.0.0.1:3456', fingerprint: 'b'.repeat(64) },
      ...(extraPeers ? [
        { name: 'Left', address: '127.0.0.1:3457', fingerprint: 'c'.repeat(64) },
        { name: 'Beta', address: '127.0.0.1:3458', fingerprint: 'd'.repeat(64) },
      ] : []),...pairedFixtures],
    inbox: clone(inboxItems),
    queue: [{ id: 'p1', status: 'paused', name: 'Paused sample' }, ...(transfer ? [transfer] : [])],
  })},
  TailscaleCandidates: async()=>{inventoryReads++;return clone(discoveryFixture)},
  NearbyCandidates:async()=>({available:true,candidates:[{name:'Nearby test',address:'192.168.1.8:49821'}]}),
  TailscaleGrants:async()=>{if(!grantSupported)throw Error('old daemon');return [{peer:'Right',fingerprint:'b'.repeat(64),enabled:grantEnabled},...pairedFixtures.map(p=>({peer:p.name,fingerprint:p.fingerprint,enabled:fixtureGrants.get(p.name)||false}))]},
  SetTailscaleGrant:async(peer,pin,enabled)=>{grantCalls.push([peer,pin,enabled]);if(peer==='Right')grantEnabled=enabled;else fixtureGrants.set(peer,enabled);return {peer,fingerprint:pin,enabled}},
  StartLocalDaemon:async()=>{localStarts++;disconnected=false},
  PrivateInterfaces:async()=>[{name:'tailscale0',address:'100.64.3.2',vpn:true},{name:'lan',address:'192.168.1.4',vpn:false}],
  StartPrivateDaemon:async(address)=>{privateStarts.push(address);if(startApproved)disconnected=false;return startApproved},
  DaemonExecutable:async()=>'/fixture/bin/shared',
  ClipboardHistory: async () => {
    historyCalls++;
    if (failHistory) throw Error('raw-daemon-secret');
    if (delayHistory) return new Promise(resolve => { pendingHistory = resolve; });
    return clone(loadedHistory);
  },
  ClearClipboardHistory: async (...args) => {
    clearHistoryArgs.push(args);
    return await clearHistoryFixture();
  },
  RemoveClipboardHistoryEntry: async (...args) => {
    removeHistoryArgs.push(args);
    return await removeHistoryFixture();
  },
  ClipboardFileRequests: async () => {
    requestLoads++;
    return [{id:'APPROVALFIXTUREABCDEF',peer:'requesting fixture',expires:new Date(Date.now()+30000).toISOString(),file_ref:{name:'fixture.bin',size_bytes:13}}];
  },
  ApproveClipboardFileRequest: async (...args) => {
    approvalArgs.push(args);
    return new Promise(resolve=>{approveResult=resolve;});
  },
  PeerBook: async () => ({favorites: [...favoriteNames], groups: {Home: ['Right']}}),
  SetFavorite: async (name, pin, enabled) => { actions.push(['favorite', name, pin, enabled]); favoriteNames = enabled ? [...new Set([...favoriteNames, name])] : favoriteNames.filter(x => x !== name); },
  OfferClipboard: async (...args) => { actions.push(['offer', ...args]); return {offer_id:[receiptA, receiptB, receiptC][sentOffers++], expires: '2027-01-01T00:00:00Z'}; },
  CancelClipboardOffer: async (id) => { actions.push(['cancel-offer', id]); return id === receiptB; },
  OfferTypedClipboard: async (...args) => { actions.push(['typed-offer', ...args]); return {offer_id:receiptA, expires:'2027-01-01T00:00:00Z'}; },
  OfferClipboardPNG: async (...args) => { actions.push(['offer-clipboard-png', ...args]); return clone(pngOfferFixture); },
  PullClipboardPreview: async (...args) => { actions.push(['pull', ...args]); return clone(previewFixture); },
  SaveClipboardPNG: async (...args) => { actions.push(['save-clipboard-png', ...args]); return clone(pngSaveFixture); },
  ReviewClipboardPNG: async (...args) => {reviewedPNGActions.push(['review',...args]);return await new Promise(resolve=>{finishPNGReview=resolve;});},
  DiscardClipboardPNGReview: async (...args) => {reviewedPNGActions.push(['discard',...args]);},
  SaveReviewedClipboardPNG: async (...args) => {reviewedPNGActions.push(['save',...args]);return true;},

  StartPairingOffer: async () => {
    pairingOfferCalls.push(['start']);
    return {id:'pair-offer-test', code:'ABCDE-FG234', offer_card:'deviceshare://pair?v=2&code=ABCDE-FG234',
      qr_png:'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aHRsAAAAASUVORK5CYII=',
      expires_at:new Date(Date.now()+120000).toISOString()};
  },
  CancelPairingOffer: async id => { pairingOfferCalls.push(['cancel',id]); },
  StartPrivatePairing: async allow => {
    privatePairCalls.push(['start',allow]);
    return new Promise(resolve => { pendingPrivateStart=resolve; });
  },
  CancelPrivatePairing: async id => { privatePairCalls.push(['cancel',id]); },
  PrivatePairingStatus: async id => {
    privatePairCalls.push(['status',id]);
    return {status:'verify_fingerprints_on_both_devices',peer:{name:'Private fixture',address:'192.168.1.10:4520',fingerprint:'f'.repeat(64)}};
  },
  RedeemPrivatePairing: async (raw,allow) => {
    privatePairCalls.push(['redeem',allow]);
    return {status:'verify_fingerprints_on_both_devices',peer:{name:'Private fixture',address:'192.168.1.10:4520',fingerprint:'f'.repeat(64)}};
  },
  ChoosePairingPNG: async () => nativePairingPixels,
  NativePairingCameraAvailable: async()=>true,
  ReserveNativePairingCamera: async()=>{
    nativeCameraCalls.push(['reserve']);
    return delayNativeReserve?new Promise(resolve=>{finishNativeReserve=resolve;}):nativeToken;
  },
  CancelNativePairingCamera: async token=>{nativeCameraCalls.push(['cancel',token]);},
  ScanNativePairingCamera: async token=>{nativeCameraCalls.push(['scan',token]);return nativeScanResult;},
  PreviewPairCard: async (raw) => {
    pairPreviewCalls++;
    const u = new URL(raw);
    const f = u.searchParams;
    if (u.protocol !== 'deviceshare:' || u.hostname !== 'pair' || [...f].length !== 4 ||
      ['v','name','addr','sha256'].some(k=>f.getAll(k).length!==1)) {
      throw Error('Invalid or unsupported pairing card.');
    }
    return {name:f.get('name'),address:f.get('addr'),fingerprint:f.get('sha256')};
  },
  Pair: async (...args) => { actions.push(['pair', ...args]);if(capturePairs)pairedFixtures.push({name:args[0],address:args[1],fingerprint:args[2]}); },
  CanStartDaemon: async () => true,
  QuickShare: async () => true,
  InitialShareSelection: async()=>["/synthetic/handoff note.txt","/synthetic/handoff folder"],
  Send: async(...args)=>{handoffSends.push(args);},
  ShareOneToMany: async(kind,peers)=>{
    fanoutCalls.push([kind,clone(peers)]);
    return {state:'partial',receipts:[{peer:'Right',state:'queued',id:'f'.repeat(64)},{peer:'Left',state:'unconfirmed'}]};
  },
  PasteClipboard: async () => { clipboardReads++; return 'sample clipboard'; },
  EnableDraftClipboardPolicy:async (...args)=>{draftPolicyActions.push(['enable',...args]);return {state:draftEnableState};},
  PauseDraftClipboardPolicy:async (...args)=>{draftPolicyActions.push(['pause',...args]);return {state:'paused'};},
  StartDraftClipboardForwarding: async (...args) => {draftSourceActions.push(['start',...args]);return 'draft-session-fixture';},
  StopDraftClipboardForwarding: async (...args) => {draftSourceActions.push(['stop',...args]);},
  StartDraftClipboardDelivery:async (...args)=>{draftSourceActions.push(['start-delivery',...args]);return deliveryAccepted?'delivery-session-fixture':'';},
  OfferCopiedDraft: async (...args) => {draftSourceActions.push(['offer',...args]);return {state:'offered',offer_id:receiptC,expires:new Date(Date.now()+60000).toISOString(),...(args[0]==='delivery-session-fixture'?{auto_delivery:deliveryState}:{})};},
  SourceInboxStatus:async()=>{sourceInboxStatusCalls++;return clone(sourceInboxView());},
  EnableSourceInbox:async (...args)=>{sourceInboxActions.push(['enable',...args]);if(sourceInboxAccept)sourceInboxEnabled=true;return {state:sourceInboxAccept?'enabled':'cancelled',status:clone(sourceInboxView())};},
  PauseSourceInbox:async (...args)=>{sourceInboxActions.push(['pause',...args]);sourceInboxEnabled=false;sourceInboxCurrent=undefined;return {state:'paused',status:clone(sourceInboxView())};},
  ClearSourceInbox:async (...args)=>{sourceInboxActions.push(['clear',...args]);sourceInboxCurrent=undefined;return {state:'cleared',status:clone(sourceInboxView())};},
  ReadSourceInbox:async (...args)=>{sourceInboxActions.push(['read',...args]);return {state:'received',...clone(sourceInboxCurrent),text:'<b>app inbox literal</b>'};},
  CopySourceInbox:async (...args)=>{sourceInboxActions.push(['copy',...args]);},
  SendClipboard: async (...args) => { actions.push(['clipboard', ...args]); },
  QueueAction: async (...args) => { actions.push(['queue', ...args]); },
  SaveInbox: async (...args) => { actions.push(['save', ...args]); return true; },
  ForwardInboxItem: async(...args)=>{inboxForwardCalls.push(args);return inboxForwardAnswer?'f'.repeat(64):'';},
  DismissInboxItem: async(key,digest)=>{
    inboxDismissCalls.push([key,digest]);
    if(!inboxDismissAnswer)return false;
    const i=inboxItems.findIndex(item=>item.transfer_key===key&&item.digest===digest);
    if(i<0)throw Error('missing record');
    const [item]=inboxItems.splice(i,1);
    archivedItems.push({transfer_key:key,digest,name:JSON.stringify(item.name),sender:JSON.stringify(item.sender),kind:'"file"',size_bytes:'9007199254740993',received:new Date().toISOString()});
    return true;
  },
  ArchivedInboxReceipts:async()=>{archiveReads++;return clone(archivedItems);},
  RestoreInboxReceipt:async(key,digest)=>{
    restoreCalls.push([key,digest]);
    if(!restoreAnswer)return false;
    const i=archivedItems.findIndex(item=>item.transfer_key===key&&item.digest===digest);
    if(i<0)throw Error('stale archived receipt');
    const [item]=archivedItems.splice(i,1);
    inboxItems.push({transfer_key:key,digest,name:JSON.parse(item.name),sender:JSON.parse(item.sender),kind:'file',path:'inbox/dismiss-fixture'});
    return true;
  },
  InboxText: async () => '<b>literal content</b>',
  CopyText: async (text) => { actions.push(['copy', text]); },
  GetConfig: async () => clone(config),
  IncomingRequests: async()=>{incomingReads++;return [clone(incomingFixture)];},
  IncomingPolicy: async()=>{peerPolicyReads++;return clone(peerPolicy);},
  ReviewPeerIncomingPolicy: async(...args)=>{
    peerPolicyCalls.push(args);
    if(!peerPolicyAnswer)return false;
    peerPolicy={...peerPolicy,revision:'c'.repeat(64),peers:[{...peerPolicy.peers[0],mode:args[4],require_approval:args[4]==='manual'}]};
    return true;
  },
  ReviewIncomingRequest: async(id,action)=>{
    incomingDecisions.push([id,action]);
    if(!incomingDecisionAnswer)return false;
    incomingFixture={...incomingFixture,state:action==='approve'?'approved':'declined'};
    return true;
  },
  UpdateConfig: async (partialJson) => {
    configUpdates.push(partialJson);
    const patch = JSON.parse(partialJson);
    if (patch.receiving) config.receiving = { ...config.receiving, ...patch.receiving };
    if (patch.per_peer) {
      for (const [name, value] of Object.entries(patch.per_peer)) config.per_peer[name] = { ...value };
    }
  },
  SyncGrants: async () => clone(grants),
  AddSyncGrant: async (name, peer, root) => {
    syncActions.push(['add-grant', name, peer, root]);
    const grant = { name, peer, root, fingerprint: 'f'.repeat(64), revision: 'rev1' };
    grants = [...grants.filter(g => g.name !== name), grant];
    return clone(grant);
  },
  RevokeSyncGrant: async (name) => {
    syncActions.push(['revoke-grant', name]);
    grants = grants.filter(g => g.name !== name);
  },
  SyncWatches: async () => clone(watches),
  AddSyncWatch: async (peer, grant, source, intervalSeconds) => {
    syncActions.push(['add-watch', peer, grant, source, intervalSeconds]);
    const id = String.fromCharCode(nextWatch++).repeat(64);
    const watch = { id, peer, grant, source, fingerprint: 'f'.repeat(64), interval_seconds: intervalSeconds, paused: false, failures: 0 };
    watches = [...watches, watch];
    return clone(watch);
  },
  SyncWatchAction: async (id, action) => {
    syncActions.push(['watch-action', id, action]);
    const current = watches.find(w => w.id === id) || { id };
    if (action === 'remove') watches = watches.filter(w => w.id !== id);
    else watches = watches.map(w => w.id === id ? { ...w, paused: action === 'pause' } : w);
    return clone({ ...current, paused: action === 'pause' });
  },
  RunSync: async (peer, grant, source, dryRun) => {
    syncActions.push(['sync', peer, grant, source, dryRun]);
    return dryRun
      ? { files: [{ path: 'notes/a.txt', status: 'create', bytes: 12 }, { path: 'notes/b.txt', status: 'unchanged', bytes: 0 }], bytes: 12 }
      : { files: [{ path: 'notes/a.txt', status: 'update', bytes: 20 }], bytes: 20 };
  },
  Diagnostics: async () => {
    diagCalls++;
    return {
      app_version: '0.1.0-dev', daemon_reachable: true, daemon_version: '9.9.9', state_dir: '/tmp/state',
      os: 'linux', arch: 'arm64',
      status: { name: 'Local fixture', address: '127.0.0.1:3456', fingerprint: 'a'.repeat(64), version: '9.9.9' },
      peers: [{ name: 'Right', address: '127.0.0.1:3456', endpoints: ['192.168.1.5:42000'], fingerprint: 'b'.repeat(64) }],
      optional_tools: { scp: false, rsync: true, 'wl-paste': false, xclip: false, pbpaste: true, 'powershell.exe': false },
    };
  },
  Notify: async (title, body) => { notifyCalls.push([title, body]); },
  RevealInbox: async (path) => { revealCalls.push(path); },
  GetAutostart: async () => ({
    supported: true, installed: autostartInstalled, path: '/tmp/home/Library/LaunchAgents/deviceshare.desktop.plist', platform: 'darwin',
    message: autostartInstalled ? 'Login launch entry is installed.' : 'No login launch entry is installed.',
  }),
  InstallAutostart: async () => { autostartCalls.push('install'); autostartInstalled = true; },
  RemoveAutostart: async () => { autostartCalls.push('remove'); autostartInstalled = false; },
} } };

async function waitFor(fn, label) {
  for (let i = 0; i < 300; i++) {
    const value = fn();
    if (value) return value;
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  throw Error('not found: ' + label);
}
const isEnabled = element => element && !element.disabled;
const visible = el => el && el.getClientRects().length>0&&!el.closest('[hidden]')&&(!document.querySelector('dialog[open]')||el.closest('dialog[open]'));
async function navigateUI(screen){const link=await waitFor(()=>document.querySelector('nav a[href="#'+screen+'"]'),screen);link.click();await waitFor(()=>link.getAttribute('aria-current')==='page'&&visible(document.querySelector(screen==='share'?'.compose-page':screen==='devices'?'.devices':screen==='settings'?'.settings':'.activity')),screen+' active'); }
async function selectPeer(name){await navigateUI('devices');const radio=await waitFor(()=>[...document.querySelectorAll('.peer input')].find(el=>visible(el.closest('label'))&&el.closest('label').textContent.includes(name)),name);radio.click();await waitFor(()=>document.querySelector('nav a[href="#share"]').getAttribute('aria-current')==='page','send screen');}
async function openClipboardTools(){await navigateUI('share');const button=[...document.querySelectorAll('button')].find(b=>visible(b)&&b.textContent==='Clipboard tools');if(button.getAttribute('aria-expanded')!=='true')await click('Clipboard tools');}

async function click(name) {
  const button = await waitFor(
    () => [...document.querySelectorAll('button')].find(el => (el.textContent === name||el.getAttribute('aria-label')===name) && isEnabled(el) && visible(el)), name,
  );
  button.click();
}

addEventListener('load', async () => {
  try {
    await waitFor(()=>document.querySelectorAll('.picked li').length===2&&document.body.innerText.includes('2 selected items ready'),'startup selection draft in quick palette');
    if(document.title!=='MeDrop'||document.querySelector('header h1')?.textContent!=='MeDrop') throw Error('desktop public branding missing');
    const brand=document.querySelector('header .glyph img');
    await waitFor(()=>brand?.complete&&brand.naturalWidth>0,'packaged MeDrop mark loaded');
    if(brand.getAttribute('alt')!==''||!document.querySelector('link[rel=icon]')?.href.endsWith('/mark.svg')) throw Error('brand icon accessibility or favicon incorrect');
    const send=()=>[...document.querySelectorAll('button')].find(el=>el.textContent==='Send');
    if(!send()?.disabled||handoffSends.length||actions.length)throw Error('startup selection sent without explicit device and Send');
    const destination=await waitFor(()=>[...document.querySelectorAll('[role=option]')].find(el=>el.textContent.includes('Right')),'trusted quick destination');
    destination.click();
    await waitFor(()=>isEnabled(send()),'reviewed selection ready to send');
    const nav=document.querySelector('nav[aria-label="Workspace navigation"]');
    if(!nav || [...nav.querySelectorAll('a')].map(a=>a.hash).join()!=='#devices,#share,#activity,#inbox,#settings' || nav.querySelector('[aria-current=page]').hash!=='#share') throw Error('workspace navigation does not switch real views');
    if(visible(document.querySelector('.devices'))||visible(document.querySelector('.settings'))||visible(document.querySelector('.activity'))||!visible(document.querySelector('.compose-page')))throw Error('normal send includes unrelated settings or history');
    if(!document.querySelector('.send-destination')?.textContent.includes('Right') || !document.querySelector('.peer.active input')?.checked) throw Error('exact selected peer not displayed in send preview');
    if(!document.querySelector('.device-orbit')?.textContent.includes('Test')) throw Error('local device identity missing from device stage');
    if(!document.querySelector('#share')?.compareDocumentPosition(document.querySelector('#device-controls')) || !(document.querySelector('#share').compareDocumentPosition(document.querySelector('#device-controls')) & Node.DOCUMENT_POSITION_FOLLOWING)) throw Error('advanced settings precede the primary share workflow');
    if(document.querySelector('.peer.active')?.textContent.includes('Online')) throw Error('saved trust presented as online');
    if(handoffSends.length||actions.length)throw Error('selecting quick destination sent files implicitly');
    await click('Send');
    await waitFor(()=>handoffSends.length===1&&!document.querySelector('.picked li'),'explicit handoff transfer');
    if(JSON.stringify(handoffSends[0])!==JSON.stringify(['Right','b'.repeat(64),['/synthetic/handoff note.txt','/synthetic/handoff folder'],'']))throw Error('handoff lost exact selected device or paths');
    await navigateUI('activity');
    await click('Resume');
    await waitFor(() => actions.length === 1, 'queue command');
    await navigateUI('share');
    await click('Clipboard');
    await click('Use clipboard text');
    await click('Send');
    await waitFor(() => actions.length === 2, 'clipboard command');
    await navigateUI('inbox');
    await click('Save as');
    await waitFor(() => actions.length === 3, 'native-save command');
    await click('Preview text');
    const preview = await waitFor(() => document.querySelector('.inbox-preview'), 'inbox preview');
    if (JSON.stringify(actions) !== JSON.stringify([["queue","p1","resume"],["clipboard","Right","b".repeat(64),"sample clipboard"],["save","inbox/item"]]) ||
        preview.textContent !== '<b>literal content</b>' || preview.querySelector('b')) {
      throw Error('unexpected bridge actions or preview');
    }
    await click('+ Pair');
    await waitFor(()=>document.querySelector('dialog[open] .primary-pair'),'QR-first modal');
    if(document.querySelector('.pair-review'))throw Error('pair dialog unnecessarily shows manual fields on entry');
    if (pairingOfferCalls.length) throw Error('opening pairing started an offer automatically');
    if (privatePairCalls.length) throw Error('opening private pairing started network activity');
    await click('Show my QR');
    await waitFor(() => !!pendingPrivateStart, 'private start requested');
    await click('Close pairing');
    pendingPrivateStart(privateFixture());pendingPrivateStart=undefined;
    await waitFor(() => privatePairCalls.some(x=>x[0]==='cancel'&&x[1]===privateFixture().id), 'late start cancelled');
    if (document.body.innerText.includes('23456-ABCDE')) throw Error('late offer displayed after close');

    // Normal v3 show -> QR -> claim status uses the same real fixture card
    // decoded later by the receiving scanner. Show is explicit, and even
    // successful claim status is only a pending identity review.
    const showFixture=await fetch('/private-pair-smoke.png');
    if(showFixture.ok){
      const cardText=(await (await fetch('/private-pair-smoke.txt')).text()).trim();
      const qrBytes=new Uint8Array(await showFixture.arrayBuffer());
      let qr='';for(let i=0;i<qrBytes.length;i+=16384)qr+=String.fromCharCode(...qrBytes.subarray(i,i+16384));
      await click('+ Pair');
      await click('Show my QR');
      await waitFor(()=>typeof pendingPrivateStart==='function','normal v3 QR start');
      const shown={...privateFixture(),offer_card:cardText,code:new URL(cardText).searchParams.get('code'),qr_png:btoa(qr)};
      pendingPrivateStart(shown);pendingPrivateStart=undefined;
      await waitFor(()=>document.querySelector('img[alt="Temporary private pairing QR"]')&&document.body.innerText.includes(shown.code),'normal v3 QR is visible');
      if(actions.length!==3)throw Error('show QR implicitly granted trust');
      await waitFor(()=>document.body.innerText.includes('f'.repeat(64))&&document.body.innerText.includes('e'.repeat(64)),'v3 QR claim requires both complete fingerprints');
      await click('Continue to trust review');
      const verifyButton=await waitFor(()=>document.querySelector('.pair-review button.primary'),'show-side trust review');
      if(!verifyButton.disabled||actions.length!==3)throw Error('show-side claim saved trust without fingerprint confirmation');
      await click('Close pairing');
    }
    await click('+ Pair');
    await click('Paste card or more QR options');
    const privateCard=await waitFor(()=>document.querySelector('section[aria-label="Private pairing"] textarea'),'private card input');
    let finishCamera, stoppedTracks=0;
    Object.defineProperty(navigator,'mediaDevices',{configurable:true,value:{getUserMedia:()=>new Promise(resolve=>{finishCamera=resolve;})}});
    await click('Scan QR');
    await waitFor(()=>typeof finishCamera==='function','explicit camera request');
    await click('Close camera');
    finishCamera({getTracks:()=>[{stop:()=>{stoppedTracks++;}}]});
    await waitFor(()=>stoppedTracks===1,'late camera stream stopped');
    Object.defineProperty(navigator,'mediaDevices',{configurable:true,value:{getUserMedia:async()=>{throw Error('permission denied');}}});
    await click('Scan QR');
    await waitFor(()=>document.body.innerText.includes('Camera unavailable or permission denied.'),'private camera fallback');
    if(privatePairCalls.some(x=>x[0]==='redeem'))throw Error('camera initiated private connection');
    await click('Close camera');
    delete navigator.mediaDevices;
    const sample = await fetch('/private-pair-smoke.png');
    if (requirePairingFixtures && !sample.ok) throw Error('missing private pairing smoke PNG');
    if (sample.ok) {
      const bytes = await sample.blob();
      const text = await fetch('/private-pair-smoke.txt');
      if (!text.ok) throw Error('missing private pairing smoke text');
      const expected = (await text.text()).trim();
      const privateSection = privateCard.closest('section');
      const selector = await waitFor(() => privateSection.querySelector('input[type=file]'), 'private PNG input');
      const dt = new DataTransfer();
      dt.items.add(new File([bytes], 'private-pair.png', {type:'image/png'}));
      selector.files = dt.files;
      selector.dispatchEvent(new Event('change',{bubbles:true}));
      await waitFor(() => privateCard.value === expected, 'private QR loaded as draft');
      const callCounts = () => [privatePairCalls.length, pairingOfferCalls.length, pairPreviewCalls, actions.length].join(',');
      const checkpoint = callCounts();
      nativePairingPixels=await fixturePixels(bytes);
      const originalBitmap=window.createImageBitmap;
      try {
        window.createImageBitmap=undefined;
        Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(privateCard,'');
        privateCard.dispatchEvent(new Event('input',{bubbles:true}));
        await click('Import QR image');
        await waitFor(()=>privateCard.value===expected,'native private QR draft without WebView decoder');
        if(callCounts()!==checkpoint) throw Error('native private image caused network or trust activity');
      } finally {window.createImageBitmap=originalBitmap;nativePairingPixels=null;}
      await click('Import QR image');
      await waitFor(()=>privateCard.value===expected&&!privateCard.disabled,'native picker cancellation preserves draft');
      if(callCounts()!==checkpoint)throw Error('native picker cancellation caused network or trust activity');
      if(nativeCameraCalls.length)throw Error('native camera started without click');
      delayNativeReserve=true;
      await click('Use native camera');
      await waitFor(()=>typeof finishNativeReserve==='function','native camera reservation pending');
      await click('Close camera');
      finishNativeReserve(nativeToken);
      await waitFor(()=>nativeCameraCalls.some(x=>x[0]==='cancel'),'late native reservation cancelled');
      if(nativeCameraCalls.some(x=>x[0]==='scan'))throw Error('closed native camera started scan');
      delayNativeReserve=false;
      nativeScanResult=expected;
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(privateCard,'');
      privateCard.dispatchEvent(new Event('input',{bubbles:true}));
      await click('Use native camera');
      await waitFor(()=>privateCard.value===expected&&!privateCard.disabled,'native camera private draft');
      if(callCounts()!==checkpoint||!nativeCameraCalls.some(x=>x[0]==='scan'&&x[1]===nativeToken))throw Error('native camera went beyond private draft');



      const frame = document.createElement('canvas');
      frame.width = frame.height = 460;
      const ctx = frame.getContext('2d');
      ctx.imageSmoothingEnabled = false;
      const qr = await createImageBitmap(bytes);
      const live = frame.captureStream(10);
      const track = live.getVideoTracks()[0];
      let requests = 0, frames;
      const draw = () => ctx.drawImage(qr, 0, 0, frame.width, frame.height);
      const connect = () => [...privateSection.querySelectorAll('button')].find(x => x.textContent === 'Connect');
      Object.defineProperty(navigator, 'mediaDevices', {configurable:true,value:{
        getUserMedia: async options => {
          requests++;
          if (options.audio !== false || !options.video) throw Error('unexpected private camera constraints');
          return live;
        },
      }});
      try {
        Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(privateCard, '');
        privateCard.dispatchEvent(new Event('input', {bubbles:true}));
        await waitFor(() => privateCard.value === '' && connect()?.disabled, 'empty private draft');
        if (requests || privateSection.querySelector('video')) throw Error('private camera opened before click');
        await click('Scan QR');
        frames = setInterval(draw, 50);
        await waitFor(() => requests === 1 && privateCard.value === expected &&
          !privateSection.querySelector('video') && track.readyState === 'ended', 'live private QR draft with camera stopped');
        const save = [...document.querySelectorAll('form button')].find(x => x.textContent === 'Save trusted device');
        if (callCounts() !== checkpoint || save&&!save.disabled ||
            [...privateSection.querySelectorAll('button')].some(x => x.textContent === 'Continue to trust review')) {
          throw Error('private camera went beyond the draft');
        }
      } finally {
        clearInterval(frames);
        live.getTracks().forEach(t => t.stop());
        qr.close();
        delete navigator.mediaDevices;
      }
    } else {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(privateCard,privateFixture().offer_card);
      privateCard.dispatchEvent(new Event('input',{bubbles:true}));
    }
    if(privatePairCalls.some(x=>x[0]==='redeem'))throw Error('paste caused private connection');
    await click('Connect');
    await waitFor(()=>document.body.innerText.includes('f'.repeat(64))&&document.body.innerText.includes('e'.repeat(64)),'full private fingerprints');
    await click('Continue to trust review');
    if(actions.length!==3||!Array.from(document.querySelectorAll('form button')).find(x=>x.textContent==='Save trusted device')?.disabled)throw Error('private claim or review granted trust');

    await click('Other one-time code');
    await click('Show one-time code and QR');
    await waitFor(() => document.querySelector('img[alt="Scan this private pairing QR"]') &&
      document.body.innerText.includes('ABCDE-FG234'), 'pairing offer rendered');
    await click('Cancel offer');
    await waitFor(() => document.body.innerText.includes('Pairing offer closed.') &&
      !document.querySelector('img[alt="Scan this private pairing QR"]'), 'pairing offer cleared');
    if (JSON.stringify(pairingOfferCalls) !== JSON.stringify([['start'],['cancel','pair-offer-test']]) ||
      actions.length !== 3) throw Error('pairing offer changed trust or cancelled the wrong offer');
    // A legacy identity QR scanned from the new primary view must route
    // to the manual review, never connect or save automatically.
    const legacyImage=await fetch('/pair-smoke.png');
    if(legacyImage.ok){
      await click('Pair with QR');
      nativePairingPixels=await fixturePixels(await legacyImage.blob());
      await click('Import QR image');
      const legacyRaw=(await (await fetch('/pair-smoke.txt')).text()).trim();
      const review=await waitFor(()=>document.querySelector('input[placeholder^=\"deviceshare:\"]')?.value===legacyRaw&&document.querySelector('.pair-review:not([hidden])'),'legacy QR routes to explicit review');
      if(!review.querySelector('button.primary')?.disabled||actions.length!==3)throw Error('legacy QR bypassed explicit trust');
      nativePairingPixels=null;
    }else await click('Manual or card');
    if(document.querySelector('button[aria-expanded=true]')?.textContent!=='Paste a pairing card'){
      const paste=[...document.querySelectorAll('button')].find(b=>b.textContent==='Paste a pairing card');
      if(paste.getAttribute('aria-expanded')!=='true')await click('Paste a pairing card');
    }
    await click('More QR options');
    const card = await waitFor(() => document.querySelector('input[placeholder^="deviceshare:"]'), 'pair card');
    const setInput = (input, value) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, value);
      input.dispatchEvent(new Event('input', { bubbles: true }));
    };
    const pin = 'a'.repeat(64);
    setInput(card, `deviceshare://pair?v=1&name=Left&addr=127.0.0.1%3A9876&sha256=${pin}`);
    await click('Preview pairing card');
    await waitFor(() => document.body.innerText.includes('Card preview loaded'), 'text preview');
    const verify = await waitFor(() => [...document.querySelectorAll('form label')].find(x => x.textContent.includes('separate trusted channel'))?.querySelector('input'), 'confirmation');
    const save = [...document.querySelectorAll('form button')].find(x => x.textContent === 'Save trusted device');
    if (!save?.disabled || actions.length !== 3) throw Error('preview granted trust');
    const image = await waitFor(() => {
      const field = document.querySelector('input[type=file][accept="image/png,.png"]');
      return isEnabled(field) ? field : undefined;
    }, 'ready QR image input');
    const selectFile = (file) => {
      const dt=new DataTransfer();dt.items.add(file);image.files=dt.files;
      image.dispatchEvent(new Event('change',{bubbles:true}));
    };
    const expected = await fetch('/pair-smoke.txt');
    if (requirePairingFixtures && !expected.ok) throw Error('missing pairing smoke text');
    if (expected.ok) {
      const raw=(await expected.text()).trim();
      const fixture=await fetch('/pair-smoke.png');
      if (!fixture.ok) throw Error('missing QR smoke PNG');
      selectFile(new File([await fixture.blob()], 'pair.png',{type:'image/png'}));
      await waitFor(()=>card.value===raw&&!verify.disabled, 'decoded actual QR PNG');
      if (verify.checked || !save.disabled || actions.length!==3) throw Error('QR preview granted trust');
      nativePairingPixels=await fixturePixels(await (await fetch('/pair-smoke.png')).blob());
      const originalBitmap=window.createImageBitmap;
      try {
        window.createImageBitmap=undefined;
        setInput(card,'');
        await click('Choose QR image');
        await waitFor(()=>card.value===raw&&!verify.disabled,'native legacy QR without WebView decoder');
        if (verify.checked || !save.disabled || actions.length!==3) throw Error('native PNG preview granted trust');
      } finally {window.createImageBitmap=originalBitmap;nativePairingPixels=null;}

      const scanButton = 'Scan with camera';
      let requests = 0;
      const mockCamera = (start) => Object.defineProperty(navigator.mediaDevices, 'getUserMedia', {
        configurable: true,
        value: (options) => {
          requests++;
          if (options.audio !== false || !options.video) throw Error('unexpected camera constraints');
          return start();
        },
      });
      const frame = document.createElement('canvas');
      frame.width = frame.height = 460;
      const ctx = frame.getContext('2d');
      const cameraStream = () => {
        const stream = frame.captureStream(10);
        ctx.fillStyle = 'white';
        ctx.fillRect(0, 0, frame.width, frame.height);
        return stream;
      };
      // Denial leaves manual alternatives available.
      mockCamera(async () => {throw new DOMException('denied', 'NotAllowedError');});
      if (requests !== 0 || document.querySelector('video')) throw Error('camera started without a click');
      await click(scanButton);
      await waitFor(() => document.body.innerText.includes('Camera unavailable or permission denied'), 'camera fallback');
      if (!isEnabled(image) || card.disabled) throw Error('manual alternatives disabled');
      await click('Close camera');

      // A browser permission prompt can resolve after the scanner unmounts.
      let resolveCamera;
      mockCamera(() => new Promise(resolve => {resolveCamera = resolve;}));
      await click(scanButton);
      await waitFor(() => resolveCamera, 'pending camera permission');
      await click('Close camera');
      await waitFor(() => !document.querySelector('video'), 'camera unmounted');
      const lateStream = cameraStream();
      resolveCamera(lateStream);
      await waitFor(() => lateStream.getVideoTracks()[0].readyState === 'ended', 'late track stopped');
      const liveStream = cameraStream();
      mockCamera(async () => liveStream);
      const bitmap = await createImageBitmap(await (await fetch('/pair-smoke.png')).blob());
      ctx.imageSmoothingEnabled = false;
      const draw = () => ctx.drawImage(bitmap, 0, 0, frame.width, frame.height);
      setInput(card, '');
      await click(scanButton);
      const frames = setInterval(draw, 50);
      try {
        await waitFor(() => card.value === raw && !verify.disabled, 'live camera decoded actual QR');
        if (liveStream.getVideoTracks()[0].readyState !== 'ended' ||
            verify.checked || !save.disabled || actions.length !== 3) {
          throw Error('successful camera scan kept camera live or granted trust');
        }
      } finally {
        clearInterval(frames);
        bitmap.close();
        delete navigator.mediaDevices.getUserMedia;
      }
    }
    selectFile(new File([new Uint8Array(24)], 'invalid.png',{type:'image/png'}));
    await waitFor(()=>document.body.innerText.includes('Choose a PNG with a device pairing QR code')&&!verify.disabled, 'invalid PNG rejected');
    setInput(card, `deviceshare://pair?v=1&name=Left&addr=127.0.0.1%3A9876&sha256=${pin}`);
    verify.click();
    await waitFor(() => !save.disabled, 'verified submit enabled');
    setInput(card, card.value + '&v=1');
    await waitFor(() => save.disabled, 'modified preview reset confirmation');
    await click('Preview pairing card');
    await waitFor(() => document.body.innerText.includes('Invalid or unsupported pairing card'), 'duplicate rejected');
    if (!save.disabled || actions.length !== 3) throw Error('invalid card granted trust');
    setInput(card, `deviceshare://pair?v=1&name=Left&addr=127.0.0.1%3A9876&sha256=${pin}`);
    await click('Preview pairing card');
    await waitFor(() => document.body.innerText.includes('Card preview loaded')&&!verify.disabled, 'valid preview');
    verify.click();
    await click('Save trusted device');
    await waitFor(() => actions.length === 4, 'confirmed pair IPC');
    if (JSON.stringify(actions[3]) !== JSON.stringify(['pair', 'Left', '127.0.0.1:9876', pin])) throw Error('incorrect pair details');
    await waitFor(() => !document.querySelector('form input[placeholder^="deviceshare:"]') && !document.querySelector('input[type=radio]').checked, 'paired view settled');
    await selectPeer('Right');
    await click('Device settings');
    await click('Add favorite');
    await waitFor(() => actions.length === 5, 'favorite request');
    if (JSON.stringify(actions[4]) !== JSON.stringify(['favorite','Right','b'.repeat(64),true])) throw Error('favorite pin mismatch');
    await openClipboardTools();
    [...document.querySelectorAll('summary')].find(x=>x.textContent==='One-time clipboard sharing').click();
    await click('Clipboard');
    await click('Use clipboard text');
    await click('Offer composer text');
    await click('Pull offered text');
    const offered = await waitFor(() => [...document.querySelectorAll('.inbox-preview')].find(x=>x.textContent==='<b>offered preview</b>'), 'one-time preview');
    if (offered.querySelector('b') || JSON.stringify(actions.slice(5)) !== JSON.stringify([['offer','Right','b'.repeat(64),'sample clipboard'],['pull','Right','b'.repeat(64)]])) throw Error('incorrect one-time offer or preview');
    await click('Copy offered text');
    await waitFor(() => document.body.innerText.includes('Offered text copied.'), 'explicit copy feedback');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['copy','<b>offered preview</b>'])) throw Error('copy lost exact preview text');
    if ([...document.querySelectorAll('button')].some(x=>x.textContent==='Copy offered text')) throw Error('copied preview retained');
    await click('Offer composer text');
    await waitFor(() => document.body.innerText.includes('Last clipboard offer: Right'), 'named offer receipt');
    await click('Cancel clipboard offer');
    await waitFor(() => document.body.innerText.includes('Clipboard offer for Right cancelled.'), 'successful cancellation');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['cancel-offer', receiptB])) throw Error('replacement did not use exact latest receipt');
    await click('Offer composer text');
    await click('Cancel clipboard offer');
    await waitFor(() => document.body.innerText.includes('It may have expired, been replaced, or already been retrieved.'), 'stale offer');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['cancel-offer', receiptC])) throw Error('stale cancellation target');
    if ([...document.querySelectorAll('button')].some(x=>x.textContent==='Cancel clipboard offer')) throw Error('stale receipt still displayed');
    const readsBeforeTyped = clipboardReads, actionsBeforeTyped = actions.length;
    const fmt = document.querySelector('select[aria-label="Offer format"]');
    fmt.value = 'html'; fmt.dispatchEvent(new Event('change', {bubbles:true}));
    window.confirm = () => false;
    await click('Offer as HTML source');
    if (actions.length !== actionsBeforeTyped) throw Error('declined typed offer made a request');
    window.confirm = () => true;
    await click('Offer as HTML source');
    await waitFor(() => actions.length === actionsBeforeTyped + 1, 'confirmed typed offer');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['typed-offer','Right','b'.repeat(64),'html','sample clipboard'])) throw Error('typed offer lost selected pin or source');
    previewFixture = {format:'url', text:'https://example.test/only-preview'};
    await click('Pull offered text');
    const inertURL = await waitFor(() => [...document.querySelectorAll('.inbox-preview')].find(x=>x.textContent===previewFixture.text), 'inert URL preview');
    if (inertURL.querySelector('a') || clipboardReads !== readsBeforeTyped || actions.length !== actionsBeforeTyped + 2) throw Error('preview opened, copied, or read clipboard without a click');
    await click('Dismiss preview');
    const pngButton = 'Choose where to save offered PNG';
    await click(pngButton);
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['save-clipboard-png','Right','b'.repeat(64)])) throw Error('PNG save bridge received more than the pinned peer');
    if (document.body.innerText.includes('Offered PNG saved.')) throw Error('cancelled picker claimed a save');
    pngSaveFixture = {saved:false,preview:{format:'html', text:'<em>text fallback</em>'}};
    await click(pngButton);
    const fallback = await waitFor(() => [...document.querySelectorAll('.inbox-preview')].find(x=>x.textContent===pngSaveFixture.preview.text), 'literal text fallback');
    if (fallback.querySelector('em')) throw Error('text received during a PNG save was rendered as markup');
    pngSaveFixture = {saved:true};
    await click(pngButton);
    await waitFor(()=>document.body.innerText.includes('Offered PNG saved.'), 'PNG save acknowledgement');
    if (clipboardReads!==readsBeforeTyped || actions.slice(actionsBeforeTyped+2).some(x=>x[0]!=='save-clipboard-png')) throw Error('PNG save read, opened or copied content');
    const pngSummary=await waitFor(()=>[...document.querySelectorAll('summary')].find(x=>x.textContent==='Review offered PNG before saving'),'PNG review panel');
    pngSummary.click();
    await waitFor(()=>document.body.innerText.includes('Pulling consumes the one-time offer') &&
      document.body.innerText.includes('Normal clipboard history settings still apply.'),'one-time pull and history disclosure');
    await click('Pull and review offered PNG');
    await waitFor(()=>typeof finishPNGReview==='function','explicit PNG review');
    const pngReviewKey='local-png-review';
    if(JSON.stringify(reviewedPNGActions)!==JSON.stringify([['review','Right','b'.repeat(64)]])) throw Error('wrong review scope or implicit save');
    finishPNGReview({key:pngReviewKey,width:2,height:3,size:74,expires:new Date(Date.now()+30000).toISOString()});
    await waitFor(()=>document.body.innerText.includes('Verified PNG: 2 × 3 px, 74 bytes. No export file has been saved.'),'metadata only');
    if(reviewedPNGActions.length!==1 || document.body.innerText.includes(pngReviewKey))throw Error('implicit save or opaque key rendered');
    await click('Save verified PNG…');
    await waitFor(()=>document.body.innerText.includes('Verified PNG saved.'),'separate verified save');
    if(JSON.stringify(reviewedPNGActions.slice(0,2))!==JSON.stringify([['review','Right','b'.repeat(64)],['save',pngReviewKey]]) || clipboardReads!==readsBeforeTyped)throw Error('unexpected save request or clipboard read');
    finishPNGReview=undefined;
    await click('Pull and review offered PNG');
    await waitFor(()=>typeof finishPNGReview==='function','delayed review');
    pngSummary.click();
    await waitFor(()=>![...document.querySelectorAll('button')].some(x=>x.textContent==='Pull and review offered PNG'),'PNG review panel closed');
    finishPNGReview({key:'late-review',width:2,height:3,size:74,expires:new Date(Date.now()+30000).toISOString()});
    await waitFor(()=>reviewedPNGActions.some(x=>x[0]==='discard'&&x[1]==='late-review'),'closed review discarded');
    await click('Choose an existing PNG to offer');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['offer-clipboard-png','Right','b'.repeat(64)])) throw Error('PNG offer bridge received more than the pinned peer');
    if (document.body.innerText.includes('One-time PNG offer created')) throw Error('cancelled native PNG offer claimed success');
    pngOfferFixture = {offer_id:receiptB, expires:'2027-01-01T00:00:00Z'};
    await click('Choose an existing PNG to offer');
    await waitFor(()=>document.body.innerText.includes('One-time PNG offer created for Right.'), 'native PNG offer acknowledgement');
    await click('Cancel clipboard offer');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['cancel-offer',receiptB]) || clipboardReads!==readsBeforeTyped) throw Error('PNG offer receipt or clipboard isolation');
    await navigateUI('activity');
    const row = () => [...document.querySelectorAll('.transfer li')].find(x=>x.textContent.includes('Progress sample'));
    transfer = {id:'sending-1', status:'sending', name:'Progress sample'};
    await waitFor(row, 'old daemon sending row');
    if (row().querySelector('progress')) throw Error('invented progress for old daemon');
    transfer = {...transfer, progress:{phase:'preparing'}};
    await waitFor(()=>row()?.textContent.includes('Preparing transfer'), 'preparing phase');
    transfer = {...transfer, progress:{phase:'streaming', total_bytes:1024, streamed_bytes:512, acknowledged_bytes:128, bytes_per_second:256, eta_seconds:2}};
    await waitFor(()=>row()?.querySelector('progress')?.value===50, 'streaming phase');
    if (!row().textContent.includes('128 B confirmed') || !row().textContent.includes('2 s left to stream')) throw Error('missing distinct receipt count or estimate');
    transfer = {...transfer, progress:{...transfer.progress, streamed_bytes:1200}};
    await waitFor(()=>row()?.textContent.includes('Streaming data')&&!row().querySelector('progress'), 'invalid metric suppressed');
    transfer = {...transfer, progress:{...transfer.progress, phase:'awaiting_receipt', streamed_bytes:1024, acknowledged_bytes:1024}};
    await waitFor(()=>row()?.textContent.includes('Confirming receipt'), 'awaiting durable confirmation');
    if (row().querySelector('progress')?.value!==99 || row().textContent.includes('left to stream')) throw Error('premature progress completion or ETA');
    transfer = {...transfer, status:'complete'};
    await waitFor(()=>row()?.textContent.includes('complete')&&!row().querySelector('progress'), 'completed without stale progress');
    if (!document.querySelector('input[type=radio]').checked) throw Error('progress reset device selection');

    const setSelect = (select, value) => {
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(select, value);
      select.dispatchEvent(new Event('change', { bubbles: true }));
    };
    const clickIn = async (root, text) => {
      const button = await waitFor(() => [...root.querySelectorAll('button')].find(el => el.textContent === text && isEnabled(el) && visible(el)), text);
      button.click();
    };
    const panelBySummary = async text => {
      const details = await waitFor(() => [...document.querySelectorAll('details')].find(d => d.querySelector('summary')?.textContent === text), text);
      if(!visible(details))throw Error('panel not visible in active screen: '+text);
      if (!details.open) details.querySelector('summary').click();
      return details;
    };
    const fieldIn = (root, labelText) => {
      const label = [...root.querySelectorAll('label')].find(l => l.textContent.trim().startsWith(labelText));
      if (!label) throw Error('missing field label ' + labelText);
      return label.querySelector('input,select,textarea');
    };
    const keyEvent = (target, key, extra = {}) => target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, ...extra }));
    const noOverflow = label => {
      if (Math.max(document.documentElement.scrollWidth,document.body.scrollWidth) > document.documentElement.clientWidth + 1) throw Error('horizontal overflow: ' + label+' client='+document.documentElement.clientWidth+' scroll='+document.documentElement.scrollWidth+' body='+document.body.scrollWidth);
    };

    // Startup handoff already proved --quick-share opened the palette. Reopen
    // it explicitly to exercise close, navigation and ordering.
    await navigateUI('devices');
    await click('Quick palette');
    const initialPalette = await waitFor(() => document.querySelector('.palette'), 'palette reopened explicitly');
    if (!initialPalette.querySelector('#palette-search')) throw Error('palette search missing');
    initialPalette.querySelector('.palette-close').click();
    await waitFor(() => !document.querySelector('.palette'), 'palette close button');
    extraPeers = true;
    const leftPeer = await waitFor(() => [...document.querySelectorAll('.peer')].find(el => el.textContent.includes('Left')), 'left peer listed');
    leftPeer.querySelector('input[type=radio]').click();
    await waitFor(() => [...document.querySelectorAll('.peer')].find(el => el.textContent.includes('Left'))?.querySelector('input').checked, 'left selected');
    keyEvent(window, 'k', { metaKey: true });
    const paletteMeta = await waitFor(() => document.querySelector('.palette'), 'Meta+K opens palette');
    const optionTexts = palette => [...palette.querySelectorAll('[role=option]')].map(el => el.querySelector('.peer-label strong')?.textContent);
    await waitFor(() => paletteMeta.querySelectorAll('[role=option]').length === 3, 'palette options ready');
    if (JSON.stringify(optionTexts(paletteMeta)) !== JSON.stringify(['Right', 'Left', 'Beta'])) throw Error('palette favorite/recent/alpha order: ' + optionTexts(paletteMeta).join(','));
    const metaOptions = [...paletteMeta.querySelectorAll('[role=option]')];
    if (!metaOptions[0].textContent.includes('Favorite') || !metaOptions[1].textContent.includes('Recent')) throw Error('palette priority badges missing');
    if (!metaOptions[0].getAttribute('aria-selected')?.includes('true')) throw Error('palette initial active option');
    noOverflow('palette open');
    keyEvent(paletteMeta, 'ArrowDown');
    await waitFor(() => paletteMeta.querySelector('[role=option][aria-selected="true"]')?.textContent.includes('Left'), 'palette ArrowDown');
    keyEvent(paletteMeta, 'ArrowDown');
    await waitFor(() => paletteMeta.querySelector('[role=option][aria-selected="true"]')?.textContent.includes('Beta'), 'palette ArrowDown Beta');
    keyEvent(paletteMeta, 'ArrowUp');
    await waitFor(() => paletteMeta.querySelector('[role=option][aria-selected="true"]')?.textContent.includes('Left'), 'palette ArrowUp');
    keyEvent(paletteMeta, 'Enter');
    await waitFor(() => !document.querySelector('.palette'), 'palette Enter selects');
    await waitFor(() => document.body.innerText.includes('Destination set to Left.'), 'palette selection announcement');
    keyEvent(window, 'k', { ctrlKey: true });
    const paletteCtrl = await waitFor(() => document.querySelector('.palette'), 'Control+K opens palette');
    setInput(paletteCtrl.querySelector('#palette-search'), 'Bet');
    await waitFor(() => paletteCtrl.querySelectorAll('[role=option]').length === 1, 'palette filtering');
    keyEvent(paletteCtrl, 'Enter');
    await waitFor(() => !document.querySelector('.palette'), 'filtered palette selection');
    await waitFor(() => [...document.querySelectorAll('.peer')].find(el => el.textContent.includes('Beta'))?.querySelector('input').checked, 'Beta selected from palette');
    keyEvent(window, 'k', { metaKey: true });
    const paletteAgain = await waitFor(() => document.querySelector('.palette'), 'palette reopened for recents');
    await waitFor(() => paletteAgain.querySelectorAll('[role=option]').length === 3, 'palette updated order');
    if (JSON.stringify(optionTexts(paletteAgain)) !== JSON.stringify(['Right', 'Beta', 'Left'])) throw Error('palette recent order: ' + optionTexts(paletteAgain).join(','));
    keyEvent(paletteAgain, 'Escape');
    await waitFor(() => !document.querySelector('.palette'), 'Escape closes palette');

    let confirmAnswer = true;
    const confirms = [];
    window.confirm = message => { confirms.push(message); return confirmAnswer; };

    // Sync controls: grants, watches, dry-run preview and confirmed apply.
    await navigateUI('settings');
    const syncPanel = await panelBySummary('Sync grants, watches and dry-run');
    await waitFor(() => syncPanel.textContent.includes('No sync grants saved.'), 'sync panel loaded');
    setInput(fieldIn(syncPanel, 'New grant name'), 'docs');
    setSelect(fieldIn(syncPanel, 'New grant device'), 'Right');
    setInput(fieldIn(syncPanel, 'New grant destination folder'), '/tmp/docs');
    await clickIn(syncPanel, 'Add grant');
    await waitFor(() => syncActions.some(a => JSON.stringify(a) === JSON.stringify(['add-grant', 'docs', 'Right', '/tmp/docs'])), 'grant add action');
    await waitFor(() => syncPanel.textContent.includes('Destination folder: /tmp/docs'), 'grant displayed');
    if (!syncPanel.textContent.includes('Fingerprint: ' + 'f'.repeat(64))) throw Error('grant fingerprint not literal');
    setSelect(fieldIn(syncPanel, 'Watch device'), 'Right');
    const watchGrantSelect = fieldIn(syncPanel, 'Watch grant');
    await waitFor(() => [...watchGrantSelect.options].some(o => o.value === 'docs'), 'watch grant option');
    setSelect(watchGrantSelect, 'docs');
    setInput(fieldIn(syncPanel, 'Watch source folder'), '/tmp/source');
    setInput(fieldIn(syncPanel, 'Watch interval (seconds)'), '120');
    await clickIn(syncPanel, 'Start watch');
    await waitFor(() => syncActions.some(a => JSON.stringify(a) === JSON.stringify(['add-watch', 'Right', 'docs', '/tmp/source', 120])), 'watch add action');
    await waitFor(() => syncPanel.textContent.includes('Interval: 120 seconds · Status: Active'), 'watch listed');
    await clickIn(syncPanel, 'Pause watch');
    await waitFor(() => syncPanel.textContent.includes('Status: Paused'), 'watch paused');
    if (!syncActions.some(a => a[0] === 'watch-action' && a[2] === 'pause')) throw Error('pause action missing');
    await clickIn(syncPanel, 'Resume watch');
    await waitFor(() => syncPanel.textContent.includes('Status: Active'), 'watch resumed');
    if (!syncActions.some(a => a[0] === 'watch-action' && a[2] === 'resume')) throw Error('resume action missing');
    confirmAnswer = false;
    let actionCount = syncActions.length;
    await clickIn(syncPanel, 'Remove watch');
    await new Promise(resolve => setTimeout(resolve, 80));
    if (syncActions.length !== actionCount) throw Error('remove watch ran without confirmation');
    confirmAnswer = true;
    await clickIn(syncPanel, 'Remove watch');
    await waitFor(() => syncActions.some(a => a[0] === 'watch-action' && a[2] === 'remove'), 'watch remove action');
    await waitFor(() => syncPanel.textContent.includes('No sync watches saved.'), 'watch removed');
    setSelect(fieldIn(syncPanel, 'Sync device'), 'Right');
    const syncGrantSelect = fieldIn(syncPanel, 'Sync grant');
    setSelect(syncGrantSelect, 'docs');
    setInput(fieldIn(syncPanel, 'Sync source folder'), '/tmp/source');
    await clickIn(syncPanel, 'Preview sync (dry run)');
    await waitFor(() => syncActions.some(a => JSON.stringify(a) === JSON.stringify(['sync', 'Right', 'docs', '/tmp/source', true])), 'dry-run action');
    await waitFor(() => syncPanel.textContent.includes('Dry-run preview: docs → Right') && syncPanel.textContent.includes('notes/a.txt') && syncPanel.textContent.includes('create') && syncPanel.textContent.includes('Transmitted bytes: 12'), 'dry-run result literal');
    confirmAnswer = false;
    actionCount = syncActions.length;
    await clickIn(syncPanel, 'Apply sync');
    await new Promise(resolve => setTimeout(resolve, 80));
    if (syncActions.length !== actionCount) throw Error('apply sync ran without confirmation');
    if (!confirms.at(-1)?.includes('Files will be written on the remote device')) throw Error('apply confirmation wording');
    confirmAnswer = true;
    await clickIn(syncPanel, 'Apply sync');
    await waitFor(() => syncActions.some(a => JSON.stringify(a) === JSON.stringify(['sync', 'Right', 'docs', '/tmp/source', false])), 'apply action');
    await waitFor(() => syncPanel.textContent.includes('Applied sync: docs → Right') && syncPanel.textContent.includes('update') && syncPanel.textContent.includes('Transmitted bytes: 20'), 'apply result literal');
    confirmAnswer = false;
    actionCount = syncActions.length;
    await clickIn(syncPanel, 'Revoke');
    await new Promise(resolve => setTimeout(resolve, 80));
    if (syncActions.length !== actionCount) throw Error('revoke ran without confirmation');
    confirmAnswer = true;
    await clickIn(syncPanel, 'Revoke');
    await waitFor(() => syncActions.some(a => JSON.stringify(a) === JSON.stringify(['revoke-grant', 'docs'])), 'grant revoke action');
    await waitFor(() => syncPanel.textContent.includes('No sync grants saved.'), 'grant revoked');

    // Receiving settings: validate before IPC, save raw partials, display saved state.
    const recvPanel = await panelBySummary('Receiving and conflict settings');
    await waitFor(() => recvPanel.querySelector('.saved-state')?.textContent.includes('Saved conflict policy: reject'), 'config loaded');
    setSelect(fieldIn(recvPanel, 'Conflict policy'), 'rename');
    setInput(fieldIn(recvPanel, 'Default receiving dir'), 'relative/path');
    const preserveTimes = fieldIn(recvPanel, 'Preserve modification times');
    preserveTimes.click();
    await clickIn(recvPanel, 'Save receiving settings');
    await waitFor(() => recvPanel.querySelector('[role=alert]')?.textContent.includes('must be an absolute folder path'), 'receiving path validation');
    if (configUpdates.length !== 0) throw Error('invalid receiving config sent to daemon');
    setInput(fieldIn(recvPanel, 'Default receiving dir'), '/tmp/incoming');
    await clickIn(recvPanel, 'Save receiving settings');
    await waitFor(() => configUpdates.length === 1, 'receiving config saved');
    const receivingPatch = JSON.parse(configUpdates[0]);
    if (JSON.stringify(receivingPatch) !== JSON.stringify({ receiving: { conflict_policy: 'rename', default_dir: '/tmp/incoming', preserve_times: true, preserve_permissions: false } })) throw Error('unexpected receiving partial: ' + configUpdates[0]);
    await waitFor(() => recvPanel.querySelector('.saved-state')?.textContent.includes('Saved conflict policy: rename') && recvPanel.querySelector('.saved-state')?.textContent.includes('/tmp/incoming') && recvPanel.querySelector('.saved-state')?.textContent.includes('Preserve times: on'), 'saved receiving state shown');
    const rightDir = recvPanel.querySelector('input[aria-label="Receiving dir for Right"]');
    if (!rightDir) throw Error('per-peer receiving field missing');
    setInput(rightDir, 'relative');
    const saveRight = recvPanel.querySelector('button[aria-label="Save receiving folder for Right"]');
    saveRight.click();
    await waitFor(() => recvPanel.querySelector('[role=alert]')?.textContent.includes('Receiving dir for Right must be an absolute folder path'), 'per-peer validation');
    if (configUpdates.length !== 1) throw Error('invalid per-peer config sent to daemon');
    setInput(rightDir, '/tmp/right');
    saveRight.click();
    await waitFor(() => configUpdates.length === 2, 'per-peer config saved');
    if (JSON.stringify(JSON.parse(configUpdates[1])) !== JSON.stringify({ per_peer: { Right: { receiving_dir: '/tmp/right' } } })) throw Error('unexpected per-peer partial: ' + configUpdates[1]);
    await waitFor(() => recvPanel.querySelector('.saved-state')?.textContent.includes('Right=/tmp/right'), 'saved per-peer state shown');
    const approvalToggle=fieldIn(recvPanel,'Require approval by default for incoming items from trusted devices');
    approvalToggle.click();
    await clickIn(recvPanel,'Save receiving settings');
    await waitFor(()=>configUpdates.length===3&&JSON.parse(configUpdates[2]).receiving.require_approval===true&&recvPanel.querySelector('.saved-state')?.textContent.includes('Default incoming approvals: on'),'incoming approval enabled');
    approvalToggle.click();
    confirmAnswer=false;
    await clickIn(recvPanel,'Save receiving settings');
    await new Promise(resolve=>setTimeout(resolve,80));
    if(configUpdates.length!==3)throw Error('disabled incoming approval without confirmation');
    confirmAnswer=true;
    // Keep mode enabled for request review fixture.
    approvalToggle.click();
    if(incomingReads!==0||incomingDecisions.length)throw Error('incoming requests loaded or changed before panel opened');
    await navigateUI('inbox');
    const incomingPanel=await panelBySummary('Incoming transfer requests');
    await waitFor(()=>incomingPanel.textContent.includes('9007199254740993 bytes')&&incomingPanel.textContent.includes('Replace policy permits overwriting')&&incomingPanel.textContent.includes('b'.repeat(64)),'exact incoming metadata review');
    await clickIn(incomingPanel,'Review and approve');
    await waitFor(()=>incomingPanel.textContent.includes('Decision cancelled.')&&incomingDecisions.length===1,'incoming approval cancel');
    incomingDecisionAnswer=true;
    await clickIn(incomingPanel,'Review and approve');
    await waitFor(()=>incomingPanel.textContent.includes('Delivery is not yet confirmed.')&&incomingDecisions.length===2,'exact approval receipt');
    if(JSON.stringify(incomingDecisions[1])!==JSON.stringify([incomingFixture.id,'approve']))throw Error('approval supplied unexpected metadata or decision');
    await clickIn(incomingPanel,'Reload incoming requests');
    await waitFor(()=>incomingPanel.textContent.includes('(approved)'),'approved request shown after reload');
    await clickIn(incomingPanel,'Review and decline');
    await waitFor(()=>incomingPanel.textContent.includes('Declined this exact request.')&&incomingDecisions.length===3,'exact decline receipt');
    if(JSON.stringify(incomingDecisions[2])!==JSON.stringify([incomingFixture.id,'decline']))throw Error('decline supplied unexpected metadata or decision');


    await navigateUI('settings');
    const peerPolicyPanel=await panelBySummary('Per-device incoming approval policies');
    if(peerPolicyReads||peerPolicyCalls.length)throw Error('per-device policy auto-loaded or changed');
    await clickIn(peerPolicyPanel,'Load per-device approval policies');
    await waitFor(()=>peerPolicyPanel.textContent.includes('Current: inherit')&&peerPolicyPanel.textContent.includes('b'.repeat(64)),'exact peer policy loaded');
    const mode=peerPolicyPanel.querySelector('select');
    setSelect(mode,'manual');
    await clickIn(peerPolicyPanel,'Review policy change');
    await waitFor(()=>peerPolicyPanel.textContent.includes('Policy change cancelled.')&&peerPolicyCalls.length===1,'peer policy cancel');
    peerPolicyAnswer=true;
    await clickIn(peerPolicyPanel,'Review policy change');
    await waitFor(()=>peerPolicyPanel.textContent.includes('Exact incoming approval policy saved.')&&peerPolicyCalls.length===2,'peer policy receipt');
    if(JSON.stringify(peerPolicyCalls[1])!==JSON.stringify(['Right','b'.repeat(64),'a'.repeat(64),'inherit','manual']))throw Error('peer policy did not carry exact identity, revision and modes');
    await clickIn(peerPolicyPanel,'Load per-device approval policies');
    await waitFor(()=>peerPolicyPanel.textContent.includes('Current: manual')&&peerPolicyPanel.textContent.includes('Manual approval'),'saved effective peer policy reloaded');



    // Diagnostics: daemon status, peer preferred/fallback routes, doctor tools, platform.
    const diagPanel = await panelBySummary('Network diagnostics and device details');
    await waitFor(() => diagPanel.textContent.includes('127.0.0.1:3456') && diagPanel.textContent.includes('rsync'), 'diagnostics loaded');
    const diagText = diagPanel.textContent;
    for (const expected of ['0.1.0-dev', '9.9.9', '/tmp/state', 'linux/arm64', 'Local fixture', 'a'.repeat(64), 'Preferred route: 127.0.0.1:3456', 'Fallback routes: 192.168.1.5:42000', 'Daemon reachableYes']) {
      if (!diagText.includes(expected)) throw Error('diagnostics missing ' + expected);
    }
    if (![...diagPanel.querySelectorAll('.tools-list li')].some(li => li.querySelector('code')?.textContent === 'rsync' && li.textContent.includes('Available')) ||
        ![...diagPanel.querySelectorAll('.tools-list li')].some(li => li.querySelector('code')?.textContent === 'scp' && li.textContent.includes('Not found')) ||
        diagPanel.querySelectorAll('.tools-list li').length !== 6) throw Error('doctor tool list mismatch');
    const callsBeforeRefresh = diagCalls;
    await clickIn(diagPanel, 'Refresh diagnostics');
    await waitFor(() => diagCalls === callsBeforeRefresh + 1, 'diagnostics refresh');

    // Native helpers: opt-in notifications, reveal inbox item, per-user login launch.
    const nativePanel = await panelBySummary('Notifications, file manager and login launch');
    await waitFor(() => nativePanel.textContent.includes('Install login launch'), 'autostart status loaded');
    if (autostartCalls.length !== 0) throw Error('autostart changed without opt-in');
    if (!nativePanel.textContent.includes('does not register a system-wide hotkey') || !nativePanel.textContent.includes('--quick-share')) throw Error('hotkey limitation docs missing in UI');
    const notifyLabel = [...nativePanel.querySelectorAll('label')].find(l => l.textContent.includes('Show desktop notifications'));
    const notifyToggle = notifyLabel.querySelector('input[type=checkbox]');
    if (!notifyToggle.checked) throw Error('notifications off by default');
    notifyToggle.click();
    await waitFor(() => localStorage.getItem('device-share-notifications') === '0', 'notifications turned off');
    notifyToggle.click();
    await waitFor(() => localStorage.getItem('device-share-notifications') === '1', 'notification opt-in persisted');
    inboxItems.push({ kind: 'text', path: 'inbox/note1', name: 'New note', sender: 'Left' });
    await waitFor(() => notifyCalls.length === 1, 'new inbox item notification');
    if (JSON.stringify(notifyCalls[0]) !== JSON.stringify(['New item received', 'New note from Left (text)'])) throw Error('unexpected notification text: ' + JSON.stringify(notifyCalls[0]));
    await waitFor(() => nativePanel.textContent.includes('Desktop notification requested for New note.'), 'notification status message');
    await navigateUI('inbox');
    const noteRow = await waitFor(() => [...document.querySelectorAll('.transfer li')].find(li => li.textContent.includes('New note')), 'new inbox row');
    await clickIn(noteRow, 'Reveal in folder');
    await waitFor(() => revealCalls.includes('inbox/note1'), 'reveal inbox action');
    await waitFor(() => document.body.innerText.includes('Revealed received item in the file manager.'), 'reveal announcement');
    await navigateUI('settings');
    notifyToggle.click();
    await waitFor(() => localStorage.getItem('device-share-notifications') === '0', 'notification opt-out persisted');
    inboxItems.push({ kind: 'text', path: 'inbox/note2', name: 'Second note' });
    await navigateUI('inbox');
    await waitFor(() => [...document.querySelectorAll('.transfer li')].some(li => li.textContent.includes('Second note')), 'second inbox row polled');
    await navigateUI('settings');
    if (notifyCalls.length !== 1) throw Error('notification sent while opt-in was off');
    const installButton = await waitFor(() => [...nativePanel.querySelectorAll('button')].find(el => el.textContent === 'Install login launch' && isEnabled(el)), 'install login launch');
    confirmAnswer = false;
    installButton.click();
    await new Promise(resolve => setTimeout(resolve, 80));
    if (autostartCalls.length !== 0) throw Error('autostart installed without confirmation');
    confirmAnswer = true;
    installButton.click();
    await waitFor(() => autostartCalls.includes('install') && nativePanel.textContent.includes('Remove login launch'), 'autostart installed');
    if (!confirms.at(-1)?.includes('/tmp/home/Library/LaunchAgents/deviceshare.desktop.plist')) throw Error('autostart confirmation missing path');
    if (!nativePanel.textContent.includes('/tmp/home/Library/LaunchAgents/deviceshare.desktop.plist')) throw Error('autostart path not displayed');
    await clickIn(nativePanel, 'Remove login launch');
    await waitFor(() => autostartCalls.includes('remove') && nativePanel.textContent.includes('Install login launch'), 'autostart removed');

    await openClipboardTools();
    const history = await panelBySummary('Saved clipboard history');
    const historyReadCount = clipboardReads, historyActionCount = actions.length;
    if (historyCalls) throw Error('opened history automatically');
    await clickIn(history,'Load saved history');
    await waitFor(()=>history.textContent.includes('Clipboard history is off.'),'history disabled');
    if (history.textContent.includes('stray-while-off')) throw Error('disabled history displayed a row');
    loadedHistory = {enabled:true,entries:[]};
    await clickIn(history,'Reload saved history');
    await waitFor(()=>history.textContent.includes('No saved clipboard entries.'),'history empty');
    loadedHistory = {enabled:true,entries:[{peer:'history-fixture',format:'html',size:22,received:'2026-12-21T00:00:00Z',preview:'<b>saved excerpt</b>',digest:'raw-digest',removal_key:'local-1'},
      {peer:'remove-fixture',format:'png',size:44,received:'2026-12-21T00:00:01Z',removal_key:'local-2'}]};
    await clickIn(history,'Reload saved history');
    await waitFor(()=>history.textContent.includes('history-fixture'),'history metadata');
    if (history.textContent.includes('saved excerpt</b>') || history.textContent.includes('raw-digest')) throw Error('history leaked before reveal');
    await clickIn(history,'Reveal saved excerpt');
    const excerpt=await waitFor(()=>history.querySelector('pre'),'history excerpt');
    if (excerpt.textContent!=='<b>saved excerpt</b>' || excerpt.querySelector('b,a') || clipboardReads!==historyReadCount || actions.length!==historyActionCount) throw Error('history performed an implicit action');
    let afterNativeRemove;
    const removalRow=await waitFor(()=>[...history.querySelectorAll('li')].find(row=>row.textContent.includes('remove-fixture')),'single removable row');
    removeHistoryFixture=()=>new Promise(resolve=>{afterNativeRemove=resolve;});
    if(removeHistoryArgs.length) throw Error('history entry removed automatically');
    await clickIn(removalRow,'Remove saved entry…');
    await waitFor(()=>typeof afterNativeRemove==='function','native entry confirmation');
    if(JSON.stringify(removeHistoryArgs)!=='[["local-2"]]' || history.querySelector('pre') || clearHistoryArgs.length) throw Error('wrong bridge arguments or clear-all was used');
    afterNativeRemove({removed:false});
    await waitFor(()=>[...removalRow.querySelectorAll('button')].some(b=>!b.disabled),'removal cancelled');
    if(!history.textContent.includes('remove-fixture') || history.textContent.includes('entry removed.')) throw Error('cancel changed the row');
    removeHistoryFixture=()=>Promise.resolve({removed:true});
    await clickIn(removalRow,'Remove saved entry…');
    await waitFor(()=>history.textContent.includes('Saved clipboard entry removed.'),'native single deletion verified');
    if(history.textContent.includes('remove-fixture') || !history.textContent.includes('history-fixture') ||
       JSON.stringify(removeHistoryArgs)!=='[["local-2"],["local-2"]]' || clearHistoryArgs.length ||
       clipboardReads!==historyReadCount || actions.length!==historyActionCount) throw Error('entry removal touched unselected history or the clipboard');
    let afterNativeClear;
    clearHistoryFixture = () => new Promise(resolve=>{afterNativeClear=resolve;});
    if(clearHistoryArgs.length) throw Error('history was automatically cleared');
    await clickIn(history,'Clear saved history…');
    await waitFor(()=>typeof afterNativeClear==='function','native history confirmation');
    if (JSON.stringify(clearHistoryArgs)!=='[[]]' || history.querySelector('pre')) throw Error('native clear received history data or left a visible preview');
    afterNativeClear({cleared:false,deleted:0});
    await waitFor(()=>[...history.querySelectorAll('button')].some(b=>b.textContent==='Clear saved history…'&&!b.disabled),'clear cancelled');
    if (!history.textContent.includes('history-fixture') || history.textContent.includes('history cleared.')) throw Error('declined clear changed stored history');
    await clickIn(history,'Reveal saved excerpt');
    clearHistoryFixture=()=>Promise.resolve({cleared:true,deleted:1});
    await clickIn(history,'Clear saved history…');
    await waitFor(()=>history.textContent.includes('Saved clipboard history cleared.'),'native clear verified');
    if(history.querySelector('pre') || history.textContent.includes('history-fixture')) throw Error('cleared history left stale excerpts');
    await clickIn(history,'Load saved history');
    await waitFor(()=>history.textContent.includes('history-fixture'),'test history prepared for stale checks');
    afterNativeClear=undefined;
    clearHistoryFixture=()=>new Promise(resolve=>{afterNativeClear=resolve;});
    await clickIn(history,'Clear saved history…');
    await waitFor(()=>typeof afterNativeClear==='function','clear waiting before reopen');
    history.querySelector('summary').click();
    history.querySelector('summary').click();
    const blockedLoad=await waitFor(()=>history.querySelector('button')?.textContent==='Load saved history'&&history.querySelector('button'),'load after reopen');
    if(!blockedLoad.disabled) throw Error('reload could race pending clear');
    loadedHistory={enabled:true,entries:[]};
    afterNativeClear({cleared:true,deleted:1});
    await waitFor(()=>!blockedLoad.disabled,'clear resolved after reopen');
    if(history.textContent.includes('saved excerpt')||clipboardReads!==historyReadCount||actions.length!==historyActionCount) throw Error('clear leaked old content or used the OS clipboard');
    loadedHistory={enabled:true,entries:[{peer:'history-fixture',format:'text',size:8,received:'2026-12-21T00:00:00Z',preview:'stale fixture'}]};
    delayHistory=true;
    await clickIn(history,'Load saved history');
    await waitFor(()=>pendingHistory,'history request waiting');
    history.querySelector('summary').click();
    await waitFor(()=>!history.open && !history.querySelector('pre'),'history closed');
    pendingHistory(clone(loadedHistory));delayHistory=false;
    history.querySelector('summary').click();
    await waitFor(()=>history.querySelector('button')?.textContent==='Load saved history','history close forgets results');
    if (history.textContent.includes('history-fixture')) throw Error('late history response repopulated closed panel');
    failHistory=true;
    await clickIn(history,'Load saved history');
    await waitFor(()=>history.textContent.includes('Saved clipboard history is unavailable.'),'history generic failure');
    if (history.textContent.includes('raw-daemon-secret')) throw Error('history leaked raw failure');
    history.querySelector('summary').click();

    await navigateUI('inbox');
    const requests = await panelBySummary('Clipboard file requests');
    if(requestLoads || approvalArgs.length) throw Error('file requests were loaded or acted on automatically');
    await clickIn(requests,'Load file requests');
    await waitFor(()=>requests.textContent.includes('fixture.bin') && requestLoads===1,'file request loaded');
    await clickIn(requests,'Choose and review file');
    await waitFor(()=>approvalArgs.length===1,'native approval requested');
    if(JSON.stringify(approvalArgs[0])!==JSON.stringify(['APPROVALFIXTUREABCDEF'])) throw Error('file approval exposed additional inputs');
    const activeChoice=[...requests.querySelectorAll('button')].find(b=>b.textContent==='Choose and review file');
    if(!activeChoice.disabled) throw Error('parallel file approval possible');
    approveResult({queued:false});
    await waitFor(()=>requests.textContent.includes('No file was queued.'),'declined or canceled file request');
    await clickIn(requests,'Choose and review file');
    await waitFor(()=>approvalArgs.length===2,'explicit file approval attempt');
    approveResult({queued:true,transfer_id:'a'.repeat(64)});
    await waitFor(()=>requests.textContent.includes('Queued for sending. Not yet delivered.'),'file queued receipt');
    requests.querySelector('summary').click();

    const dismissalKey='a'.repeat(64)+'-'+'b'.repeat(64)+'-0';
    const dismissalDigest='d'.repeat(64);
    inboxItems.push({kind:'file',path:'inbox/dismiss-fixture',name:'Dismiss fixture',transfer_key:dismissalKey,digest:dismissalDigest,sender:'Right'});
    await navigateUI('inbox');
    await waitFor(()=>document.body.innerText.includes('Dismiss fixture'),'dismissible exact inbox row');
    await click('Hide inbox record');
    await waitFor(()=>document.body.innerText.includes('No inbox record was hidden.')&&inboxDismissCalls.length===1,'dismissal cancelled');
    if(!document.body.innerText.includes('Dismiss fixture'))throw Error('cancel removed inbox row');
    inboxDismissAnswer=true;
    await click('Hide inbox record');
    await waitFor(()=>!document.body.innerText.includes('Dismiss fixture')&&document.body.innerText.includes('Stored bytes and the completed transfer receipt remain.')&&inboxDismissCalls.length===2,'exact inbox dismissal');
    if(JSON.stringify(inboxDismissCalls[1])!==JSON.stringify([dismissalKey,dismissalDigest]))throw Error('dismissal passed unexpected path or fields');
    if(archiveReads||restoreCalls.length)throw Error('archive loaded or restored without opening');
    const archivePanel=await panelBySummary('Archived inbox receipts');
    await waitFor(()=>archivePanel.textContent.includes('Dismiss fixture')&&archivePanel.textContent.includes('9007199254740993 bytes'),'archive metadata list');
    if(archivePanel.textContent.includes('inbox/dismiss-fixture')||archivePanel.textContent.includes('Reveal in folder')||archivePanel.textContent.includes('Save as'))throw Error('archive exposed filesystem operations');
    await clickIn(archivePanel,'Review and restore receipt');
    await waitFor(()=>archivePanel.textContent.includes('Restoration cancelled.')&&restoreCalls.length===1,'restore native cancellation');
    restoreAnswer=true;
    await clickIn(archivePanel,'Review and restore receipt');
    await waitFor(()=>archivePanel.textContent.includes('Receipt visibility restored.')&&archivePanel.textContent.includes('No archived receipts.')&&restoreCalls.length===2,'exact receipt restored');
    if(JSON.stringify(restoreCalls[1])!==JSON.stringify([dismissalKey,dismissalDigest]))throw Error('restore passed unexpected path or fields');
    await waitFor(()=>[...document.querySelectorAll('.activity .transfer > li')].some(el=>el.textContent.includes('Dismiss fixture')),'restored inbox receipt visible');
    archivePanel.querySelector('summary').click();


    const forwardKey='a'.repeat(64)+'-'+'b'.repeat(64)+'-1';
    const forwardDigest='e'.repeat(64);
    inboxItems.push({kind:'file',path:'inbox/forward-fixture',name:'Forward fixture',transfer_key:forwardKey,digest:forwardDigest,size:18,sender:'Left'});
    await click('Choose device');
    const forwardOption=await waitFor(()=>[...document.querySelectorAll('.palette [role=option]')].find(el=>el.textContent.includes('Right')),'forward target');
    forwardOption.click();
    await waitFor(()=>document.body.innerText.includes('Forward fixture')&&[...document.querySelectorAll('button')].some(b=>b.textContent==='Forward to Right'),'eligible exact forward');
    if(inboxForwardCalls.length)throw Error('selecting device forwarded automatically');
    await click('Forward to Right');
    await waitFor(()=>document.body.innerText.includes('No forward queued.')&&inboxForwardCalls.length===1,'forward cancelled');
    inboxForwardAnswer=true;
    await click('Forward to Right');
    await waitFor(()=>document.body.innerText.includes('Original remains; delivery is not yet confirmed.')&&inboxForwardCalls.length===2,'forward queued');
    if(JSON.stringify(inboxForwardCalls[1])!==JSON.stringify([forwardKey,forwardDigest,'Right','b'.repeat(64)]))throw Error('forward lost exact source and destination pin');
    await navigateUI('inbox');
    await waitFor(()=>document.body.innerText.includes('Forward fixture'),'original remains in inbox');

    // Scoped draft source: no active system clipboard watcher, no synthetic
    // copy events, no retargeting. CDP provides a real trusted key below; the
    // test prevents Chromium's default clipboard write.
    await selectPeer('Right');
    await openClipboardTools();
    const sourcePanel=await panelBySummary('Automatic draft offers');
    const sourceReads=clipboardReads;
    await clickIn(sourcePanel,'Review and enable policy…');
    await waitFor(()=>document.body.innerText.includes('Automatic policy unchanged.'),'declined native policy confirmation');
    if(draftSourceActions.length || JSON.stringify(draftPolicyActions)!==JSON.stringify([['enable','Right','b'.repeat(64)]]) || clipboardReads!==sourceReads)throw Error('policy review started draft source or read clipboard');
    draftEnableState='enabled';
    await clickIn(sourcePanel,'Review and enable policy…');
    await waitFor(()=>document.body.innerText.includes('Automatic policy enabled for Right. Start draft copy offers separately.'),'verified policy setup');
    if(draftSourceActions.length || draftPolicyActions.length!==2 || clipboardReads!==sourceReads)throw Error('policy enable implicitly started draft copy source');
    confirmAnswer=false;
    await clickIn(sourcePanel,'Start draft copy offers');
    if(draftSourceActions.length)throw Error('draft source started without confirmation');
    confirmAnswer=true;
    await clickIn(sourcePanel,'Start draft copy offers');
    await waitFor(()=>document.body.innerText.includes('No system clipboard monitoring.'),'draft active indicator');
    if(JSON.stringify(draftSourceActions)!==JSON.stringify([['start','Right','b'.repeat(64)]]) || !confirms.at(-1).includes('b'.repeat(64)))throw Error('draft source target not exactly reviewed');
    const draft=await waitFor(()=>document.querySelector('.text-zone textarea'),'owned draft');
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(draft,'before literal after');
    draft.dispatchEvent(new Event('input',{bubbles:true}));
    await waitFor(()=>draft.value==='before literal after','draft text');
    draft.focus();draft.setSelectionRange(7,14);
    draft.addEventListener('copy',e=>e.preventDefault(),true);
    draft.dispatchEvent(new ClipboardEvent('copy',{bubbles:true,cancelable:true}));
    await new Promise(resolve=>setTimeout(resolve,100));
    if(draftSourceActions.length!==1 || clipboardReads!==sourceReads)throw Error('synthetic event, typing, or idle captured text');
    document.body.dataset.qa='copy-draft';
    await waitFor(()=>draftSourceActions.some(a=>a[0]==='offer'),'trusted draft copy');
    if(JSON.stringify(draftSourceActions.at(-1))!==JSON.stringify(['offer','draft-session-fixture','literal']) || clipboardReads!==sourceReads)throw Error('selected literal not isolated from global clipboard');
    await waitFor(()=>document.body.innerText.includes('Copied draft offered once to Right.'),'draft offer receipt');
    await click('Files');
    await waitFor(()=>draftSourceActions.some(a=>a[0]==='stop')&&!document.body.innerText.includes('Stop draft offers'),'draft source stopped on mode change');
    if(JSON.stringify(draftSourceActions.at(-1))!==JSON.stringify(['stop','draft-session-fixture']) || clipboardReads!==sourceReads)throw Error('draft stop used wrong session or read clipboard');
    const sourceAgain=await panelBySummary('Automatic draft offers');
    await clickIn(sourceAgain,'Start draft copy offers');
    await waitFor(()=>document.body.innerText.includes('Stop draft offers'),'draft source restarted explicitly');
    await click('Review and pause policy…');
    await waitFor(()=>document.body.innerText.includes('Automatic policy paused for Right.')&&!document.body.innerText.includes('Stop draft offers'),'reviewed pause ended source');
    if(JSON.stringify(draftPolicyActions.at(-1))!==JSON.stringify(['pause','Right','b'.repeat(64)]) || JSON.stringify(draftSourceActions.at(-1))!==JSON.stringify(['stop','draft-session-fixture']) || clipboardReads!==sourceReads)throw Error('pause changed wrong target or read clipboard');


    // Separate delivery mode requires native opt-in, not the ordinary draft
    // choice. Actual trusted copy events (default OS write prevented by the
    // isolated fixture) cover confirmed vs unknown/manual fallback receipts.
    const deliveryPanel=await panelBySummary('Automatic draft offers');
    await clickIn(deliveryPanel,'Review and enable policy…');
    await waitFor(()=>document.body.innerText.includes('Automatic policy enabled for Right.'),'delivery policy ready');
    await clickIn(deliveryPanel,'Review and start app-inbox delivery…');
    await waitFor(()=>document.body.innerText.includes('Draft delivery not started.'),'declined delivery session');
    if(document.body.innerText.includes('Stop draft offers')||JSON.stringify(draftSourceActions.at(-1))!==JSON.stringify(['start-delivery','Right','b'.repeat(64)]))throw Error('declined delivery started or wrong pin');
    deliveryAccepted=true;
    await clickIn(deliveryPanel,'Review and start app-inbox delivery…');
    await waitFor(()=>document.body.innerText.includes('opted-in application inbox'),'separate delivery session');
    const deliveryDraft=await waitFor(()=>document.querySelector('.text-zone textarea'),'delivery draft');
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(deliveryDraft,'before delivered after');
    deliveryDraft.dispatchEvent(new Event('input',{bubbles:true}));deliveryDraft.focus();deliveryDraft.setSelectionRange(7,16);
    deliveryDraft.addEventListener('copy',e=>e.preventDefault(),true);
    document.body.dataset.qa='copy-draft-delivered';
    await waitFor(()=>document.body.innerText.includes('Draft delivered to Right’s volatile application inbox.'),'confirmed app inbox delivery');
    if(JSON.stringify(draftSourceActions.at(-1))!==JSON.stringify(['offer','delivery-session-fixture','delivered'])||document.body.innerText.includes('Last clipboard offer: Right')||clipboardReads!==sourceReads)throw Error('confirmed delivery presented a pending or wrong offer');
    await waitFor(()=>[...document.querySelectorAll('button')].find(b=>b.textContent==='Stop draft offers'&&!b.disabled),'confirmed copy completed');
    deliveryState='not_confirmed';
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(deliveryDraft,'before uncertain after');
    deliveryDraft.dispatchEvent(new Event('input',{bubbles:true}));deliveryDraft.focus();deliveryDraft.setSelectionRange(7,16);
    document.body.dataset.qa='copy-draft-unconfirmed';
    await waitFor(()=>document.body.innerText.includes('Automatic delivery not confirmed.')&&document.body.innerText.includes('Last clipboard offer: Right'),'unknown delivery remains manual offer');
    if(JSON.stringify(draftSourceActions.at(-1))!==JSON.stringify(['offer','delivery-session-fixture','uncertain'])||clipboardReads!==sourceReads)throw Error('unconfirmed delivery lost reviewed source');
    await click('Stop draft offers');
    await waitFor(()=>!document.body.innerText.includes('Stop draft offers'),'delivery session stopped');

    // Receiver metadata-only view, separate native exact-sender consent,
    // literal reveal, explicit checked copy, exact clear and pause.
    if(sourceInboxStatusCalls||sourceInboxActions.length)throw Error('opened app inbox or source text automatically');
    const inboxSourcePanel=await panelBySummary('Application text inbox');
    await waitFor(()=>inboxSourcePanel.textContent.includes('Application inbox is off.'),'app inbox default off');
    await clickIn(inboxSourcePanel,'Review and enable text inbox…');
    await waitFor(()=>inboxSourcePanel.textContent.includes('Application inbox unchanged.'),'declined receive consent');
    if(JSON.stringify(sourceInboxActions.at(-1))!==JSON.stringify(['enable','Right','b'.repeat(64)]))throw Error('wrong exact receiving sender');
    sourceInboxAccept=true;
    await clickIn(inboxSourcePanel,'Review and enable text inbox…');
    await waitFor(()=>inboxSourcePanel.textContent.includes('Receiving from Right'),'receiving enabled');
    const appGen='1'.repeat(64),appDigest='2'.repeat(64),sourceLiteral='<b>app inbox literal</b>';
    sourceInboxCurrent={generation:appGen,digest:appDigest,format:'text',size:24,received:new Date().toISOString(),expires:new Date(Date.now()+60000).toISOString()};
    await clickIn(inboxSourcePanel,'Refresh app inbox');
    await waitFor(()=>inboxSourcePanel.textContent.includes('Latest text'),'latest application inbox metadata');
    if(inboxSourcePanel.textContent.includes(sourceLiteral)||sourceInboxActions.some(a=>a[0]==='read'||a[0]==='copy'))throw Error('application inbox implicitly read or copied text');
    await clickIn(inboxSourcePanel,'Reveal app inbox text');
    const sourcePreview=await waitFor(()=>inboxSourcePanel.querySelector('pre'),'literal app inbox preview');
    if(sourcePreview.textContent!==sourceLiteral||sourcePreview.querySelector('b,a')||JSON.stringify(sourceInboxActions.at(-1))!==JSON.stringify(['read','Right','b'.repeat(64),appGen]))throw Error('wrong literal exact preview');
    if(sourceInboxActions.some(a=>a[0]==='copy'))throw Error('review automatically copied');
    await clickIn(inboxSourcePanel,'Copy reviewed app inbox text');
    await waitFor(()=>inboxSourcePanel.textContent.includes('Reviewed app inbox text copied'),'explicit checked copy');
    if(JSON.stringify(sourceInboxActions.at(-1))!==JSON.stringify(['copy','Right','b'.repeat(64),appGen,appDigest]))throw Error('copy lost exact generation/digest');
    const secondGen='3'.repeat(64);
    sourceInboxCurrent={...sourceInboxCurrent,generation:secondGen,digest:'4'.repeat(64)};
    await clickIn(inboxSourcePanel,'Refresh app inbox');
    await waitFor(()=>!inboxSourcePanel.querySelector('pre'),'replacement clears old revealed text');
    await clickIn(inboxSourcePanel,'Review and clear app inbox item…');
    await waitFor(()=>inboxSourcePanel.textContent.includes('Exact volatile item cleared.'),'exact clear');
    if(JSON.stringify(sourceInboxActions.at(-1))!==JSON.stringify(['clear','Right','b'.repeat(64),secondGen]))throw Error('clear changed a different generation');
    await clickIn(inboxSourcePanel,'Review and pause app inbox…');
    await waitFor(()=>inboxSourcePanel.textContent.includes('Application inbox is off.'),'receiver paused');
    if(JSON.stringify(sourceInboxActions.at(-1))!==JSON.stringify(['pause','Right','b'.repeat(64)])||clipboardReads!==sourceReads)throw Error('pause wrong sender or ambient clipboard read');
    inboxSourcePanel.querySelector('summary').click();

    // Multi-device draft starts with no recipients; exact selections and
    // separate partial receipt rows are preserved without retrying.
    extraPeers=true;
    await click('Send to multiple devices');
    const fanoutPanel=await panelBySummary('Share one file or folder with multiple devices');
    const fanoutBtn=()=>[...fanoutPanel.querySelectorAll('button')].find(b=>b.textContent==='Choose one file for selected devices…');
    await waitFor(()=>fanoutPanel.querySelectorAll('input[type=checkbox]').length===3,'three exact fanout choices');
    if(!fanoutBtn().disabled||fanoutCalls.length||[...fanoutPanel.querySelectorAll('input[type=checkbox]')].some(x=>x.checked))throw Error('implicit fanout recipient');
    const selectRecipient=(name)=>{
      const option=[...fanoutPanel.querySelectorAll('label')].find(l=>l.textContent.startsWith(name));
      if(!option)throw Error('missing fanout recipient '+name);
      option.querySelector('input').click();
    };
    selectRecipient('Right');
    if(!fanoutBtn().disabled)throw Error('one peer enabled fanout');
    selectRecipient('Left');
    await waitFor(()=>!fanoutBtn().disabled,'explicit two-peer selection');
    if(fanoutCalls.length)throw Error('selection triggered queue');
    await clickIn(fanoutPanel,'Choose one file for selected devices…');
    await waitFor(()=>fanoutPanel.textContent.includes('Unconfirmed; check queue'),'partial receipt visible');
    if(JSON.stringify(fanoutCalls)!==JSON.stringify([['file',[{name:'Right',fingerprint:'b'.repeat(64)},{name:'Left',fingerprint:'c'.repeat(64)}]]])||!fanoutPanel.textContent.includes('Queued (not delivered)')||!fanoutBtn().disabled)throw Error('wrong exact fanout request or uncertain batch retried');
    await clickIn(fanoutPanel,'Dismiss batch result');
    if(!fanoutBtn().disabled||fanoutCalls.length!==1)throw Error('dismiss triggered retry');
    fanoutPanel.querySelector('summary').click();
    noOverflow('final');
    if (!document.querySelector('.device-note')?.textContent.includes('Reachability')) throw Error('missing trust/availability distinction');
    // Sharing suggestions requires an explicit exact paired identity grant.
    await selectPeer('Right');
    await click('Send to multiple devices');
    await waitFor(()=>visible(document.querySelector('.device-settings')),'device settings active');
    const grantRow=await waitFor(()=>[...document.querySelectorAll('.setting-row')].find(r=>r.textContent.includes('Share Tailscale device suggestions')),'grant control available');
    if(grantCalls.length||grantRow.querySelector('button').textContent!=='Allow sharing')throw Error('implicit suggestion disclosure');
    await clickIn(grantRow,'Allow sharing');
    await waitFor(()=>grantRow.querySelector('button').textContent==='Stop sharing','suggestion grant enabled');
    await clickIn(grantRow,'Stop sharing');
    await waitFor(()=>grantRow.querySelector('button').textContent==='Allow sharing','suggestion grant disabled');
    if(JSON.stringify(grantCalls)!==JSON.stringify([['Right','b'.repeat(64),true],['Right','b'.repeat(64),false]]))throw Error('suggestion grant not pinned');
    // Device home shows new address hints, never adds them to trusted targets.
    await navigateUI('devices');
    const candidate=await waitFor(()=>[...document.querySelectorAll('.candidate-list li')].find(li=>li.textContent.includes('<Remote Lab>')),'Tailscale candidate auto shown');
    if(!document.querySelector('.unified-devices').contains(candidate)||!document.querySelector('.unified-devices').contains(document.querySelector('.peer-list'))||!visible(candidate.querySelector('button'))||document.querySelector('.candidate-list').children.length!==2||document.querySelector('.peer-list').textContent.includes('Remote Lab')||candidate.querySelector('remote'))throw Error('untrusted inventory mixed with saved targets or not deduped');
    const countBefore=actions.length;
    candidate.querySelector('button').click();
    const modal=await waitFor(()=>document.querySelector('dialog[open]'),'discovered pair dialog');
    const fingerprint=fieldIn(modal,'Certificate fingerprint');
    if(fieldIn(modal,'Device name').value!=='<Remote Lab>'||fieldIn(modal,'Address and port').value!=='100.64.3.8:49821'||fingerprint.value||!modal.querySelector('.pair-review button.primary').disabled||actions.length!==countBefore)throw Error('untrusted candidate did not preserve explicit trust review');
    modal.dispatchEvent(new Event('cancel',{cancelable:true}));
    await waitFor(()=>!document.querySelector('dialog[open]'),'Escape pairing closes modal');
    if(document.querySelector('.peer-list').textContent.includes('Remote Lab')||actions.length!==countBefore||inventoryReads<1)throw Error('candidate cancel saved trust');

    // A post-pair shortcut is available only with both local inventory and the
    // new exact pinned grant API; saving itself never enables the grant.
    capturePairs=true;
    const saveFixturePeer=async(name,pin,address)=>{
      await click('+ Pair');
      await click('Manual or card');
      await click('Enter address and fingerprint manually');
      const dialog=await waitFor(()=>document.querySelector('dialog[open]'),'manual shortcut pair');
      setInput(fieldIn(dialog,'Device name'),name);setInput(fieldIn(dialog,'Address and port'),address);setInput(fieldIn(dialog,'Certificate fingerprint'),pin);
      dialog.querySelector('.pair-review input[type=checkbox]').click();
      await clickIn(dialog,'Save trusted device');
      await waitFor(()=>!document.querySelector('dialog[open]')&&document.querySelector('.peer-list').textContent.includes(name),'paired fixture receipt');
    };
    const shortcut=()=>document.querySelector('.pair-suggestion-shortcut');
    const baseGrants=grantCalls.length;
    grantSupported=false;
    await saveFixturePeer('Old daemon peer','1'.repeat(64),'192.168.1.11:49821');
    await new Promise(r=>setTimeout(r,200));
    if(shortcut()||grantCalls.length!==baseGrants)throw Error('old daemon showed or enabled suggestion shortcut');
    grantSupported=true;discoveryFixture.available=false;
    await saveFixturePeer('No VPN peer','2'.repeat(64),'192.168.1.12:49821');
    await new Promise(r=>setTimeout(r,200));
    if(shortcut()||grantCalls.length!==baseGrants)throw Error('unavailable inventory showed or enabled suggestion shortcut');
    discoveryFixture.available=true;
    await saveFixturePeer('Test phone','3'.repeat(64),'100.64.3.17:49821');
    await waitFor(()=>visible(shortcut())&&!shortcut().disabled,'post-pair shortcut');
    if(grantCalls.length!==baseGrants)throw Error('saving paired peer silently granted suggestions');
    let consentText='';window.confirm=text=>{consentText=text;return false};
    shortcut().click();
    if(grantCalls.length!==baseGrants||!consentText.includes('Test phone')||!consentText.includes('names and IP addresses'))throw Error('declined or unclear suggestion disclosure');
    window.confirm=()=>true;
    shortcut().click();
    await waitFor(()=>grantCalls.length===baseGrants+1&&document.body.innerText.includes('Device suggestions shared with Test phone'),'explicit shortcut grant');
    if(JSON.stringify(grantCalls.at(-1))!==JSON.stringify(['Test phone','3'.repeat(64),true]))throw Error('post-pair grant not exact pinned identity');
    await click('Manage Test phone');
    const phoneGrant=await waitFor(()=>[...document.querySelectorAll('.device-settings .setting-row')].find(r=>r.textContent.includes('Test phone')&&r.querySelector('button')?.textContent==='Stop sharing'),'post-pair grant reflected in Manage');
    await clickIn(phoneGrant,'Stop sharing');
    await waitFor(()=>grantCalls.length===baseGrants+2&&phoneGrant.querySelector('button').textContent==='Allow sharing','post-pair grant revoked');
    if(JSON.stringify(grantCalls.at(-1))!==JSON.stringify(['Test phone','3'.repeat(64),false]))throw Error('post-pair revoke not pinned');
    pairedFixtures.length=0;capturePairs=false;
    await navigateUI('devices');
    await waitFor(()=>!document.querySelector('.peer-list').textContent.includes('Test phone'),'fixture removed');

    // Private sharing selection requires an explicit address and valid port.
    disconnected=true;
    await waitFor(()=>visible(document.querySelector('.start-card')),'engine disconnected');
    if(localStarts||privateStarts.length||[...document.querySelectorAll('.devices button')].some(b=>visible(b)&&b.textContent.startsWith('Manage ')))throw Error('implicit engine start or stale destination');
    await clickIn(document.querySelector('.start-card'),'Find devices');
    const startModal=await waitFor(()=>document.querySelector('dialog[open]'),'start choice dialog');
    if(localStarts||privateStarts.length||!startModal.textContent.includes('Find and receive'))throw Error('find dialog started an engine');
    startModal.dispatchEvent(new Event('cancel',{cancelable:true}));
    await waitFor(()=>!document.querySelector('dialog[open]'),'start dialog cancels');
    if(localStarts||privateStarts.length)throw Error('cancellation started an engine');
    await navigateUI('settings');
    const networkField=await waitFor(()=>document.querySelector('select[aria-label="Private network address"]'),'networks shown');
    const startPrivate=()=>[...document.querySelectorAll('.network-settings button')].find(b=>b.textContent==='Start sharing');
    await waitFor(()=>networkField.options.length===3,'private interfaces loaded');
    if(!startPrivate().disabled||privateStarts.length)throw Error('private sharing started without selection');
    setSelect(networkField,'100.64.3.2');
    const port=fieldIn(document.querySelector('.network-settings'),'Port');
    setInput(port,'0');
    await waitFor(()=>startPrivate().disabled,'unsafe port disabled');
    setInput(port,'49821');
    await clickIn(document.querySelector('.network-settings'),'Start sharing');
    await waitFor(()=>privateStarts.length===1&&document.body.innerText.includes('Sharing not started.'),'native review cancelled');
    startApproved=true;
    await clickIn(document.querySelector('.network-settings'),'Start sharing');
    await waitFor(()=>privateStarts.length===2&&document.body.innerText.includes('Private sharing started on 100.64.3.2:49821.'),'exact private launch requested');
    if(privateStarts.some(x=>x!=='100.64.3.2:49821'))throw Error('private launch wrong bind');
    await navigateUI('devices');
    if(!visible(document.querySelector('.devices'))||visible(document.querySelector('.compose-page'))||visible(document.querySelector('.settings'))||document.querySelector('dialog[open]'))throw Error('home shows unrelated screens');
    noOverflow('device home');
    document.body.dataset.qa = 'pass';
  } catch (error) {
    document.body.dataset.qa = 'fail:' + error.message;
  }
});
