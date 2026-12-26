// Drives SettingsPage, DeviceSync and DeviceAccess against a synthetic engine.
const pin = c => c.repeat(64);
const calls = [];
const log = (name, reply) => async (...args) => {
  calls.push([name, ...args]);
  return typeof reply === 'function' ? reply(...args) : reply;
};
const called = name => calls.filter(c => c[0] === name).map(c => c.slice(1));

// Tiny synthetic gradient wallpaper PNG (data URL) so the device frame shows color like the mock.
function makeSamplePicture() {
  const c = document.createElement('canvas');
  c.width = 224; c.height = 152;
  const ctx = c.getContext('2d');
  const g = ctx.createLinearGradient(0, 0, 224, 152);
  g.addColorStop(0, '#c88c7f');
  g.addColorStop(0.55, '#597c79');
  g.addColorStop(1, '#183d3b');
  ctx.fillStyle = g;
  ctx.fillRect(0, 0, 224, 152);
  ctx.fillStyle = 'rgba(255,255,255,0.18)';
  ctx.beginPath(); ctx.arc(70, 52, 48, 0, Math.PI * 2); ctx.fill();
  return c.toDataURL('image/png');
}

const samplePic = makeSamplePicture();
const nowIso = new Date(Date.now() - 2 * 60_000).toISOString();
const laterIso = new Date(Date.now() + 5 * 60_000).toISOString();

const state = {
  config: {
    receiving: {conflict_policy: 'rename', default_dir: '/synthetic/Downloads', preserve_times: true, preserve_permissions: false},
    per_peer: {Pixel: {receiving_dir: '/synthetic/Photos'}},
  },
  grants: [
    {name: 'notes', peer: 'pontus', root: '/synthetic/Notes', fingerprint: pin('b'), revision: 'rev-4'},
  ],
  watches: [
    {
      id: 'a'.repeat(32), peer: 'Pixel', grant: 'camera', source: '/synthetic/Camera', fingerprint: pin('a'),
      interval_seconds: 300, paused: false, next: laterIso, last_ok: nowIso, failures: 0,
    },
    {
      id: 'b'.repeat(32), peer: 'pontus', grant: 'docs', source: '/synthetic/Docs', fingerprint: pin('b'),
      interval_seconds: 900, paused: false, last_error: 'Could not reach device', failures: 2,
    },
  ],
  archived: [
    {transfer_key: '1'.repeat(64) + '-' + '2'.repeat(64) + '-0', digest: '3'.repeat(64), name: 'old-report.pdf', kind: 'file', sender: 'Pixel', size_bytes: '48200', received: nowIso},
    {transfer_key: '4'.repeat(64) + '-' + '5'.repeat(64) + '-0', digest: '6'.repeat(64), name: 'receipt.png', kind: 'file', sender: 'pontus', size_bytes: '124500', received: nowIso},
  ],
  login: {supported: true, installed: true, path: '/synthetic/autostart'},
  menu: {supported: true, installed: false},
  perms: {
    Pixel: {files: true, text: true, clipboard: true},
    pontus: {files: true, text: false, clipboard: false},
  },
  tsGrants: [
    {peer: 'Pixel', fingerprint: pin('a'), enabled: true},
    {peer: 'pontus', fingerprint: pin('b'), enabled: false},
  ],
  history: {
    enabled: true,
    entries: [
      {peer: 'Pixel', format: 'text', size: 28, received: nowIso, preview: 'Meet at 4 pm by the library', removal_key: 'h1'},
      {peer: 'pontus', format: 'png', size: 84120, received: nowIso, removal_key: 'h2'},
    ],
  },
  fileRequests: [
    {id: 'req-1', peer: 'Pixel', expires: laterIso, file_ref: {name: 'slides.pdf', size_bytes: 204800}},
  ],
  sourceInbox: {enabled: false, runtime: 'volatile_application_inbox'},
  pickedFolder: '/synthetic/Projects',
  canQuit: true,
};

window.__settingsFixture = {
  home: {
    revision: '1',
    self: {name: 'sms’s MacBook', fingerprint: pin('e'), picture: 'v1', picture_shared: true},
    listening: {asked: true, on: true, reachable: true},
    people: [
      {name: 'Pixel', device: 'phone', fingerprint: pin('a'), mine: true, presence: 'ready', os: 'android'},
      {name: 'pontus', device: 'computer', fingerprint: pin('b'), mine: true, presence: 'ready', os: 'linux'},
      {name: 'Asha', device: 'phone', fingerprint: pin('d'), mine: false, presence: 'away', os: 'ios'},
    ],
    nearby: [],
    incoming: [],
    sending: [],
    received: [],
    folder: '/synthetic/Downloads',
  },
  backCount: 0,
  notifications: true,
};

// Auto-accept confirms so interactive flows complete deterministically, and record them.
const confirms = [];
window.confirm = msg => { confirms.push(msg); return true; };

window.go = {main: {App: {
  Picture: async (_pin, ver) => ver ? samplePic : '',
  SetMyName: log('SetMyName', name => { window.__settingsFixture.home.self.name = name || 'sms’s MacBook'; window.__settingsFixture.rerender(); }),
  ChooseMyPicture: log('ChooseMyPicture', () => { window.__settingsFixture.home.self.picture = 'v2'; window.__settingsFixture.rerender(); }),
  ResetMyPicture: log('ResetMyPicture', () => { window.__settingsFixture.home.self.picture = ''; window.__settingsFixture.rerender(); }),
  SetWallpaperSharing: log('SetWallpaperSharing', on => { window.__settingsFixture.home.self.picture_shared = on; window.__settingsFixture.rerender(); }),
  SetReceiving: log('SetReceiving', on => { window.__settingsFixture.home.listening.on = on; window.__settingsFixture.rerender(); }),
  ChooseSaveFolder: log('ChooseSaveFolder', () => { window.__settingsFixture.home.folder = '/synthetic/Picked'; window.__settingsFixture.rerender(); }),
  GetAutostart: async () => ({...state.login}),
  InstallAutostart: log('InstallAutostart', () => { state.login.installed = true; }),
  RemoveAutostart: log('RemoveAutostart', () => { state.login.installed = false; }),
  GetShareMenu: async () => ({...state.menu}),
  SetShareMenu: log('SetShareMenu', on => { state.menu.installed = on; }),
  GetConfig: async () => JSON.parse(JSON.stringify(state.config)),
  UpdateConfig: log('UpdateConfig', raw => {
    const patch = JSON.parse(raw);
    if (patch.receiving) Object.assign(state.config.receiving, patch.receiving);
    if (patch.per_peer) for (const [k, v] of Object.entries(patch.per_peer)) state.config.per_peer[k] = v;
  }),
  ArchivedInboxReceipts: async () => JSON.parse(JSON.stringify(state.archived)),
  RestoreInboxReceipt: log('RestoreInboxReceipt', key => {
    state.archived = state.archived.filter(r => r.transfer_key !== key);
    return true;
  }),
  SyncGrants: async () => JSON.parse(JSON.stringify(state.grants)),
  AddSyncGrant: log('AddSyncGrant', (name, peer, root) => {
    const g = {name, peer, root, revision: 'rev-1'};
    state.grants.push(g);
    return g;
  }),
  RevokeSyncGrant: log('RevokeSyncGrant', name => { state.grants = state.grants.filter(g => g.name !== name); }),
  SyncWatches: async () => JSON.parse(JSON.stringify(state.watches)),
  AddSyncWatch: log('AddSyncWatch', (peer, grant, source, interval_seconds) => {
    const w = {id: 'c'.repeat(32), peer, grant, source, interval_seconds, paused: false, next: laterIso, failures: 0};
    state.watches.push(w);
    return w;
  }),
  SyncWatchAction: log('SyncWatchAction', (id, action) => {
    const w = state.watches.find(x => x.id === id);
    if (action === 'pause' && w) w.paused = true;
    if (action === 'resume' && w) w.paused = false;
    if (action === 'remove') state.watches = state.watches.filter(x => x.id !== id);
    return w || {};
  }),
  RunSync: log('RunSync', (_peer, _grant, _source, dryRun) => ({
    files: [{path: 'photo-01.jpg', status: dryRun ? 'Will send' : 'Sent', bytes: 420000}],
    bytes: 420000,
  })),
  ChooseFolder: log('ChooseFolder', () => state.pickedFolder),
  ClipboardHistory: async () => JSON.parse(JSON.stringify(state.history)),
  ClearClipboardHistory: log('ClearClipboardHistory', () => { const n = state.history.entries.length; state.history.entries = []; return {cleared: true, deleted: n}; }),
  RemoveClipboardHistoryEntry: log('RemoveClipboardHistoryEntry', key => { state.history.entries = state.history.entries.filter(e => e.removal_key !== key); return {removed: true}; }),
  ClipboardFileRequests: async () => JSON.parse(JSON.stringify(state.fileRequests)),
  ApproveClipboardFileRequest: log('ApproveClipboardFileRequest', id => { state.fileRequests = state.fileRequests.filter(r => r.id !== id); return {queued: true, transfer_id: 'tx-1'}; }),
  OfferClipboard: log('OfferClipboard', () => ({offer_id: 'offer-1', expires: laterIso})),
  OfferTypedClipboard: log('OfferTypedClipboard', () => ({offer_id: 'offer-2', expires: laterIso})),
  OfferClipboardPNG: log('OfferClipboardPNG', () => ({offer_id: 'offer-3', expires: laterIso})),
  CancelClipboardOffer: log('CancelClipboardOffer', () => true),
  PullClipboardPreview: log('PullClipboardPreview', () => ({format: 'text', text: 'https://example.com'})),
  SaveClipboardPNG: log('SaveClipboardPNG', () => ({saved: true})),
  ReviewClipboardPNG: log('ReviewClipboardPNG', () => ({key: 'png-rev-1', width: 640, height: 480, size: 12040, expires: laterIso})),
  SaveReviewedClipboardPNG: log('SaveReviewedClipboardPNG', () => true),
  DiscardClipboardPNGReview: log('DiscardClipboardPNGReview'),
  PasteClipboard: async () => 'pasted snippet',
  CopyText: log('CopyText'),
  EnableDraftClipboardPolicy: log('EnableDraftClipboardPolicy', () => ({state: 'enabled'})),
  PauseDraftClipboardPolicy: log('PauseDraftClipboardPolicy', () => ({state: 'paused'})),
  StartDraftClipboardForwarding: log('StartDraftClipboardForwarding', () => 'draft-1'),
  StartDraftClipboardDelivery: log('StartDraftClipboardDelivery', () => 'draft-2'),
  StopDraftClipboardForwarding: log('StopDraftClipboardForwarding'),
  OfferCopiedDraft: log('OfferCopiedDraft', () => ({state: 'offered', offer_id: 'offer-4', expires: laterIso})),
  SourceInboxStatus: async () => JSON.parse(JSON.stringify(state.sourceInbox)),
  EnableSourceInbox: log('EnableSourceInbox', (peer, pin) => {
    state.sourceInbox = {enabled: true, peer, fingerprint: pin, runtime: 'volatile_application_inbox'};
    return {state: 'enabled', status: state.sourceInbox};
  }),
  PauseSourceInbox: log('PauseSourceInbox', () => {
    state.sourceInbox = {enabled: false, runtime: 'volatile_application_inbox'};
    return {state: 'paused', status: state.sourceInbox};
  }),
  ClearSourceInbox: log('ClearSourceInbox', () => ({state: 'cleared', status: state.sourceInbox})),
  ReadSourceInbox: log('ReadSourceInbox', () => ({state: 'received', generation: 'g1', expires: laterIso, format: 'text', size: 5, digest: 'd', text: 'hello'})),
  CopySourceInbox: log('CopySourceInbox'),
  Snapshot: async () => ({
    peers: window.__settingsFixture.home.people.map(p => ({name: p.name, fingerprint: p.fingerprint, permissions: state.perms[p.name] || {files: true, text: true, clipboard: true}})),
  }),
  SetPeerPermissions: log('SetPeerPermissions', (name, _pin, p) => { state.perms[name] = p; }),
  TailscaleCandidates: async () => ({available: true, candidates: [], message: ''}),
  TailscaleGrants: async () => JSON.parse(JSON.stringify(state.tsGrants)),
  SetTailscaleGrant: log('SetTailscaleGrant', (peer, fingerprint, enabled) => {
    const g = {peer, fingerprint, enabled};
    const i = state.tsGrants.findIndex(x => x.peer === peer && x.fingerprint === fingerprint);
    if (i >= 0) state.tsGrants[i] = g; else state.tsGrants.push(g);
    return g;
  }),
  PrivateInterfaces: async () => [
    {name: 'en0', address: '192.168.1.42', vpn: false},
    {name: 'utun4', address: '100.64.2.15', vpn: true},
  ],
  CanStartDaemon: async () => true,
  StartLocalDaemon: log('StartLocalDaemon'),
  StartPrivateDaemon: log('StartPrivateDaemon', () => true),
  RestartEngine: log('RestartEngine'),
  Diagnostics: async () => ({
    app_version: '1.0.0', daemon_reachable: true, daemon_version: '1.0.0',
    state_dir: '/synthetic/state', os: 'darwin', arch: 'arm64',
    status: {name: 'sms’s MacBook', address: '192.168.1.42:49821', fingerprint: pin('e'), version: '1.0.0'},
    peers: [{name: 'Pixel', address: '192.168.1.8:49821', endpoints: [], fingerprint: pin('a')}],
    optional_tools: {},
  }),
  CanQuit: async () => state.canQuit,
  Quit: log('Quit'),
}}};

async function until(fn, label) {
  for (let i = 0; i < 250; i++) {
    const value = fn();
    if (value) return value;
    await new Promise(r => setTimeout(r, 20));
  }
  throw Error('not found: ' + label + ' in: ' + document.body.innerText.slice(0, 300));
}
const text = s => until(() => document.body.innerText.includes(s), s);
const scope = () => [...document.querySelectorAll('dialog[open]')].at(-1) || document;
const button = name => until(() => [...scope().querySelectorAll('button')].find(b => !b.disabled && (b.getAttribute('aria-label') === name || b.textContent.trim() === name)), 'button ' + name);
const click = async name => (await button(name)).click();
const check = (ok, msg) => { if (!ok) throw Error(msg); };
const theme = t => { document.documentElement.dataset.theme = t; };
const forbidden = /\b(advanced|daemon|peers?|fingerprint|grants?|endpoints?|LAN|dry[- ]run)\b/i;

function assertCleanUI(where) {
  check(!document.querySelector('details'), `found <details> in ${where}`);
  const visible = document.body.innerText;
  const hit = visible.match(forbidden);
  check(!hit, `forbidden word "${hit?.[0]}" in ${where}`);
}

async function shot(name, width = 980, height = 640) {
  document.body.dataset.qa = `shot:${name}:${width}:${height}`;
  await until(() => !document.body.dataset.qa, 'screenshot ' + name);
}

addEventListener('load', async () => {
  try {
    await text('sms’s MacBook');
    assertCleanUI('general');
    theme('light');
    await shot('general-light', 980, 620);
    theme('dark');
    await shot('general-dark', 980, 620);
    theme('light');
    await shot('general-420', 420, 760);

    // Inline rename + Escape must cancel rename, not leave Settings.
    const backBefore = window.__settingsFixture.backCount;
    await click('Rename this device');
    const input = await until(() => document.querySelector('.settings-rename-form input'), 'rename input');
    input.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await until(() => !document.querySelector('.settings-rename-form'), 'rename closed');
    check(window.__settingsFixture.backCount === backBefore, 'Escape inside rename called onBack');

    // Appearance 3-part control.
    await click('Dark');
    check(document.documentElement.dataset.theme === 'dark', 'dark theme not applied');
    await click('Light');
    check(document.documentElement.dataset.theme === 'light', 'light theme not applied');
    await click('System');
    theme('light');

    // General toggles.
    await click('Reset picture');
    await until(() => called('ResetMyPicture').length === 1, 'reset picture');
    await click('Change picture');
    await until(() => called('ChooseMyPicture').length === 1, 'change picture');

    // Receiving.
    await click('Receiving');
    await text('If a file already exists');
    await text('old-report.pdf');
    assertCleanUI('receiving');
    await shot('receiving-light', 980, 620);
    theme('dark');
    await shot('receiving-dark', 980, 620);
    theme('light');
    await shot('receiving-420', 420, 720);
    const policySel = document.querySelector('#conflict-policy');
    policySel.value = 'skip';
    policySel.dispatchEvent(new Event('change', {bubbles: true}));
    await until(() => called('UpdateConfig').some(c => c[0].includes('"skip"')), 'policy updated');
    await click('Restore');
    await until(() => called('RestoreInboxReceipt').length === 1, 'restore hidden item');

    // Sync folders.
    await click('Sync folders');
    await text('Camera');
    await text('Needs attention');
    assertCleanUI('sync');
    await shot('sync-light', 980, 620);
    theme('dark');
    await shot('sync-dark', 980, 620);
    theme('light');
    await shot('sync-420', 420, 720);

    // Folder detail sheet: preview & sync now.
    (await until(() => [...document.querySelectorAll('.settings-folder-row')].find(b => b.textContent.includes('Camera')), 'Camera row')).click();
    await text('Preview changes');
    assertCleanUI('sync-detail');
    await shot('sync-detail-light', 980, 640);
    await click('Preview changes');
    await text('photo-01.jpg');
    await click('Sync now');
    await until(() => called('RunSync').some(c => c[3] === false), 'sync applied');
    await click('Close');

    // Guided Sync a folder flow.
    await click('Sync a folder');
    await text('Step 1 of 4');
    assertCleanUI('sync-flow-1');
    (await until(() => [...scope().querySelectorAll('.settings-pick-row')].find(b => b.textContent.includes('Pixel')), 'Pixel pick')).click();
    await text('Step 2 of 4');
    await click('Choose');
    await until(() => scope().querySelector('#sync-folder-path')?.value === '/synthetic/Projects', 'folder chosen');
    await click('Next');
    await text('Step 3 of 4');
    await click('Preview changes');
    await text('Step 4 of 4');
    await text('photo-01.jpg');
    await shot('sync-flow-light', 980, 640);
    await click('Start');
    await until(() => called('AddSyncWatch').length === 1, 'watch added');

    // Clipboard.
    await click('Clipboard');
    await text('Share my clipboard with Pixel');
    await click('Load');
    await text('Text · 28 B');
    await click('Show');
    await text('Meet at 4 pm by the library');
    await click('Check');
    await text('slides.pdf');
    assertCleanUI('clipboard');
    await shot('clipboard-light', 980, 680);
    theme('dark');
    await shot('clipboard-dark', 980, 680);
    theme('light');
    await shot('clipboard-420', 420, 820);
    await click('Open');
    await text('Clipboard with Pixel');
    assertCleanUI('clipboard-sheet');
    await shot('clipboard-sheet-light', 980, 740);
    await click('Close');

    // Connection.
    await click('Connection');
    await text('Wi-Fi');
    await text('Tailscale');
    await click('Check connection');
    await text('MeDrop engine');
    assertCleanUI('connection');
    await shot('connection-light', 980, 720);
    theme('dark');
    await shot('connection-dark', 980, 720);
    theme('light');
    await shot('connection-420', 420, 820);
    await click('Copy');
    await until(() => called('CopyText').length === 1, 'copy security code');

    // About.
    await click('About');
    await text('1.0.0');
    await text('MIT');
    assertCleanUI('about');
    await shot('about-light', 980, 620);
    theme('dark');
    await shot('about-dark', 980, 620);
    theme('light');
    await shot('about-420', 420, 680);

    // Escape goes back from Settings when no sheet or text field is active.
    window.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    check(window.__settingsFixture.backCount === backBefore + 1, 'Escape did not call onBack');

    // Device tools (DeviceSync + DeviceAccess).
    window.__settingsFixture.showDeviceTools();
    await text('Kept in sync');
    await text('Save its files to');
    await text('It can send');
    await text('Share Tailscale suggestions');
    assertCleanUI('device-tools');
    theme('dark');
    await shot('device-tools-dark', 680, 560);
    theme('light');
    await shot('device-tools-light', 680, 560);
    (await until(() => [...document.querySelectorAll('.device-access-row')].find(b => b.textContent.includes('It can send')), 'It can send row')).click();
    await text('Files and folders');
    await click('Close');

    check(confirms.length >= 2, 'expected confirmations before destructive/sync actions');
    document.body.dataset.qa = 'pass';
  } catch (e) {
    document.body.dataset.qa = e.stack || e.message;
  }
});
