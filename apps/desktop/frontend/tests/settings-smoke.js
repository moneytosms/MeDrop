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
  blocked: [
    {name: 'Old tablet', fingerprint: pin('9'), revision: pin('8'), blocked_at: nowIso},
  ],
  login: {supported: true, installed: true},
  menu: {supported: true, installed: false},
  sharedClipboard: {on: false},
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
  failVisibility: '',
  failRemote: '',
  failClipboard: '',
  failConfig: '',
  failUnblock: '',
  failAnswerSync: false,
  cancelPicture: false,
  cancelFolder: false,
};

window.__settingsFixture = {
  home: {
    revision: '1',
    self: {name: 'sms’s MacBook', fingerprint: pin('e'), picture: 'v1', picture_chosen: true, picture_shared: true},
    listening: {asked: true, on: true, reachable: true, fixed: false},
    visibility: 'everyone',
    remote: {on: true, state: 'ready'},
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
  NewerVersion: log('NewerVersion', () => { if (state.release === undefined) throw Error('offline'); return state.release; }),
  CanInstallUpdate: async () => true,
  StartUpdate: log('StartUpdate', () => { state.update = {state: 'downloading', version: '9.9.9', percent: 40}; }),
  UpdateProgress: async () => state.update || {state: '', version: '', percent: 0},
  InstallUpdate: log('InstallUpdate', () => { throw Error('something is still being sent; update when it is done'); }),
  SetMyName: log('SetMyName', name => { window.__settingsFixture.home.self.name = name || 'sms’s MacBook'; window.__settingsFixture.rerender(); }),
  ChooseMyPicture: log('ChooseMyPicture', () => {
    if (state.cancelPicture) return;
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
  SetVisibility: log('SetVisibility', mode => {
    if (state.failVisibility) throw Error(state.failVisibility);
    window.__settingsFixture.home.visibility = mode;
    window.__settingsFixture.home.listening.on = mode !== 'off';
    window.__settingsFixture.rerender();
  }),
  SetRemote: log('SetRemote', on => {
    if (state.failRemote) throw Error(state.failRemote);
    window.__settingsFixture.home.remote = {on, state: on ? 'ready' : 'off'};
    window.__settingsFixture.rerender();
  }),
  GetSharedClipboard: async () => {
    if (state.failClipboard) throw Error(state.failClipboard);
    return {...state.sharedClipboard};
  },
  SetSharedClipboard: log('SetSharedClipboard', on => {
    if (state.failClipboard) throw Error(state.failClipboard);
    state.sharedClipboard = {on};
  }),
  ChooseSaveFolder: log('ChooseSaveFolder', () => {
    if (state.cancelFolder) return;
    window.__settingsFixture.home.folder = '/synthetic/Picked';
    window.__settingsFixture.rerender();
  }),
  GetAutostart: async () => ({...state.login}),
  InstallAutostart: log('InstallAutostart', () => { state.login.installed = true; }),
  RemoveAutostart: log('RemoveAutostart', () => { state.login.installed = false; }),
  GetShareMenu: async () => ({...state.menu}),
  SetShareMenu: log('SetShareMenu', on => { state.menu.installed = on; }),
  GetConfig: async () => JSON.parse(JSON.stringify(state.config)),
  UpdateConfig: log('UpdateConfig', raw => {
    if (state.failConfig) throw Error(state.failConfig);
    const patch = JSON.parse(raw);
    if (patch.receiving) Object.assign(state.config.receiving, patch.receiving);
    if (patch.per_peer) for (const [k, v] of Object.entries(patch.per_peer)) state.config.per_peer[k] = v;
  }),
  ArchivedInboxReceipts: async () => JSON.parse(JSON.stringify(state.archived)),
  RestoreInboxReceipt: log('RestoreInboxReceipt', key => {
    state.archived = state.archived.filter(r => r.transfer_key !== key);
    return true;
  }),
  ForgetHiddenReceipts: log('ForgetHiddenReceipts', () => { state.archived = []; }),
  BlockedPeers: async () => JSON.parse(JSON.stringify(state.blocked)),
  UnblockPeer: log('UnblockPeer', (fingerprint, revision) => {
    if (state.failUnblock) throw Error(state.failUnblock);
    const idx = state.blocked.findIndex(b => b.fingerprint === fingerprint && b.revision === revision);
    if (idx < 0) throw Error('409 blocked identity changed; reload before unblocking');
    state.blocked.splice(idx, 1);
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
    if (state.failAnswerSync) throw Error('500 failed to answer sync ask');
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
  PrivateInterfaces: async () => [{name: 'en0', address: '192.168.1.42', vpn: false}],
  CanStartDaemon: async () => true,
  StartLocalDaemon: log('StartLocalDaemon'),
  StartPrivateDaemon: log('StartPrivateDaemon', () => true),
  RestartEngine: log('RestartEngine'),
  OpenWebsite: log('OpenWebsite'),
  Diagnostics: async () => ({app_version: '1.1.0-rc1', daemon_reachable: true, daemon_version: '1.1.0-rc1'}),
  CanQuit: async () => state.canQuit,
  Quit: log('Quit'),
}}};

async function until(fn, label) {
  for (let i = 0; i < 250; i++) {
    const value = fn();
    if (value) return value;
    await new Promise(r => setTimeout(r, 20));
  }
  throw Error('not found: ' + label + ' in: ' + document.body.innerText.slice(0, 400));
}
const text = s => until(() => document.body.innerText.includes(s), s);
const scope = () => [...document.querySelectorAll('dialog[open]')].at(-1) || document;
const button = name => until(() => [...scope().querySelectorAll('button')].find(b => !b.disabled && (b.getAttribute('aria-label') === name || b.textContent.trim() === name)), 'button ' + name);
const click = async name => (await button(name)).click();
const check = (ok, msg) => { if (!ok) throw Error(msg); };
const theme = t => { document.documentElement.dataset.theme = t; };
const forbidden = /\b(advanced|daemon|peers?|fingerprint|grants?|endpoints?|LAN|NAT|relay|mDNS|IP|port|dry[- ]run|shared name|last synced|next check|revision|refresh|keep file permissions|conflict policy)\b/i;

function assertCleanUI(where) {
  check(!document.querySelector('details'), `found <details> in ${where}`);
  const hit = document.body.innerText.match(forbidden);
  check(!hit, `forbidden word "${hit?.[0]}" in ${where}`);
}

async function shot(name, width = 980, height = 680) {
  document.body.dataset.qa = `shot:${name}:${width}:${height}`;
  await until(() => !document.body.dataset.qa, 'screenshot ' + name);
}

const waitFrames = (n = 3) => new Promise(resolve => {
  const step = i => i <= 0 ? resolve() : requestAnimationFrame(() => step(i - 1));
  step(n);
});

addEventListener('load', async () => {
  try {
    await text('sms’s MacBook');
    await text('Who can send to me');
    await text('When something arrives');
    await text('My devices, together');
    await text('Folders kept the same');
    await text('This app');
    await text('Hidden and blocked');
    await text('About');
    await text('old-report.pdf');
    await text('Old tablet');
    assertCleanUI('settings-initial');

    // Verify exact section order from SETTINGS.md.
    const headings = [...document.querySelectorAll('.s-section > .s-section-head > h2')].map(h => h.textContent.trim());
    const expectedHeadings = [
      'This device',
      'Who can send to me',
      'When something arrives',
      'My devices, together',
      'Folders kept the same',
      'This app',
      'Hidden and blocked',
      'About',
    ];
    check(JSON.stringify(headings) === JSON.stringify(expectedHeadings), `section order mismatch: ${JSON.stringify(headings)}`);

    // Verify no side tabs exist.
    check(!document.querySelector('.s-nav'), 'side navigation should be removed');

    // Verify About has only Version, Website, Licence.
    const aboutSection = [...document.querySelectorAll('.s-section')].find(s => s.textContent.includes('About'));
    const aboutLabels = [...aboutSection.querySelectorAll('.s-row-title')].map(el => el.textContent.trim());
    check(JSON.stringify(aboutLabels) === JSON.stringify(['Version', 'Website', 'Licence']), `unexpected About rows: ${JSON.stringify(aboutLabels)}`);

    // Verify exact visibility card copy.
    const radios = () => [...document.querySelectorAll('.s-vis-card[role="radio"]')];
    check(radios().length === 3, 'expected 3 visibility radio cards');
    check(radios()[0].textContent.includes('Everyone nearby') && radios()[0].textContent.includes('People nearby see this device. You accept each time.'), 'everyone copy mismatch');
    check(radios()[1].textContent.includes('My devices') && radios()[1].textContent.includes('Only devices you added can see it.'), 'mine copy mismatch');
    check(radios()[2].textContent.includes('Off') && radios()[2].textContent.includes('Nothing can arrive.'), 'off copy mismatch');

    // Capture full responsive & theme matrix at top and bottom.
    window.scrollTo(0, 0);
    await waitFrames();
    theme('light');
    await shot('top-720x480-light', 720, 480);
    theme('dark');
    await shot('top-720x480-dark', 720, 480);
    theme('light');
    await shot('top-980x680-light', 980, 680);
    theme('dark');
    await shot('top-980x680-dark', 980, 680);
    theme('light');
    await shot('top-1280x800-light', 1280, 800);
    theme('dark');
    await shot('top-1280x800-dark', 1280, 800);
    theme('light');
    await shot('top-1920x1080-light', 1920, 1080);
    theme('dark');
    await shot('top-1920x1080-dark', 1920, 1080);
    theme('light');
    await shot('top-420x740-light', 420, 740);

    // Scroll to middle section (Folders kept the same + This app) and capture.
    window.scrollTo(0, Math.round(document.documentElement.scrollHeight * 0.45));
    await waitFrames();
    theme('light');
    await shot('mid-980x680-light', 980, 680);
    theme('dark');
    await shot('mid-980x680-dark', 980, 680);

    // Scroll to bottom half and capture lower sections.
    window.scrollTo(0, document.documentElement.scrollHeight);
    await waitFrames();
    theme('light');
    await shot('bottom-980x680-light', 980, 680);
    theme('dark');
    await shot('bottom-980x680-dark', 980, 680);
    window.scrollTo(0, 0);
    theme('light');
    await waitFrames();

    // 1. This device: inline rename + Escape cancels rename, not Settings.
    const backBefore = window.__settingsFixture.backCount;
    await click('Rename this device');
    const renameInput = await until(() => document.querySelector('.s-rename-form input'), 'rename input');
    renameInput.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await until(() => !document.querySelector('.s-rename-form'), 'rename closed');
    check(window.__settingsFixture.backCount === backBefore, 'Escape inside rename called onBack');

    // Save a new device name.
    await click('Rename this device');
    const nameInput2 = await until(() => document.querySelector('.s-rename-form input'), 'rename input 2');
    const nativeSetter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    nativeSetter.call(nameInput2, 'Desk Mac');
    nameInput2.dispatchEvent(new Event('input', {bubbles: true}));
    await click('Save');
    await until(() => called('SetMyName').some(c => c[0] === 'Desk Mac'), 'SetMyName saved');
    await until(() => !!document.querySelector('.s-saved-badge[data-show]'), 'Saved flashed after rename');

    // Change picture: cancelled chooser must NOT flash Saved.
    await until(() => !document.querySelector('.s-saved-badge[data-show]'), 'saved badge hidden before picture cancel');
    state.cancelPicture = true;
    await click('Change picture');
    await until(() => called('ChooseMyPicture').length === 1, 'ChooseMyPicture cancelled');
    await new Promise(r => setTimeout(r, 150));
    check(!document.querySelector('.s-saved-badge[data-show]'), 'Saved flashed when picture chooser was cancelled');
    state.cancelPicture = false;

    // Change picture (real change) & Use my wallpaper.
    await click('Change picture');
    await until(() => called('ChooseMyPicture').length === 2, 'ChooseMyPicture saved');
    await until(() => !!document.querySelector('.s-saved-badge[data-show]'), 'Saved flashed after picture change');
    await click('Use my wallpaper');
    await until(() => called('ResetMyPicture').length === 1, 'ResetMyPicture');
    await until(() => !document.body.innerText.includes('Use my wallpaper'), 'Use my wallpaper hidden');

    // 2. Who can send to me: keyboard-only arrow navigation across radiogroup.
    radios()[0].focus();
    radios()[0].dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowRight', bubbles: true, cancelable: true}));
    await until(() => radios()[1].getAttribute('aria-checked') === 'true', 'mine checked via ArrowRight');
    check(document.activeElement === radios()[1], 'focus did not move to My devices');
    await shot('vis-mine-980x680-light', 980, 680);

    radios()[1].dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowRight', bubbles: true, cancelable: true}));
    await until(() => radios()[2].getAttribute('aria-checked') === 'true', 'off checked via ArrowRight');
    check(document.activeElement === radios()[2], 'focus did not move to Off');
    theme('dark');
    await shot('vis-off-980x680-dark', 980, 680);
    theme('light');

    radios()[2].dispatchEvent(new KeyboardEvent('keydown', {key: 'Home', bubbles: true, cancelable: true}));
    await until(() => radios()[0].getAttribute('aria-checked') === 'true', 'everyone checked via Home');

    // Failure path: SetVisibility returns "not available yet" -> reverts & shows plain words.
    state.failVisibility = 'not available yet';
    radios()[1].click();
    await text('This isn’t available in this version of MeDrop yet.');
    check(radios()[0].getAttribute('aria-checked') === 'true', 'visibility did not roll back on error');
    state.failVisibility = '';
    assertCleanUI('visibility-error');

    // Fixed state shows plain reason why choices are locked.
    window.__settingsFixture.home.listening.fixed = true;
    window.__settingsFixture.rerender();
    await text('Managed by how MeDrop was started, so this can’t be changed here.');
    window.__settingsFixture.home.listening.fixed = false;
    window.__settingsFixture.rerender();

    // 3. When something arrives: Save to (cancelled chooser must NOT flash Saved), conflict policy, Keep the original dates of files, Notify me.
    await until(() => !document.querySelector('.s-saved-badge[data-show]'), 'saved badge hidden before folder cancel');
    state.cancelFolder = true;
    await click('Change');
    await until(() => called('ChooseSaveFolder').length === 1, 'ChooseSaveFolder cancelled');
    await new Promise(r => setTimeout(r, 150));
    check(!document.querySelector('.s-saved-badge[data-show]'), 'Saved flashed when folder chooser was cancelled');
    state.cancelFolder = false;

    await click('Change');
    await until(() => called('ChooseSaveFolder').length === 2, 'ChooseSaveFolder saved');
    await text('Picked');
    await until(() => !!document.querySelector('.s-saved-badge[data-show]'), 'Saved flashed after folder change');

    const switchByLabel = label => [...document.querySelectorAll('label.row')].find(r => r.textContent.includes(label))?.querySelector('input[role="switch"]');

    const policySel = await until(() => document.querySelector('#conflict-policy'), 'conflict policy select');
    const policyOptions = [...policySel.options].map(o => o.textContent.trim());
    check(JSON.stringify(policyOptions) === JSON.stringify(['Keep both', 'Replace', 'Skip']), `unexpected policy options: ${JSON.stringify(policyOptions)}`);
    policySel.value = 'skip';
    policySel.dispatchEvent(new Event('change', {bubbles: true}));
    await until(() => called('UpdateConfig').some(c => c[0].includes('"skip"')), 'policy updated');

    const datesSwitch = await until(() => {
      const el = switchByLabel('Keep the original dates of files');
      return el && !el.disabled ? el : null;
    }, 'keep dates enabled');
    check(datesSwitch.checked === true, 'keep dates should start checked');
    datesSwitch.click();
    await until(() => called('UpdateConfig').some(c => c[0].includes('"preserve_times":false')), 'preserve_times updated');

    // Failure path: UpdateConfig fails -> rolls back & shows plain error.
    await until(() => !datesSwitch.disabled, 'keep dates ready for failure test');
    state.failConfig = 'boom';
    datesSwitch.click();
    await text('Couldn’t save that change. Try again.');
    check(!document.querySelector('#conflict-policy').closest('.row').querySelector('[role=alert]'), 'the error stands at another setting');
    state.failConfig = '';

    const notifySwitch = switchByLabel('Notify me');
    notifySwitch.click();
    check(window.__settingsFixture.notifications === false, 'onNotificationsChange not called');
    notifySwitch.click();
    check(window.__settingsFixture.notifications === true, 'onNotificationsChange not restored');

    // 4. My devices, together: Send over the internet live states + failure rollback.
    await text('Ready');
    window.__settingsFixture.home.remote = {on: true, state: 'connecting'};
    window.__settingsFixture.rerender();
    await text('Connecting');
    window.__settingsFixture.home.remote = {on: true, state: 'blocked'};
    window.__settingsFixture.rerender();
    await text('This network does not allow it');
    window.__settingsFixture.home.remote = {on: true, state: 'ready'};
    window.__settingsFixture.rerender();
    await text('Ready');

    const remoteSwitch = switchByLabel('Send over the internet');
    state.failRemote = 'not available yet';
    remoteSwitch.click();
    await until(() => called('SetRemote').length === 1, 'SetRemote attempted');
    await until(() => remoteSwitch.checked === true, 'remote switch rolled back');
    await text('This isn’t available in this version of MeDrop yet.');
    state.failRemote = '';
    remoteSwitch.click();
    await until(() => remoteSwitch.checked === false, 'remote turned off');
    await text('Off');

    // Shared clipboard happy + failure path.
    const clipSwitch = switchByLabel('Shared clipboard');
    check(clipSwitch && clipSwitch.checked === false, 'shared clipboard should start off');
    clipSwitch.click();
    await until(() => called('SetSharedClipboard').some(c => c[0] === true), 'shared clipboard enabled');
    state.failClipboard = 'not available yet';
    clipSwitch.click();
    await until(() => clipSwitch.checked === true, 'shared clipboard rolled back on error');
    state.failClipboard = '';

    // Wallpaper sharing.
    switchByLabel('Show my wallpaper on my other devices').click();
    await until(() => called('SetWallpaperSharing').length === 1, 'wallpaper sharing toggled');

    // 5. Folders kept the same: waiting ask error path, then success, detail sheet, Add folder flow.
    (await until(() => [...document.querySelectorAll('.s-folder-btn')].find(b => b.textContent.includes('Backups')), 'Backups ask')).click();
    await text('Wants to keep ‘Backups’ in sync here');
    await shot('sync-ask-980x620-light', 980, 620);
    await click('Choose');
    await until(() => scope().textContent.includes('Projects'), 'folder picked');
    state.failAnswerSync = true;
    await click('Allow');
    await until(() => document.body.innerText.includes('Couldn’t finish that folder request. Try again.'), 'plain sync action error shown');
    state.failAnswerSync = false;
    await click('Allow');
    await until(() => called('AnswerSync').length === 2, 'answered sync ask after retry');

    (await until(() => [...document.querySelectorAll('.s-folder-btn')].find(b => b.textContent.includes('Camera')), 'Camera row')).click();
    await text('Every 5 minutes');
    await click('Close');

    await click('Add folder');
    await text('Step 1 of 4');
    (await until(() => [...scope().querySelectorAll('.sync-pick')].find(b => b.textContent.includes('Pixel')), 'Pixel pick')).click();
    await text('Step 2 of 4');
    await click('Choose');
    await until(() => scope().textContent.includes('Projects'), 'source picked');
    await click('Next');
    await text('Step 3 of 4');
    await click('Next');
    await text('Step 4 of 4');
    await click('Start');
    await text('Start syncing?');
    await click('Start syncing');
    await text('Say yes on Pixel');
    await until(() => called('AddSyncWatch').length === 1, 'watch added after allowed');

    // 6. This app: one check for a new version, then its download and install.
    await click('Check now');
    await text('Couldn’t check');
    state.release = '';
    await click('Check now');
    await text('Up to date');
    state.release = '9.9.9';
    await click('Check now');
    await text('MeDrop 9.9.9 is out');
    await click('Update');
    await text('Downloading 9.9.9, 40%');
    state.update = {state: 'ready', version: '9.9.9', percent: 100};
    await text('MeDrop 9.9.9 is ready');
    await click('Restart to update');
    await text('Something is still being sent');
    check(called('StartUpdate').join() === '9.9.9' && called('InstallUpdate').length === 1, 'update calls');
    await shot('update');

    // Open when I log in (uses in-app Confirm), Right-click menu, Appearance, Quit MeDrop.
    const loginSwitch = switchByLabel('Open when I log in');
    loginSwitch.click();
    await text('Stop opening when you log in?');
    await click('Turn off');
    await until(() => called('RemoveAutostart').length === 1, 'autostart removed');

    await text('Send files straight from their right-click menu.');
    const menuSwitch = switchByLabel('Right-click menu');
    menuSwitch.click();
    await until(() => called('SetShareMenu').some(c => c[0] === true), 'share menu toggled');

    await click('Dark');
    check(document.documentElement.dataset.theme === 'dark', 'dark theme not applied');
    await click('Light');
    check(document.documentElement.dataset.theme === 'light', 'light theme not applied');
    await click('System');
    theme('light');

    await click('Quit');
    await until(() => called('Quit').length === 1, 'Quit called');

    // 7. Hidden and blocked: restore hidden items, handle 409 unblock error, then unblock and confirm section disappears!
    await click('Restore');
    await until(() => called('RestoreInboxReceipt').length === 1, 'restored first hidden item');
    await click('Restore');
    await until(() => called('RestoreInboxReceipt').length === 2, 'restored second hidden item');

    // 409 error path on Unblock.
    state.failUnblock = '409 blocked identity changed';
    await click('Unblock');
    await text('That list changed. Check the device again before unblocking.');
    state.failUnblock = '';
    await click('Unblock');
    await until(() => called('UnblockPeer').length === 2, 'unblocked device');
    await until(() => !document.body.innerText.includes('Hidden and blocked'), 'Hidden and blocked hidden when empty');

    // 8. About: Website opens.
    await click('moneytosms.github.io/MeDrop');
    await until(() => called('OpenWebsite').length === 1, 'OpenWebsite called');

    // Escape goes back from Settings.
    window.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    check(window.__settingsFixture.backCount === backBefore + 1, 'Escape did not call onBack');

    // Capture device tools (DeviceSync + DeviceAccess).
    window.__settingsFixture.showDeviceTools();
    await text('Kept in sync');
    await text('Add folder');
    await text('Save its files to');
    await text('It can send');
    await text('Let it see my Tailscale devices');
    assertCleanUI('device-tools');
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
