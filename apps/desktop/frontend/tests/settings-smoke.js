// Drives SettingsPage, DeviceSync, DeviceAccess and SyncAskSheet against a synthetic engine.
const pin = c => c.repeat(64);
const calls = [];
const log = (name, reply) => async (...args) => {
  calls.push([name, ...args]);
  return typeof reply === 'function' ? reply(...args) : reply;
};
const called = name => calls.filter(c => c[0] === name).map(c => c.slice(1));

// Fail immediately if anything ever calls window.confirm (WKWebView has no confirm panel).
window.confirm = () => { throw Error('window.confirm is forbidden'); };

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
let askSyncCount = 0;

const state = {
  config: {
    receiving: {conflict_policy: 'rename', default_dir: '/synthetic/Downloads', preserve_times: true},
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
      interval_seconds: 900, paused: false, last_error: 'could not reach peer', failures: 2,
    },
  ],
  archived: [
    {transfer_key: '1'.repeat(64) + '-' + '2'.repeat(64) + '-0', digest: '3'.repeat(64), name: 'old-report.pdf', kind: 'file', sender: 'Pixel', size_bytes: '48200', received: nowIso},
    {transfer_key: '4'.repeat(64) + '-' + '5'.repeat(64) + '-0', digest: '6'.repeat(64), name: 'receipt.png', kind: 'file', sender: 'pontus', size_bytes: '124500', received: nowIso},
  ],
  login: {supported: true, installed: true},
  menu: {supported: true, installed: false},
  perms: {
    Pixel: {files: true, text: true, clipboard: true},
    pontus: {files: true, text: false, clipboard: false},
  },
  tsGrants: [
    {peer: 'Pixel', fingerprint: pin('a'), enabled: false},
    {peer: 'pontus', fingerprint: pin('b'), enabled: false},
  ],
  pickedFolder: '/synthetic/Projects',
  canQuit: true,
};

window.__settingsFixture = {
  home: {
    revision: '1',
    self: {name: 'sms’s MacBook', fingerprint: pin('e'), picture: 'v1', picture_chosen: true, picture_shared: true},
    listening: {asked: true, on: true, reachable: true},
    people: [
      {name: 'Pixel', device: 'phone', fingerprint: pin('a'), mine: true, presence: 'ready', os: 'android'},
      {name: 'pontus', device: 'computer', fingerprint: pin('b'), mine: true, presence: 'ready', os: 'linux'},
      {name: 'Asha', device: 'phone', fingerprint: pin('d'), mine: false, presence: 'away', os: 'ios'},
    ],
    sync_asks: [
      {id: 'ask-1', peer: 'pontus', label: 'pontus', fingerprint: pin('b'), name: 'Backups'},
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

window.go = {main: {App: {
  Picture: async (_pin, ver) => ver ? samplePic : '',
  SetMyName: log('SetMyName', name => { window.__settingsFixture.home.self.name = name || 'sms’s MacBook'; window.__settingsFixture.rerender(); }),
  ChooseMyPicture: log('ChooseMyPicture', () => {
    window.__settingsFixture.home.self.picture = 'v2';
    window.__settingsFixture.home.self.picture_chosen = true;
    window.__settingsFixture.rerender();
  }),
  ResetMyPicture: log('ResetMyPicture', () => {
    window.__settingsFixture.home.self.picture = 'v1';
    window.__settingsFixture.home.self.picture_chosen = false;
    window.__settingsFixture.rerender();
  }),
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
  AskSync: log('AskSync', () => {
    askSyncCount++;
    return {state: askSyncCount === 1 ? 'waiting' : 'allowed'};
  }),
  AnswerSync: log('AnswerSync', id => {
    window.__settingsFixture.home.sync_asks = window.__settingsFixture.home.sync_asks.filter(a => a.id !== id);
    window.__settingsFixture.rerender();
  }),
  ChooseFolder: log('ChooseFolder', () => state.pickedFolder),
  CopyText: log('CopyText'),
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
  OpenWebsite: log('OpenWebsite'),
  Diagnostics: async () => ({app_version: '1.0.0', daemon_reachable: true, daemon_version: '1.0.0'}),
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
const forbidden = /\b(advanced|daemon|peers?|fingerprint|grants?|endpoints?|LAN|dry[- ]run|shared name|last synced|next check|revision|refresh|keep file permissions|clipboard)\b/i;

function assertCleanUI(where, allowClipboard = false) {
  check(!document.querySelector('details'), `found <details> in ${where}`);
  const visible = allowClipboard ? document.body.innerText.replace(/clipboard/gi, '') : document.body.innerText;
  const hit = visible.match(forbidden);
  check(!hit, `forbidden word "${hit?.[0]}" in ${where}`);
}

async function shot(name, width = 980, height = 620) {
  document.body.dataset.qa = `shot:${name}:${width}:${height}`;
  await until(() => !document.body.dataset.qa, 'screenshot ' + name);
}

addEventListener('load', async () => {
  try {
    // General.
    await text('sms’s MacBook');
    await text('Use my wallpaper');
    assertCleanUI('general');
    theme('light');
    await shot('general-light', 980, 620);
    theme('dark');
    await shot('general-dark', 980, 620);
    theme('light');
    await shot('general-420', 420, 740);

    // Inline rename + Escape must cancel rename, not leave Settings.
    const backBefore = window.__settingsFixture.backCount;
    await click('Rename this device');
    const input = await until(() => document.querySelector('.s-rename input'), 'rename input');
    input.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await until(() => !document.querySelector('.s-rename'), 'rename closed');
    check(window.__settingsFixture.backCount === backBefore, 'Escape inside rename called onBack');

    // Use my wallpaper only shows when picture_chosen is true.
    await click('Use my wallpaper');
    await until(() => called('ResetMyPicture').length === 1, 'reset picture');
    await until(() => !document.body.innerText.includes('Use my wallpaper'), 'Use my wallpaper hidden');

    // Appearance 3-part control.
    await click('Dark');
    check(document.documentElement.dataset.theme === 'dark', 'dark theme not applied');
    await click('Light');
    check(document.documentElement.dataset.theme === 'light', 'light theme not applied');
    await click('System');
    theme('light');

    // Open at login uses in-app Confirm sheet (never window.confirm).
    const loginSwitch = document.querySelector('input[role=switch]');
    const loginRow = [...document.querySelectorAll('label.row')].find(r => r.textContent.includes('Open at login')).querySelector('input');
    check(!!loginSwitch && !!loginRow, 'login switch missing');
    loginRow.click();
    await text('Stop opening at login?');
    await click('Turn off');
    await until(() => called('RemoveAutostart').length === 1, 'autostart removed');

    // Receiving.
    await click('Receiving');
    await text('If a file already exists');
    await text('Keep file dates');
    await text('old-report.pdf');
    assertCleanUI('receiving');
    await shot('receiving-light', 980, 620);
    theme('dark');
    await shot('receiving-dark', 980, 620);
    theme('light');
    await shot('receiving-420', 420, 700);
    const policySel = document.querySelector('#conflict-policy');
    policySel.value = 'skip';
    policySel.dispatchEvent(new Event('change', {bubbles: true}));
    await until(() => called('UpdateConfig').some(c => c[0].includes('"skip"')), 'policy updated');
    await click('Restore');
    await until(() => called('RestoreInboxReceipt').length === 1, 'restore hidden item');

    // Sync folders (including waiting request from AskSync).
    await click('Sync folders');
    await text('Waiting requests');
    await text('Backups');
    await text('Camera');
    await text('Can’t reach the other device right now');
    assertCleanUI('sync');
    await shot('sync-light', 980, 680);
    theme('dark');
    await shot('sync-dark', 980, 680);
    theme('light');
    await shot('sync-420', 420, 760);

    // Answer incoming sync ask (SyncAskSheet).
    (await until(() => [...document.querySelectorAll('.folder-row')].find(b => b.textContent.includes('Backups')), 'Backups ask')).click();
    await text('Wants to keep ‘Backups’ in sync here');
    await shot('sync-ask-light', 980, 620);
    await click('Choose');
    await until(() => scope().body ? false : scope().textContent.includes('Projects'), 'folder picked');
    await click('Allow');
    await until(() => called('AnswerSync').length === 1, 'answered sync ask');

    // Folder detail sheet: only Device, Folder, Status, Checks.
    (await until(() => [...document.querySelectorAll('.folder-row')].find(b => b.textContent.includes('Camera')), 'Camera row')).click();
    await text('Checks');
    await text('Every 5 minutes');
    assertCleanUI('sync-detail');
    await shot('sync-detail-light', 980, 620);
    await click('Sync now');
    await text('Sync now?');
    await shot('sync-confirm-light', 980, 620);
    await click('Sync now');
    await until(() => called('RunSync').some(c => c[3] === false), 'sync applied');
    await click('Close');

    // Guided one-sided Sync a folder flow with AskSync polling (waiting -> allowed).
    await click('Sync a folder');
    await text('Step 1 of 4');
    (await until(() => [...scope().querySelectorAll('.sync-pick')].find(b => b.textContent.includes('Pixel')), 'Pixel pick')).click();
    await text('Step 2 of 4');
    await click('Choose');
    await until(() => scope().textContent.includes('Projects'), 'source picked');
    await click('Next');
    await text('Step 3 of 4');
    await click('Next');
    await text('Step 4 of 4');
    assertCleanUI('sync-flow');
    await shot('sync-flow-light', 980, 640);
    await click('Start');
    await text('Start syncing?');
    await click('Start syncing');
    await text('Say yes on Pixel');
    await shot('sync-waiting-light', 980, 620);
    await until(() => called('AddSyncWatch').length === 1, 'watch added after allowed');

    // Connection: single status list, no address/port when healthy.
    await click('Connection');
    await text('Wi-Fi');
    await text('Tailscale');
    await text('Receiving');
    check(!document.body.innerText.includes('192.168.1.42:49821'), 'address/port leaked in healthy connection view');
    assertCleanUI('connection');
    await shot('connection-light', 980, 720);
    theme('dark');
    await shot('connection-dark', 980, 720);
    theme('light');
    await shot('connection-420', 420, 780);
    await click('Check again');
    await click('Copy');
    await until(() => called('CopyText').length === 1, 'copy security code');

    // About: Website uses OpenWebsite.
    await click('About');
    await text('1.0.0');
    await text('MIT');
    assertCleanUI('about');
    await shot('about-light', 980, 620);
    theme('dark');
    await shot('about-dark', 980, 620);
    theme('light');
    await shot('about-420', 420, 680);
    await click('moneytosms.github.io/MeDrop');
    await until(() => called('OpenWebsite').length === 1, 'OpenWebsite called');

    // Escape goes back from Settings.
    window.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    check(window.__settingsFixture.backCount === backBefore + 1, 'Escape did not call onBack');

    // Device tools (DeviceSync + DeviceAccess).
    window.__settingsFixture.showDeviceTools();
    await text('Kept in sync');
    await text('Save its files to');
    await text('It can send');
    await text('Let it see my Tailscale devices');
    assertCleanUI('device-tools', true);
    theme('dark');
    await shot('device-tools-dark', 680, 520);
    theme('light');
    await shot('device-tools-light', 680, 520);

    // Tailscale toggle uses in-app Confirm sheet.
    const tsInput = [...document.querySelectorAll('label.row')].find(r => r.textContent.includes('Let it see my Tailscale devices')).querySelector('input');
    tsInput.click();
    await text('Share your Tailscale devices?');
    await click('Share');
    await until(() => called('SetTailscaleGrant').length === 1, 'Tailscale grant updated');

    document.body.dataset.qa = 'pass';
  } catch (e) {
    document.body.dataset.qa = e.stack || e.message;
  }
});
