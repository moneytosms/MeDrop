// Drives the home screen and device page against a synthetic engine. No real device or state.
const pin = c => c.repeat(64);
const digest = c => c.repeat(64);
const calls = [];
const tinyImg = 'data:image/svg+xml,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="#3a506b"/><circle cx="42" cy="22" r="14" fill="#5bc0be"/></svg>');
const fakePics = {};
const fakeThumbs = {};
const view = {
  self: {name: 'helios', fingerprint: pin('e'), picture: '', picture_shared: true},
  listening: {asked: false, on: false, reachable: false},
  people: [], nearby: [], tailnet: [], incoming: [], sending: [], received: [], folder: '',
};
let revision = 1, dropFiles, handOver, picked = ['/synthetic/report.pdf'], clipboardText = '', down = '', engineStarts = 0;
let choosePicVersion = 0;
const set = patch => { Object.assign(view, patch); revision++; };
const log = (name, reply) => async (...args) => { calls.push([name, ...args]); return typeof reply === 'function' ? reply(...args) : reply; };
const called = name => calls.filter(c => c[0] === name).map(c => c.slice(1));

window.runtime = {OnFileDrop: fn => { dropFiles = fn; }, OnFileDropOff() {}, EventsOn: (name, fn) => { if (name === 'share-selection') handOver = fn; return () => {}; }};
const inboxTexts = {
  'inbox/x': '\u202ehttps://example.com/share?a=1&b=2\nsecond line',
  'inbox/y': '<script>alert(1)</script>\n\u0007rest of note',
};
let savedReceived = [];
window.go = {main: {App: {
  Home: async since => {
    if (down) throw Error(down);
    for (let i = 0; i < 100 && since === String(revision); i++) { await new Promise(r => setTimeout(r, 20)); if (down) throw Error(down); }
    return JSON.parse(JSON.stringify({revision: String(revision), ...view}));
  },
  StartEngine: async () => { engineStarts++; if (down) throw Error('no engine'); },
  RestartEngine: log('RestartEngine', () => { down = ''; }),
  SetReceiving: log('SetReceiving', on => set({listening: {asked: true, on, reachable: on}, folder: '/synthetic/Downloads'})),
  ChooseSaveFolder: log('ChooseSaveFolder'),
  PairWith: log('PairWith', name => set({pairing: {id: 'p1', name: name || 'Scanned', device: 'phone', state: 'connecting', incoming: false}})),
  ConfirmPairing: log('ConfirmPairing', () => set({pairing: {...view.pairing, state: 'waiting'}})),
  CancelPairing: log('CancelPairing', () => set({pairing: undefined})),
  PairingCode: async () => ({card: 'deviceshare://pair?x', qr_png: 'iVBORw0KGgoAAAANSUhEUgAAAQAAAAEAAQMAAABmvDolAAAABlBMVEX///8AAABVwtN+AAACPUlEQVR42uyYPY7tKBCFP+SAkCWwFDY2MrZ6YyyFJRASoHtGhe9o/H7yNu/dCpCb/pK6FKcOxSc+8VeGk6QXadPLl/kFriXbLQsBHdhJkKVBVunXn4SlgKi2+6KWOzND4tmS13ggAPgyIFwHsiyQeyKqJV9dWw8Adq9NUlF1DdXflNw3A/Py+jLC2dNW91C6VdTPt/vhAHAVUzhVZq6d/Vc5fThgFaUXADBwDS9ZmuNJgKqaUxnhmGXV8DU3evxqCwH4StCMjqp7q72vWWUhgDivBLieNuOIttZtJcB1bLsMAFXA65S89CAA+zw7U+2topIBpbM11gFcj1ub7cCsWt0Bsgrx/99hBUCypRBeADtcLqjebPP3Az0SJLNq0rD/9XgEeaktBEAcTCGdZwHAbL+DhQAnqe0Au7+Obbog6UvlQUDdGiC7spAl2EGVsBCAr9OqYZ338vaV8IOQLgA4VRPSRJAJ6dkS8YB7RT0A6BF2XzadEuTGXO6NdQEAUGMeA2x1h46TYCnAScPSnIODuXgdpHtFPQDojHCQrhehPVZVgc4/sBIQIcvsAWw6QHoFdbLKSgADfFGDRJREfAXp5h/WACR1CMe7CVzPlXpL89sBADAJOrhcMeSGXQ7WAd5TVt5C6lSkaTizykLAex6lK685ZbU06/YoYE72pDaFlOve6j7QXgjYDLBck22kt4FbDCgTIB5m66Viz5TyIADYMZfW/9PJIywHXFNWDaaTIBQ/e1aUFgI+8Yk/LP4dANzvXjKowkcFAAAAAElFTkSuQmCC'}),
  AnswerSync: log('AnswerSync', () => set({sync_asks: []})),
  AnswerIncoming: log('AnswerIncoming', () => set({incoming: view.incoming.slice(1)})),
  SetMine: log('SetMine', (peer, _pin, mine) => set({people: view.people.map(p => p.name === peer ? {...p, mine} : p)})),
  SetMyName: log('SetMyName', name => set({self: {...view.self, name: name || 'helios'}})),
  ChooseMyPicture: log('ChooseMyPicture'),
  ResetMyPicture: log('ResetMyPicture'),
  SetWallpaperSharing: log('SetWallpaperSharing', on => set({self: {...view.self, picture_shared: on}})),
  SetLabel: log('SetLabel', (peer, _pin, label) => set({people: view.people.map(p => p.name === peer ? {...p, label: label || undefined} : p)})),
  ChoosePicture: log('ChoosePicture', (_peer, targetPin) => {
    const v = 'chosen-' + (++choosePicVersion);
    fakePics[targetPin + ':' + v] = tinyImg;
    set({people: view.people.map(p => p.fingerprint === targetPin ? {...p, picture: v} : p)});
  }),
  ResetPicture: log('ResetPicture', (_peer, targetPin) => set({people: view.people.map(p => p.fingerprint === targetPin ? {...p, picture: ''} : p)})),
  Picture: async (targetPin, version) => fakePics[targetPin + ':' + version] || '',
  Thumbnail: async path => fakeThumbs[path] || '',
  PasteClipboard: log('PasteClipboard', async () => clipboardText),
  ShowReceived: log('ShowReceived'), InboxText: log('InboxText', p => inboxTexts[p] ?? 'hello'), CopyText: log('CopyText'),
  DismissReceived: log('DismissReceived', keys => {
    const drop = new Set(keys.map(k => k.transfer_key));
    savedReceived = view.received.slice();
    set({received: view.received.filter(r => !drop.has(r.transfer_key))});
  }),
  ClearReceived: log('ClearReceived', () => {
    savedReceived = view.received.slice();
    set({received: []});
  }),
  RestoreReceived: log('RestoreReceived', keys => {
    const want = new Set(keys.map(k => k.transfer_key));
    const restore = savedReceived.filter(r => want.has(r.transfer_key));
    const have = new Set(view.received.map(r => r.transfer_key));
    set({received: [...view.received, ...restore.filter(r => !have.has(r.transfer_key))]});
  }),
  Send: log('Send'), ChooseFiles: async () => picked, ChooseFolder: async () => '',
  QueueAction: log('QueueAction', (id, action) => {
    if (action === 'pause') set({sending: view.sending.map(s => s.id === id ? {...s, state: 'paused'} : s)});
    else if (action === 'resume') set({sending: view.sending.map(s => s.id === id ? {...s, state: 'sending'} : s)});
    else set({sending: view.sending.filter(s => s.id !== id)});
  }),
  Revoke: log('Revoke', name => set({people: view.people.filter(p => p.name !== name)})),
  InitialShareSelection: async () => [], Notify: log('Notify'), NativePairingCameraAvailable: async () => false,
  GetAutostart: async () => ({supported: true, installed: false}), InstallAutostart: log('InstallAutostart'), RemoveAutostart: log('RemoveAutostart'),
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
const gone = s => until(() => !document.body.innerText.includes(s), 'no ' + s);
const scope = () => [...document.querySelectorAll('dialog[open]')].at(-1) || document;
const button = name => until(() => [...scope().querySelectorAll('button')].find(b => !b.disabled && (b.getAttribute('aria-label') === name || b.textContent.trim() === name)), 'button ' + name);
const click = async name => (await button(name)).click();
const tile = name => until(() => [...document.querySelectorAll('.tile')].find(t => t.querySelector('strong')?.textContent === name), 'tile ' + name);
const check = (ok, message) => { if (!ok) throw Error(message + ' ' + JSON.stringify(calls.slice(-5))); };
const theme = t => { document.documentElement.dataset.theme = t; };
async function shot(name, width = 1024, height = 700) {
  document.body.dataset.qa = `shot:${name}:${width}:${height}`;
  await until(() => !document.body.dataset.qa, 'screenshot ' + name);
}
const drop = (el, files) => { const r = el.getBoundingClientRect(); dropFiles(r.x + r.width / 2, r.y + r.height / 2, files); };

addEventListener('load', async () => {
  try {
    theme('light');
    // 1. First-run screen keeps exact wording with the new look.
    await text('Receive files here?');
    await shot('home-01-first');
    await click('Turn on');

    // 2. Empty state: QR immediately on left, install command on right, chips below.
    await text('Scan with MeDrop on your other device');
    await text('Get MeDrop on it');
    await text('moneytosms.github.io/MeDrop');
    await click('Windows');
    await text('irm https://moneytosms.github.io/MeDrop/install.ps1 | iex');
    await click('Mac or Linux');
    await text('curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh');
    check(!!document.querySelector('.first-pair .qr'), 'empty state missing QR');
    await shot('home-02-empty');

    // Receiving off in empty state shows "Turn on receiving" in place of QR.
    set({listening: {asked: true, on: false, reachable: false}});
    await text('Turn on receiving');
    set({listening: {asked: true, on: true, reachable: true}, folder: '/synthetic/Downloads'});
    await text('Scan with MeDrop on your other device');

    // Inline self rename in header: Enter saves, Escape cancels, blur saves.
    await click('Rename this device');
    const selfInput = await until(() => document.querySelector('header input'), 'self rename input');
    selfInput.value = 'Should Cancel';
    selfInput.dispatchEvent(new Event('input', {bubbles: true}));
    selfInput.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await until(() => !document.querySelector('header input'), 'self rename cancelled');
    check(called('SetMyName').length === 0, 'Escape saved self name');
    await click('Rename this device');
    const selfInput2 = await until(() => document.querySelector('header input'), 'self rename input 2');
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(selfInput2, 'sms’s MacBook');
    selfInput2.dispatchEvent(new Event('input', {bubbles: true}));
    selfInput2.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}));
    await text('sms’s MacBook');
    check(called('SetMyName')[0][0] === 'sms’s MacBook', 'SetMyName not called');

    // 3. Pairing from nearby chip: Return does NOT confirm.
    set({nearby: [{name: 'Pixel', address: '192.168.1.8:49821', device: 'phone', os: 'android'}]});
    await click('Pixel');
    await text('Connecting');
    check(called('PairWith')[0].join() === 'Pixel,192.168.1.8:49821,', 'wrong nearby pair');
    set({pairing: {...view.pairing, state: 'compare', code: '482913'}});
    await text('482 913');
    await new Promise(r => setTimeout(r, 550));
    dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}));
    await new Promise(r => setTimeout(r, 50));
    check(called('ConfirmPairing').length === 0, 'Return confirmed pairing');
    await shot('home-03-code');
    await click('Yes, it’s mine');
    await text('Now say yes on the other one');
    check(called('ConfirmPairing')[0].join() === 'p1,true', 'wrong confirmation');

    // Set up rich device & chip list (with label, os, picture, tailnet online & offline, >6 chips cap).
    fakePics[pin('a') + ':v1'] = tinyImg;
    fakePics[pin('b') + ':v1'] = tinyImg;
    fakeThumbs['/synthetic/Downloads/IMG_2041.jpg'] = tinyImg;
    set({
      pairing: {...view.pairing, state: 'done'},
      nearby: [
        {name: 'studio-pc', address: '192.168.1.9:49821', device: 'computer', os: 'linux'},
        {name: 'Galaxy Tab', address: '192.168.1.10:49821', device: 'tablet', os: 'android'},
        {name: 'desk-mini', address: '192.168.1.11:49821', device: 'computer', os: 'darwin'},
        {name: 'nas-box', address: '192.168.1.12:49821', device: 'computer', os: 'linux'},
      ],
      tailnet: [
        {name: 'homeserver', device: 'computer', os: 'linux', online: true},
        {name: 'win-rig', device: 'computer', os: 'windows', online: true},
        {name: 'travel-phone', device: 'phone', os: 'android', online: true},
        {name: 'old-laptop', device: 'computer', os: 'darwin', online: false},
      ],
      people: [
        {name: 'pixel-raw', label: 'Pixel', device: 'phone', os: 'android', fingerprint: pin('a'), mine: true, presence: 'ready', picture: 'v1'},
        {name: 'pontus', device: 'computer', os: 'linux', fingerprint: pin('b'), mine: true, presence: 'ready', picture: 'v1'},
        {name: 'old-phone', label: 'Old phone', os: 'android', fingerprint: pin('c'), mine: true, presence: 'away'},
        {name: 'Asha', device: 'phone', os: 'ios', fingerprint: pin('d'), mine: false, presence: 'ready'},
      ],
    });
    await text('Connected');
    await gone('Connected');
    await text('Nearby and on Tailscale');
    check(document.querySelectorAll('.chip').length === 7, 'expected 6 chips + 1 overflow chip, got ' + document.querySelectorAll('.chip').length);
    check(!![...document.querySelectorAll('.chip')].find(c => c.textContent === '+1'), 'missing +1 overflow chip');
    check(!document.body.innerText.includes('old-laptop'), 'offline tailnet device shown in chips');
    check(!!(await tile('Old phone')).querySelector('.device-phone'), 'os=android should draw phone');
    check(!!(await tile('Old phone')).querySelector('.device-initial'), 'missing neutral initial when no picture');
    check((await tile('Pixel')).innerText.includes('Ready'), 'ready label missing');
    check((await tile('Old phone')).innerText.includes('Away, sends when back'), 'away label missing');
    check(!document.querySelector('details'), 'no <details> allowed anywhere');

    // Click tailnet chip -> install sheet (windows & phone & linux).
    await click('homeserver · needs MeDrop');
    await text('Get MeDrop on homeserver');
    await text('curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh');
    await click('Close');
    await click('win-rig · needs MeDrop');
    await text('irm https://moneytosms.github.io/MeDrop/install.ps1 | iex');
    await click('Copy');
    await text('Copied');
    await click('Close');

    // Drop files, held files, right-click handoff, Escape clears held, Ctrl/Cmd+O, paste.
    drop(await tile('pontus'), ['/synthetic/a.png']);
    await until(() => called('Send').length === 1, 'drop sends');
    check(called('Send')[0].join() === `pontus,${pin('b')},/synthetic/a.png,`, 'drop went elsewhere');

    drop(document.querySelector('header'), ['/synthetic/a.png', '/synthetic/b.png']);
    await text('Choose who gets it');
    (await tile('Asha')).click();
    await until(() => called('Send').length === 2, 'held sent to first');
    await button('Done');
    (await tile('Asha')).click();
    check(called('Send').length === 2, 'second tap sent twice');
    (await tile('pontus')).click();
    await until(() => called('Send').length === 3, 'held sent to second');
    await click('Done');
    await gone('Choose who gets it');

    // Ctrl/Cmd+O holds picked files; Escape clears.
    dispatchEvent(new KeyboardEvent('keydown', {key: 'o', metaKey: true, bubbles: true, cancelable: true}));
    await text('report.pdf');
    dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await gone('Choose who gets it');

    // Paste text holds it on home.
    const pasteEv = new Event('paste', {bubbles: true, cancelable: true});
    Object.defineProperty(pasteEv, 'clipboardData', {value: {getData: () => 'gate code 4417'}});
    dispatchEvent(pasteEv);
    await text('gate code 4417');
    await click('Don’t send');
    await gone('Choose who gets it');

    // Hand-off while app is open.
    handOver(['/synthetic/c.png']);
    await text('c.png');
    await click('Don’t send');

    // 4. Sending progress + Received thumbnails, dismiss, Undo, Clear, Undo.
    const send = {peer: 'pontus', fingerprint: pin('b'), kind: 'file', name: 'a.png', files: 1, bytes: 1000};
    const now = Date.now(), at = m => new Date(now - m * 60000).toISOString();
    set({
      sending: [{...send, id: 's1', sent: 640, state: 'sending'}, {...send, id: 's2', peer: 'Asha', fingerprint: pin('d'), sent: 0, state: 'asking'}],
      received: [
        {transfer_key: pin('a') + '-' + pin('1') + '-0', digest: digest('1'), name: 'IMG_2041.jpg', path: '/synthetic/Downloads/IMG_2041.jpg', kind: 'file', size: 9, sender: 'Pixel', received: at(2)},
        {transfer_key: pin('a') + '-' + pin('1') + '-1', digest: digest('2'), name: 'IMG_2042.jpg', path: '/synthetic/Downloads/IMG_2042.jpg', kind: 'file', size: 9, sender: 'Pixel', received: at(2)},
        {transfer_key: pin('a') + '-' + pin('2') + '-0', digest: digest('3'), name: 'url.txt', path: 'inbox/x', kind: 'url', size: 9, sender: 'pontus', received: at(14)},
        {transfer_key: pin('a') + '-' + pin('3') + '-0', digest: digest('4'), name: 'note.txt', path: 'inbox/y', kind: 'text', size: 9, sender: 'Asha', received: at(20)},
        {transfer_key: pin('a') + '-' + pin('4') + '-0', digest: digest('5'), name: 'lease-signed.pdf', path: '/synthetic/Downloads/lease-signed.pdf', kind: 'file', size: 9, sender: 'Asha', received: at(30)},
      ],
    });
    await text('Sending, 64%');
    await text('Waiting for a yes');
    await text('https://example.com/share?a=1&b=2');
    await text('<script>alert(1)</script>');
    check(document.querySelectorAll('.received').length === 4, 'one row per transfer');
    check(!!document.querySelector('.received-thumb img'), 'missing image thumbnail');
    check(!!(await tile('pontus')).querySelector('.tile-bar-fill'), 'missing progress bar');

    // Minimum click target check (32px).
    for (const btn of document.querySelectorAll('button')) {
      const r = btn.getBoundingClientRect();
      if (r.width > 0 && r.height > 0 && (r.width < 31.5 || r.height < 31.5)) {
        throw Error('button too small: ' + btn.textContent + ' ' + r.width + 'x' + r.height);
      }
    }

    await shot('home-light-1024', 1024, 700);
    await shot('home-light-1728', 1728, 1080);
    await shot('home-light-420', 420, 800);
    theme('dark');
    await shot('home-dark-1024', 1024, 700);
    theme('light');

    // Click row shows file / copies text.
    await click('Show IMG_2041.jpg');
    await click('Copy https://example.com/share?a=1&b=2');
    await text('Copied');
    check(called('ShowReceived')[0][0].endsWith('IMG_2041.jpg'), 'ShowReceived wrong path');
    check(called('CopyText').at(-1)[0] === inboxTexts['inbox/x'], 'CopyText wrong body');

    // Dismiss one row (no confirm) -> Undo restores it.
    await click('Hide lease-signed.pdf');
    await text('Undo');
    await until(() => called('DismissReceived').length === 1, 'DismissReceived called');
    check(called('DismissReceived')[0][0][0].digest === digest('5'), 'dismiss missing digest');
    await click('Undo');
    await text('lease-signed.pdf');
    check(called('RestoreReceived')[0][0][0].digest === digest('5'), 'restore missing digest');

    // Clear all -> Undo stays visible and restores all.
    await click('Clear');
    await text('Undo');
    await until(() => called('ClearReceived').length === 1, 'ClearReceived called');
    await click('Undo');
    await text('IMG_2041.jpg');

    // Another device asks to sync a folder: closing keeps it for later, allowing needs a folder.
    set({sync_asks: [{id: 'ask1', peer: 'pontus', label: 'pontus', fingerprint: pin('b'), name: 'photos'}]});
    await text('Wants to keep ‘photos’ in sync here');
    check([...scope().querySelectorAll('button')].find(b => b.textContent === 'Allow').disabled, 'Allow without a folder');
    await click('Close');
    await gone('Wants to keep');
    set({sync_asks: [{id: 'ask2', peer: 'pontus', label: 'pontus', fingerprint: pin('b'), name: 'photos'}]});
    await click('Not now');
    await until(() => called('AnswerSync').length === 1, 'AnswerSync called');
    check(called('AnswerSync')[0].join() === 'ask2,false,', 'wrong sync answer');

    // Done & failure states on cards.
    set({sending: [{...send, id: 's1', sent: 1000, state: 'done', skipped: 2}, view.sending[1]]});
    await text('Sent, 2 skipped');
    check(!!(await tile('pontus')).dataset.done, 'done state missing');
    set({sending: [{...send, id: 's3', sent: 0, state: 'failed', error: 'dial tcp 10.0.0.1:1: refused'}, ...view.sending]});
    await text('Can’t reach it');
    check(!document.body.innerText.includes('10.0.0.1'), 'address leaked');

    // 5. Device page (full page, replaces PersonSheet).
    const big = {...send, id: 's4', name: 'archive.tar', bytes: 470_400_000};
    const savedSending = view.sending;
    set({sending: [{...big, sent: 16_800_000, state: 'sending'}, ...savedSending]});
    const pontusTile = await tile('pontus');
    pontusTile.focus();
    pontusTile.click();
    await text('Send files');
    await text('Clipboard');
    await text('Whose is it');
    await text('Security code');
    await text('Pause');
    await shot('device-light-1024', 1024, 700);
    theme('dark');
    await shot('device-dark-1024', 1024, 700);
    theme('light');

    // Pause and resume on device page.
    await click('Pause');
    await text('Resume');
    check(called('QueueAction').at(-1).join() === 's4,pause', 'pause failed');
    await click('Resume');
    await text('Pause');
    check(called('QueueAction').at(-1).join() === 's4,resume', 'resume failed');

    // Empty clipboard shows "Nothing to send"; populated clipboard sends.
    clipboardText = '';
    await click('Clipboard');
    await text('Nothing to send');
    clipboardText = 'copied line';
    await click('Clipboard');
    await until(() => called('Send').at(-1)[3] === 'copied line', 'clipboard send');

    // Change picture reveals "Use its own"; reset removes it.
    await click('Change picture');
    await text('Use its own');
    await click('Use its own');
    await gone('Use its own');

    // Security code sheet opens without <details>.
    await click('Show');
    await text(pin('b').slice(0, 4));
    await click('Close');

    // Dropping files on device page sends to this device.
    drop(document.querySelector('.device-page'), ['/synthetic/on-page.pdf']);
    await until(() => called('Send').at(-1)[2][0] === '/synthetic/on-page.pdf', 'drop on device page');

    // Inline label rename on device page.
    await click('Rename device');
    const devInput = await until(() => document.querySelector('.device-rename'), 'device rename input');
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(devInput, 'Work laptop');
    devInput.dispatchEvent(new Event('input', {bubbles: true}));
    devInput.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}));
    await text('Work laptop');
    check(called('SetLabel')[0][2] === 'Work laptop', 'SetLabel not called');

    // Text draft survives incoming ask sheet on top.
    await click('Text');
    const area = await until(() => document.querySelector('textarea'), 'text area');
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(area, 'keep draft');
    area.dispatchEvent(new Event('input', {bubbles: true}));
    set({incoming: [{id: 'q1', peer: 'Asha', fingerprint: pin('d'), name: 'beach.jpg', kind: 'file', size: 5, files: 12, bytes: 48200000}]});
    await text('12 files');
    await new Promise(r => setTimeout(r, 550));
    dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await gone('12 files');
    check(document.querySelector('textarea')?.value === 'keep draft', 'draft lost');
    await click('Send');
    await until(() => !document.querySelector('dialog'), 'text sheet closed');

    // Escape goes back from device page and returns focus to the tile.
    dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await text('My devices');
    await until(() => document.activeElement?.dataset?.pin === pin('b'), 'focus returned to tile');

    // Add device sheet includes "On your Tailscale" with offline devices marked "Offline".
    await click('Add device');
    await until(() => document.querySelector('.qr'), 'add qr');
    await text('On your Tailscale');
    await text('old-laptop');
    await text('Offline');
    await shot('add-light-1024', 1024, 700);
    await click('Close');

    // Remove device two-step confirm.
    (await tile('Asha')).click();
    await click('Remove Asha');
    check(!called('Revoke').length, 'removed immediately');
    await click('Really remove?');
    await text('My devices');
    check(called('Revoke')[0].join() === `Asha,${pin('d')}`, 'wrong device revoked');

    // Fixed listener never offers "Turn on receiving".
    set({listening: {asked: true, on: false, reachable: false, fixed: true}});
    await click('Add device');
    await text('Connect to Wi-Fi first');
    check(!scope().innerText.includes('Turn on receiving'), 'fixed listener offered Turn on receiving');
    await click('Close');

    // Engine stopped / old states.
    const started = engineStarts;
    down = 'local daemon did not respond';
    set({});
    await text('MeDrop stopped');
    check(engineStarts === started + 1, 'engine starts ' + engineStarts);
    down = 'daemon rejected the request (HTTP 404)';
    await text('MeDrop was updated');
    await click('Finish updating');
    await tile('Work laptop');

    document.body.dataset.qa = 'pass';
  } catch (error) {
    document.body.dataset.qa = 'fail:' + error.message;
  }
});
