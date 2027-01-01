// Drives the home screen and device page against a synthetic engine. No real device or state.
const pin = c => c.repeat(64);
const digest = c => c.repeat(64);
const calls = [];
const tinyImg = 'data:image/svg+xml,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="#3a506b"/><circle cx="42" cy="22" r="14" fill="#5bc0be"/></svg>');
const fakePics = {};
const fakeThumbs = {};
const view = {
  self: {name: 'helios', fingerprint: pin('e'), address: '192.168.1.20:49821', picture: '', picture_shared: true},
  listening: {asked: false, on: false, reachable: false},
  visibility: 'everyone', remote: {on: true, state: 'ready'}, stale: false, people: [], nearby: [], tailnet: [], incoming: [], sending: [], received: [], folder: '',
};
let revision = 1, dropFiles, handOver, picked = ['/synthetic/report.pdf'], clipboardText = '', down = '', engineStarts = 0, closing = 0, guestFails = '', sendFails = '', answerFails = '';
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
  SetMyKind: log('SetMyKind'),
  Home: async since => {
    if (down) throw Error(down);
    for (let i = 0; i < 100 && since === String(revision); i++) { await new Promise(r => setTimeout(r, 20)); if (down) throw Error(down); }
    return JSON.parse(JSON.stringify({revision: String(revision), ...view}));
  },
  StartEngine: async () => { engineStarts++; if (closing && !--closing) down = ''; if (down) throw Error('no engine'); },
  RestartEngine: log('RestartEngine', () => { down = ''; }),
  SetReceiving: log('SetReceiving', on => set({listening: {asked: true, on, reachable: on}, visibility: on ? 'everyone' : 'off', folder: '/synthetic/Downloads'})),
  ChooseSaveFolder: log('ChooseSaveFolder'),
  PairWith: log('PairWith', name => set({pairing: {id: 'p1', name: name || 'Scanned', device: 'phone', state: 'connecting', incoming: false}})),
  ConfirmPairing: log('ConfirmPairing', () => set({pairing: {...view.pairing, state: 'waiting'}})),
  CancelPairing: log('CancelPairing', () => set({pairing: undefined})),
  PairingCode: async () => ({card: 'deviceshare://pair?x', qr_png: 'iVBORw0KGgoAAAANSUhEUgAAAQAAAAEAAQMAAABmvDolAAAABlBMVEX///8AAABVwtN+AAACPUlEQVR42uyYPY7tKBCFP+SAkCWwFDY2MrZ6YyyFJRASoHtGhe9o/H7yNu/dCpCb/pK6FKcOxSc+8VeGk6QXadPLl/kFriXbLQsBHdhJkKVBVunXn4SlgKi2+6KWOzND4tmS13ggAPgyIFwHsiyQeyKqJV9dWw8Adq9NUlF1DdXflNw3A/Py+jLC2dNW91C6VdTPt/vhAHAVUzhVZq6d/Vc5fThgFaUXADBwDS9ZmuNJgKqaUxnhmGXV8DU3evxqCwH4StCMjqp7q72vWWUhgDivBLieNuOIttZtJcB1bLsMAFXA65S89CAA+zw7U+2topIBpbM11gFcj1ub7cCsWt0Bsgrx/99hBUCypRBeADtcLqjebPP3Az0SJLNq0rD/9XgEeaktBEAcTCGdZwHAbL+DhQAnqe0Au7+Obbog6UvlQUDdGiC7spAl2EGVsBCAr9OqYZ338vaV8IOQLgA4VRPSRJAJ6dkS8YB7RT0A6BF2XzadEuTGXO6NdQEAUGMeA2x1h46TYCnAScPSnIODuXgdpHtFPQDojHCQrhehPVZVgc4/sBIQIcvsAWw6QHoFdbLKSgADfFGDRJREfAXp5h/WACR1CMe7CVzPlXpL89sBADAJOrhcMeSGXQ7WAd5TVt5C6lSkaTizykLAex6lK685ZbU06/YoYE72pDaFlOve6j7QXgjYDLBck22kt4FbDCgTIB5m66Viz5TyIADYMZfW/9PJIywHXFNWDaaTIBQ/e1aUFgI+8Yk/LP4dANzvXjKowkcFAAAAAElFTkSuQmCC'}),
  AnswerSync: log('AnswerSync', () => set({sync_asks: []})),
  AnswerIncoming: log('AnswerIncoming', () => { if (answerFails) throw Error(answerFails); set({incoming: view.incoming.slice(1)}); }),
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
  Send: log('Send', () => { if (sendFails) throw Error(sendFails); }), ChooseFiles: async () => picked, ChooseFolder: async () => '/synthetic/album',
  SendNearby: log('SendNearby'), QRCode: log('QRCode', () => window.go.main.App.PairingCode().then(c => c.qr_png)),
  SetVisibility: log('SetVisibility', visibility => set({visibility, listening: {...view.listening, on: visibility !== 'off'}})),
  OpenGuest: log('OpenGuest', files => {
    if (guestFails) throw Error(guestFails);
    set({guest: {url: 'http://192.168.1.20:51000/#key', expires: new Date(Date.now() + 6e5).toISOString(), files: files || [], visited: false}});
    return view.guest;
  }),
  AddGuestFiles: log('AddGuestFiles', files => set({guest: {...view.guest, files: [...view.guest.files, ...files]}})),
  CloseGuest: log('CloseGuest', () => set({guest: undefined})),
  PrivateInterfaces: async () => [{name: 'en0', address: '192.168.1.20', vpn: false}, {name: 'utun4', address: '100.64.0.2', vpn: true}],
  TailscaleCandidates: async () => ({available: true}), CanStartDaemon: async () => true,
  StartPrivateDaemon: log('StartPrivateDaemon', () => { throw Error('local daemon is already running'); }),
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
// Whether a click there reaches the button.
const onTop = async name => { const b = await button(name), r = b.getBoundingClientRect(); return document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2)?.closest('button') === b; };
const dev = name => until(() => [...document.querySelectorAll('.dev:not([data-leaving]) .dev-hit')].find(t => t.querySelector('strong')?.textContent === name), 'device ' + name);
const noDev = name => until(() => ![...document.querySelectorAll('.dev .dev-hit strong')].some(t => t.textContent === name), 'no device ' + name);
const thing = name => until(() => [...document.querySelectorAll('.thing:not([inert]) .thing-hit')].find(t => t.getAttribute('aria-label') === name), 'thing ' + name);
const check = (ok, message) => { if (!ok) throw Error(message + ' ' + JSON.stringify(calls.slice(-5))); };
const theme = t => { document.documentElement.dataset.theme = t; };
async function shot(name, width = 1024, height = 700) {
  document.body.dataset.qa = `shot:${name}:${width}:${height}`;
  await until(() => !document.body.dataset.qa, 'screenshot ' + name);
}
const drop = (el, files) => { const r = el.getBoundingClientRect(); dropFiles(r.x + r.width / 2, r.y + r.height / 2, files); };
const middle = el => { const r = el.getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2]; };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const press = (key, more = {}, el = window) => el.dispatchEvent(new KeyboardEvent('keydown', {key, bubbles: true, cancelable: true, ...more}));
function type(el, value) {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), 'value').set.call(el, value);
  el.dispatchEvent(new Event('input', {bubbles: true}));
}
// A hand that takes a thing and carries it somewhere. Made-up pointers cannot be captured.
Element.prototype.setPointerCapture = () => {};
const pointer = (el, kind, [x, y]) => el.dispatchEvent(new PointerEvent('pointer' + kind, {pointerId: 7, button: 0, clientX: x, clientY: y, bubbles: true, cancelable: true}));
const release = (el, to) => { pointer(el, 'up', to); el.dispatchEvent(new MouseEvent('click', {detail: 1, bubbles: true})); };
async function carry(el, to, letGo = true) {
  const from = middle(el);
  pointer(el, 'down', from);
  for (let i = 1; i <= 6; i++) { pointer(el, 'move', [from[0] + (to[0] - from[0]) * i / 6, from[1] + (to[1] - from[1]) * i / 6]); await sleep(16); }
  if (letGo) release(el, to);
}
const PEOPLE = [
  {name: 'pixel-raw', label: 'Pixel', device: 'phone', os: 'android', fingerprint: pin('a'), mine: true, presence: 'ready', picture: 'v1'},
  {name: 'pontus', device: 'computer', os: 'linux', fingerprint: pin('b'), mine: true, presence: 'ready', picture: 'v1'},
  {name: 'old-phone', label: 'Old phone', os: 'android', fingerprint: pin('c'), mine: true, presence: 'away'},
  {name: 'Asha', device: 'phone', os: 'ios', fingerprint: pin('d'), mine: false, presence: 'ready'},
];
const ON = {asked: true, on: true, reachable: true};

addEventListener('load', async () => {
  try {
    theme('light');
    // 1. The first question.
    await text('Receive files here?');
    await text('helios');
    check(!document.querySelector('.top'), 'the top line shows before the first answer');
    await shot('home-01-first');
    await click('Turn on');
    check(called('SetReceiving')[0][0] === true, 'Turn on did not turn on');

    // 2. Nobody yet: a code to scan, and how to get MeDrop on the other device.
    await text('Open MeDrop on your other device');
    await until(() => document.querySelector('img.self-code'), 'code on the empty desk');
    check(!!document.querySelector('.band'), 'nothing looks around while nobody is there');
    await shot('home-02-empty');
    await click('Get MeDrop on it');
    await text('moneytosms.github.io/MeDrop');
    await click('Windows');
    await text('irm https://moneytosms.github.io/MeDrop/install.ps1 | iex');
    await click('Mac or Linux');
    await text('curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh');
    await click('Close');

    set({listening: {asked: true, on: false, reachable: false}, visibility: 'off'});
    await text('Nothing can arrive');
    await click('Turn on receiving');
    await text('Open MeDrop on your other device');
    set({listening: {...ON, reachable: false}, visibility: 'everyone'});
    await text('Not on Wi-Fi');
    await text('Nearby devices need Wi-Fi, a hotspot, or Tailscale');
    await gone('Get MeDrop on it');
    check(!document.body.innerText.includes('Click a device'), 'no network still says what to click');
    set({listening: ON, folder: '/synthetic/Downloads'});
    await text('Open MeDrop on your other device');

    // This device's name: Escape keeps it, Return saves it.
    await click('Rename this device');
    const selfInput = await until(() => document.querySelector('header input'), 'self rename input');
    type(selfInput, 'Should Cancel');
    press('Escape', {}, selfInput);
    await until(() => !document.querySelector('header input'), 'self rename cancelled');
    check(called('SetMyName').length === 0, 'Escape saved self name');
    await click('Rename this device');
    const selfInput2 = await until(() => document.querySelector('header input'), 'self rename input 2');
    type(selfInput2, 'sms’s MacBook');
    press('Enter', {}, selfInput2);
    await text('sms’s MacBook');
    check(called('SetMyName')[0][0] === 'sms’s MacBook', 'SetMyName not called');

    // Who can see me: three choices, one click away.
    await click('Who can send to me: Everyone nearby');
    await text('Only devices you added can see it');
    check(document.activeElement?.getAttribute('aria-checked') === 'true', 'the menu does not start at the choice');
    press('Escape', {}, document.activeElement);
    await gone('Only devices you added can see it');
    await click('Who can send to me: Everyone nearby');
    (await until(() => [...document.querySelectorAll('[role=menuitemradio]')].find(b => b.innerText.includes('My devices')), 'My devices')).click();
    await button('Who can send to me: My devices');
    check(called('SetVisibility').join() === 'mine', 'wrong visibility');

    // 3. A device further back connects with one click. Return alone never says yes.
    set({nearby: [{name: 'Pixel', address: '192.168.1.8:49821', device: 'phone', os: 'android'}]});
    const early = await dev('Pixel');
    check(!!early.closest('.dev').dataset.back, 'a device that is not added stands in front');
    await text('Not added yet');
    const place = early.closest('.dev');
    early.click();
    await text('Connecting');
    check(called('PairWith')[0].join() === 'Pixel,192.168.1.8:49821,', 'wrong nearby pair');
    set({pairing: {...view.pairing, state: 'compare', code: '482913'}});
    await until(() => document.querySelector('output .sr')?.textContent === '482 913', 'the code');
    await sleep(550);
    press('Enter');
    await sleep(50);
    check(called('ConfirmPairing').length === 0, 'Return confirmed pairing');
    await shot('home-03-code');
    await click('Yes, it’s mine');
    await text('Now say yes on the other one');
    check(called('ConfirmPairing')[0].join() === 'p1,true', 'wrong confirmation');
    fakePics[pin('a') + ':v1'] = tinyImg;
    fakePics[pin('b') + ':v1'] = tinyImg;
    fakeThumbs['/synthetic/Downloads/IMG_2041.jpg'] = tinyImg;
    set({pairing: {...view.pairing, state: 'done'}, nearby: [], people: [{...PEOPLE[0], name: 'Pixel', label: undefined}]});
    await text('Connected');
    await gone('Connected');
    check((await dev('Pixel')).closest('.dev') === place && !place.dataset.back, 'the connected device is not the one that stood there');
    // It can also go wrong.
    for (const [patch, words] of [[{state: 'declined'}, 'Not connected'], [{state: 'failed', reason: 'not reachable'}, 'Can’t reach it. Use the same Wi-Fi, or Tailscale on both'], [{state: 'failed', reason: 'dial 10.0.0.1'}, 'Didn’t connect']]) {
      set({pairing: {id: 'p2', name: 'Den', device: 'computer', incoming: true, ...patch}});
      await text(words);
      check(!document.body.innerText.includes('10.0.0.1'), 'address leaked');
      await click('Close');
      await gone(words);
    }

    // 4. A full desk, every kind of device and state.
    const evil = '\u202e<img src=x onerror=document.title=1>';
    set({
      nearby: [
        {name: 'studio-pc', address: '192.168.1.9:49821', device: 'computer', os: 'linux'},
        {name: 'Tim', address: '', device: 'phone', app: 'localsend', id: 'ls1'},
        {name: evil, address: '192.168.1.13:49821', device: 'tablet'},
      ],
      tailnet: [
        {name: 'homeserver', device: 'computer', os: 'linux', online: true},
        {name: 'win-rig', device: 'computer', os: 'windows', online: true},
        {name: 'old-laptop', device: 'computer', os: 'darwin', online: false},
      ],
      people: PEOPLE,
    });
    const status = async name => (await dev(name)).querySelector('.dev-status').textContent;
    check(!!(await dev('Old phone')).closest('.dev').querySelector('.fig-phone'), 'os=android should draw phone');
    check(await status('Pixel') === 'Ready', 'ready label missing');
    check(await status('Old phone') === 'Away, sends when back', 'away label missing');
    check(await status('Tim') === 'LocalSend', 'LocalSend label missing');
    await dev(evil.slice(1));
    check(!document.querySelector('.dev img[src=x]') && document.title !== '1', 'a name became HTML');
    check(!document.body.innerText.includes('homeserver'), 'a device without MeDrop stands on the desk');
    check(!document.querySelector('details'), 'no <details> allowed anywhere');
    set({people: [{...PEOPLE[0], via: 'internet'}, {...PEOPLE[1], presence: 'unknown'}, ...PEOPLE.slice(2)]});
    await text('Ready, over the internet');
    await text('Looking for it');
    set({people: PEOPLE});
    // The arrow keys walk along the desk.
    (await dev('Pixel')).focus();
    press('ArrowRight', {}, document.activeElement);
    check(document.activeElement === await dev('pontus'), 'arrow keys do not move along the desk');

    // Receiving off or no network, with devices there.
    set({listening: {asked: true, on: false, reachable: true}, visibility: 'off'});
    await text('Receiving is off');
    await click('Turn on');
    await gone('Receiving is off');
    set({listening: {...ON, reachable: false}});
    await text('Not on Wi-Fi. Nearby devices need Wi-Fi, a hotspot, or Tailscale');
    set({listening: ON, visibility: 'everyone'});
    await gone('Not on Wi-Fi');

    // 5. Dropping files on a device sends them there.
    drop(await dev('pontus'), ['/synthetic/a.png']);
    await until(() => called('Send').length === 1, 'drop sends');
    check(called('Send')[0].join() === `pontus,${pin('b')},/synthetic/a.png,`, 'drop went elsewhere');
    await until(() => document.querySelector('.flyer'), 'nothing flies into the device');
    await until(() => !document.querySelector('.flyer'), 'the thing never lands');
    drop(await dev('Tim'), ['/synthetic/a.png']);
    await until(() => called('SendNearby').length === 1, 'drop on LocalSend');
    check(called('SendNearby')[0].join() === 'ls1,/synthetic/a.png,', 'wrong LocalSend');
    sendFails = 'not a regular file';
    drop(await dev('pontus'), ['/synthetic/dev']);
    await text('Some of that can’t be sent');
    sendFails = 'daemon rejected the request (HTTP 400): missing source';
    drop(await dev('pontus'), ['/synthetic/gone']);
    await text('That file was moved or deleted');
    sendFails = '';
    await click('Dismiss');
    // Files over the window: the device under them is the one that gets them.
    const files = new DataTransfer();
    files.items.add(new File(['x'], 'x'));
    const [px, py] = middle(await dev('pontus'));
    dispatchEvent(new DragEvent('dragenter', {dataTransfer: files}));
    dispatchEvent(new DragEvent('dragover', {dataTransfer: files, clientX: px, clientY: py}));
    await until(() => document.querySelector('.desk[data-carrying]'), 'the desk ignores files over it');
    dispatchEvent(new DragEvent('dragleave', {dataTransfer: files}));
    await until(() => !document.querySelector('.desk[data-carrying]'), 'the desk still waits for files');

    // Dropped next to a device, they wait on the desk until somebody is chosen.
    drop(document.querySelector('header'), ['/synthetic/a.png', '/synthetic/b.png']);
    await text('Choose who gets it');
    await text('2 files');
    (await dev('Asha')).click();
    await until(() => called('Send').length === 4, 'held sent to first');
    await button('Done');
    (await dev('Asha')).click();
    await sleep(50);
    check(called('Send').length === 4, 'second click sent twice');
    await carry(await thing('Waiting: 2 files'), middle(await dev('pontus')));
    await until(() => called('Send').length === 5, 'carried to second');
    check(called('Send')[4].join() === `pontus,${pin('b')},/synthetic/a.png,/synthetic/b.png,`, 'carried elsewhere');
    await click('Done');
    await gone('Choose who gets it');
    // Files for a device that is not added yet: connect first, the files wait.
    drop(await dev('studio-pc'), ['/synthetic/late.pdf']);
    await text('Connecting');
    check(called('PairWith').at(-1)[0] === 'studio-pc' && called('Send').length === 5, 'sent before connecting');
    await click('Close');
    await until(() => !document.querySelector('dialog[open]'), 'sheet closed');
    await text('late.pdf');
    press('Escape');
    await gone('Choose who gets it');

    // Ctrl/Cmd+O holds picked files, pasted text waits too, and so does what another app hands over.
    press('o', {metaKey: true});
    await text('report.pdf');
    press('Escape');
    await gone('Choose who gets it');
    const pasteEv = new Event('paste', {bubbles: true, cancelable: true});
    Object.defineProperty(pasteEv, 'clipboardData', {value: {getData: () => 'gate code 4417'}});
    dispatchEvent(pasteEv);
    await text('gate code 4417');
    await click('Don’t send');
    await gone('Choose who gets it');
    handOver(['/synthetic/c.png']);
    await text('c.png');
    await click('Don’t send');

    // 6. A LocalSend device: files or text.
    (await dev('Tim')).click();
    await text('This device uses the LocalSend app');
    await click('Text');
    type(await until(() => document.querySelector('textarea'), 'text area'), 'hi Tim');
    await click('Send');
    await until(() => called('SendNearby').length === 2, 'text to LocalSend');
    check(called('SendNearby')[1].join() === 'ls1,,hi Tim', 'wrong text to LocalSend');
    await until(() => !document.querySelector('dialog[open]'), 'sheet closed');

    // 7. What a device is doing stands under its name.
    const send = {peer: 'pontus', fingerprint: pin('b'), kind: 'file', name: 'a.png', files: 1, bytes: 1000};
    const now = Date.now(), at = m => new Date(now - m * 60000).toISOString();
    const received = [
      {transfer_key: pin('a') + '-' + pin('1') + '-0', digest: digest('1'), name: 'IMG_2041.jpg', path: '/synthetic/Downloads/IMG_2041.jpg', kind: 'file', size: 9, sender: 'pixel-raw', received: at(2)},
      {transfer_key: pin('a') + '-' + pin('1') + '-1', digest: digest('2'), name: 'IMG_2042.jpg', path: '/synthetic/Downloads/IMG_2042.jpg', kind: 'file', size: 9, sender: 'pixel-raw', received: at(2)},
      {transfer_key: pin('b') + '-' + pin('2') + '-0', digest: digest('3'), name: 'url.txt', path: 'inbox/x', kind: 'url', size: 9, sender: 'pontus', received: at(14)},
      {transfer_key: pin('d') + '-' + pin('3') + '-0', digest: digest('4'), name: 'note.txt', path: 'inbox/y', kind: 'text', size: 9, sender: 'Asha', received: at(20)},
      {transfer_key: 'localsend-9-0', digest: digest('5'), name: 'lease-signed.pdf', path: '/synthetic/Downloads/lease-signed.pdf', kind: 'file', size: 9, sender: 'Tim (LocalSend)', received: at(30)},
    ];
    set({received, sending: [{...send, id: 's1', sent: 640, state: 'sending', files: 200}, {...send, id: 's2', peer: 'Asha', fingerprint: pin('d'), sent: 0, state: 'asking'}, {...send, id: 's9', peer: 'Tim', fingerprint: pin('9'), sent: 0, state: 'waiting'}]});
    await text('Sending 200 files, 64%');
    check(await status('Asha') === 'Waiting for a yes' && await status('Tim') === 'Waiting', 'wrong words while sending');
    check(!!(await dev('pontus')).querySelector('.dev-line'), 'missing progress line');
    check(getComputedStyle(await dev('pontus')).getPropertyValue('--wails-drop-target').trim() === 'drop', 'devices do not take files');
    const phases = [
      [[{...send, id: 's1', sent: 500, state: 'sending'}, {...send, id: 's5', sent: 0, state: 'waiting'}, {...send, id: 's6', sent: 100, state: 'sending'}], 'Sending 3 things, 20%'],
      [[{...send, id: 's1', sent: 500, state: 'paused'}], 'Paused'],
      [[{...send, id: 's8', sent: 0, state: 'waiting'}], 'Waiting'],
      [[{...send, id: 's8', sent: 0, state: 'waiting', error: 'receiver status 507'}], 'Can’t save there. Is it full?'],
      [[{...send, id: 's8', sent: 0, state: 'waiting', error: 'open /synthetic/a.png: permission denied'}], 'Can’t read the file'],
      [[{...send, id: 's8', sent: 0, state: 'waiting', error: 'lstat /synthetic/a.png: no such file or directory'}], 'The file changed or is gone'],
    ];
    for (const [sending, words] of phases) {
      set({sending});
      await until(() => [...document.querySelectorAll('.dev-hit')].find(d => d.dataset.pin === pin('b'))?.querySelector('.dev-status').textContent === words, words);
    }
    set({sending: [{...send, id: 's3', sent: 600, state: 'sending'}]});
    await text('Sending, 60%');
    set({sending: [{...send, id: 's3', sent: 0, state: 'paused'}]}); // the engine stops counting while it is paused
    await text('Paused');
    await sleep(900);
    check((await dev('pontus')).querySelector('.dev-line i').style.transform.includes('.6'), 'a pause lost the progress');
    set({sending: [{...send, id: 's4', peer: 'Tim', fingerprint: pin('9'), sent: 1000, state: 'done'}]});
    const tim = await dev('Tim');
    await until(() => tim.querySelector('.dev-status').textContent === 'Sent', 'Sent on a LocalSend device');
    set({sending: [{...send, id: 's7', sent: 990, state: 'sending'}]});
    await text('Sending, 97%'); // never full before it is there
    set({sending: [{...send, id: 's7', sent: 1000, state: 'done', skipped: 2}]});
    await text('Sent, 2 skipped');
    check(!!(await dev('pontus')).dataset.done, 'done state missing');

    // What did not go comes back onto the desk with a plain reason and a way to try again.
    const bad = [
      [{state: 'failed', error: 'dial tcp 10.0.0.1:1: refused'}, 'Can’t reach it'], [{state: 'failed', error: 'source changed'}, 'The file changed or is gone'],
      [{state: 'failed', error: 'no answer'}, 'No answer'], [{state: 'failed', error: 'weird 10.0.0.1'}, 'Didn’t send'],
      [{state: 'declined'}, 'Declined'], [{state: 'expired'}, 'Took too long'],
    ];
    for (const [patch, words] of bad) {
      set({received: [], sending: [{...send, id: 'f' + words, sent: 0, ...patch}]});
      await text(words);
      check(!document.body.innerText.includes('10.0.0.1'), 'address leaked');
    }
    await click('Try again');
    await until(() => called('QueueAction').length === 1, 'try again');
    check(called('QueueAction')[0][1] === 'retry', 'wrong action');
    set({sending: [{...send, id: 'f1', sent: 0, state: 'declined'}]});
    await carry(await thing('Not sent: a.png'), middle(await dev('Asha')));
    await sleep(50);
    check(called('QueueAction').length === 1, 'came back from pontus, went to Asha');
    await click('Clear');
    await until(() => called('QueueAction').length === 2, 'clear');
    check(called('QueueAction')[1].join() === 'f1,discard', 'wrong clear');

    // 8. What arrived lies in front.
    set({received, sending: [{...send, id: 's1', sent: 640, state: 'sending'}]});
    await thing('Show 2 files');
    await thing('Copy https://example.com/share?a=1&b=2');
    await thing('Copy <script>alert(1)</script>');
    check(document.querySelectorAll('.front .thing:not([inert])').length === 4, 'one thing per transfer');
    check(!!document.querySelector('.thing .print img'), 'missing photo');
    check((await thing('Show lease-signed.pdf')).parentElement.textContent.includes('from Tim (LocalSend), 30 min ago'), 'who sent it is missing');
    await sleep(900);
    for (const btn of document.querySelectorAll('button')) {
      const r = btn.getBoundingClientRect();
      if (getComputedStyle(btn).visibility === 'visible' && r.width > 0 && r.height > 0 && (r.width < 31.5 || r.height < 31.5)) throw Error('button too small: ' + btn.textContent + ' ' + r.width + 'x' + r.height);
    }
    await shot('home-light-1024', 1024, 700);
    await shot('home-light-1920', 1920, 1080);
    await shot('home-light-720', 720, 480);
    await shot('home-light-420', 420, 800);
    theme('dark');
    await shot('home-dark-1024', 1024, 700);
    theme('light');

    (await thing('Show 2 files')).click();
    (await thing('Copy https://example.com/share?a=1&b=2')).click();
    await until(() => document.body.textContent.includes('Copied'), 'Copied');
    check(called('ShowReceived')[0][0].endsWith('IMG_2041.jpg'), 'ShowReceived wrong path');
    check(called('CopyText').at(-1)[0] === inboxTexts['inbox/x'], 'CopyText wrong body');
    // Carried onto a device, it goes there, and the click that ends the carrying opens nothing.
    const shows = called('ShowReceived').length, sends = called('Send').length;
    const photos = await thing('Show 2 files'), asha = middle(await dev('Asha'));
    await carry(photos, asha, false);
    await until(() => document.querySelector('.desk[data-carrying] .thing[data-lifted]'), 'not lifted');
    release(photos, asha);
    await until(() => called('Send').length === sends + 1, 'sent on');
    check(called('Send').at(-1).join() === `Asha,${pin('d')},/synthetic/Downloads/IMG_2041.jpg,/synthetic/Downloads/IMG_2042.jpg,`, 'sent on to the wrong one');
    check(called('ShowReceived').length === shows, 'carrying also opened it');
    await sleep(700);
    await carry(await thing('Show lease-signed.pdf'), [5, 300]);
    await sleep(50);
    check(called('Send').length === sends + 1 && called('ShowReceived').length === shows, 'dropped nowhere, but something happened');
    // The same without a hand.
    await click('Send on lease-signed.pdf');
    await text('Choose who gets it');
    await click('Don’t send');

    // The whole list: hide one, undo, clear, undo.
    await click('All received');
    await text('Hiding something here keeps the file');
    check(scope().querySelectorAll('.received').length === 4, 'one row per transfer');
    await click('Copy <script>alert(1)</script>');
    await text('Copied');
    await click('Hide lease-signed.pdf');
    await until(() => called('DismissReceived').length === 1, 'DismissReceived called');
    check(called('DismissReceived')[0][0][0].digest === digest('5'), 'dismiss missing digest');
    await click('Undo');
    await text('lease-signed.pdf');
    check(called('RestoreReceived')[0][0][0].digest === digest('5'), 'restore missing digest');
    await click('Clear');
    await until(() => called('ClearReceived').length === 1, 'ClearReceived called');
    await text('Nothing here');
    await click('Close');
    await button('Undo');
    check(!document.querySelector('.front-hint'), 'Undo lies on the line below the devices');
    await click('Undo');
    await thing('Show 2 files');

    // A file deleted on disk and resent lands at the same path with a new transfer key; show it once.
    set({received: [
      {transfer_key: pin('a') + '-' + pin('9') + '-0', digest: digest('9'), name: 'IMG_2041.jpg', path: '/synthetic/Downloads/IMG_2041.jpg', kind: 'file', size: 9, sender: 'pixel-raw', received: at(0)},
      {transfer_key: pin('a') + '-' + pin('8') + '-0', digest: digest('9'), name: 'IMG_2041.jpg', path: '/synthetic/Downloads/IMG_2041.jpg', kind: 'file', size: 9, sender: 'pixel-raw', received: at(5)},
    ]});
    await until(() => document.querySelectorAll('.front .thing:not([inert])').length === 1, 'resent file shows once on the sill');
    await thing('Show IMG_2041.jpg');
    await click('All received');
    check(scope().querySelectorAll('.received').length === 1, 'resent file shows once in All received');
    await click('Close');
    await until(() => !document.querySelector('dialog[open]'), 'received sheet closed');

    // 9. Somebody wants to send. Return and Escape answer, but not in the first moment.
    const ask = {id: 'q1', peer: 'Asha', fingerprint: pin('d'), name: 'beach.jpg', kind: 'file', size: 5, files: 12, bytes: 48200000};
    set({incoming: [ask]});
    await until(() => document.querySelector('.ask-card'), 'request on the desk');
    await text('12 files');
    await text('48.2 MB');
    check(!!(await dev('Asha')).closest('.dev').querySelector('.ask-window'), 'the thing does not wait in its screen');
    press('Enter');
    await sleep(50);
    check(!called('AnswerIncoming').length, 'answered by accident');
    await shot('home-04-ask', 1024, 700);
    await sleep(500);
    // Enter on a focused button presses that button, and closing a sheet leaves one focused.
    document.activeElement?.blur();
    press('Enter');
    await until(() => called('AnswerIncoming').length === 1, 'accept');
    check(called('AnswerIncoming')[0].join() === 'q1,true', 'wrong answer');
    await until(() => !document.querySelector('.ask-card'), 'request gone');
    answerFails = 'gone';
    set({incoming: [{...ask, id: 'q2', files: 1}]});
    await text('beach.jpg');
    await click('Decline');
    await text('That didn’t work. Try again');
    answerFails = '';
    await click('Decline');
    await until(() => !document.querySelector('.ask-card'), 'declined');
    check(called('AnswerIncoming').at(-1).join() === 'q2,false', 'wrong decline');
    // LocalSend never looks like a device that was added, whatever it calls itself.
    set({incoming: [{...ask, id: 'q3', peer: 'Asha (LocalSend)', fingerprint: '', transfer_key: 'localsend-1'}]});
    await until(() => scope().getAttribute?.('aria-label') === 'Asha (LocalSend)', 'a stranger asks in a sheet');
    check(!document.querySelector('.ask-card') && !scope().querySelector('.fig'), 'a stranger looks like a device');
    await click('Accept');
    await until(() => !document.querySelector('dialog[open]'), 'answered');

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

    // 10. One device from close by.
    const big = {...send, id: 's4', name: 'archive.tar', bytes: 470_400_000};
    set({sending: [{...big, sent: 16_800_000, state: 'sending'}, {...send, id: 's8', sent: 0, state: 'expired'}]});
    const pontus = await dev('pontus');
    pontus.focus();
    pontus.click();
    for (const words of ['Send files', 'Clipboard', 'Whose is it', 'Security code', 'Pause', 'Took too long']) await text(words);
    check(document.querySelector('.dev[data-focus]')?.contains(document.querySelector('.fig')) !== undefined && document.querySelectorAll('.dev[data-focus]').length === 1, 'the scene did not move closer');
    await sleep(900);
    await shot('device-light-1024', 1024, 700);
    await shot('device-light-720', 720, 480);
    theme('dark');
    await shot('device-dark-1024', 1024, 700);
    theme('light');
    await click('Pause');
    await text('Resume');
    check(called('QueueAction').at(-1).join() === 's4,pause', 'pause failed');
    await click('Resume');
    await text('Pause');
    check(called('QueueAction').at(-1).join() === 's4,resume', 'resume failed');
    await click('Folder');
    await until(() => called('Send').at(-1)[2][0] === '/synthetic/album', 'folder send');
    clipboardText = '';
    await click('Clipboard');
    await text('Nothing to send');
    clipboardText = 'copied line';
    await click('Clipboard');
    await until(() => called('Send').at(-1)[3] === 'copied line', 'clipboard send');
    await click('Someone else’s');
    await until(() => called('SetMine').at(-1)?.[2] === false, 'SetMine');
    await click('Mine');
    await click('Change picture');
    await text('Use its own');
    await click('Use its own');
    await gone('Use its own');
    await click('Show');
    await text(pin('b').slice(0, 4));
    await click('Close');
    drop(document.querySelector('.device-page'), ['/synthetic/on-page.pdf']);
    await until(() => called('Send').at(-1)[2][0] === '/synthetic/on-page.pdf', 'drop on device page');
    await click('Rename device');
    const devInput = await until(() => document.querySelector('.device-rename'), 'device rename input');
    type(devInput, 'No');
    press('Escape', {}, devInput);
    await until(() => !document.querySelector('.device-rename'), 'rename cancelled');
    check(!called('SetLabel').length && !!document.querySelector('.device-page'), 'Escape saved or left');
    await click('Rename device');
    const devInput2 = await until(() => document.querySelector('.device-rename'), 'device rename input 2');
    type(devInput2, 'Work laptop');
    press('Enter', {}, devInput2);
    await text('Work laptop');
    check(called('SetLabel')[0][2] === 'Work laptop', 'SetLabel not called');

    // A draft survives a request on top of it.
    await click('Text');
    type(await until(() => document.querySelector('textarea'), 'text area'), 'keep draft');
    check(document.activeElement?.tagName === 'TEXTAREA', 'typing needs a click first');
    set({incoming: [{...ask, id: 'q4'}]});
    await text('12 files');
    await sleep(550);
    press('Escape');
    await gone('12 files');
    check(document.querySelector('textarea')?.value === 'keep draft', 'draft lost');
    await click('Send');
    await until(() => !document.querySelector('dialog'), 'text sheet closed');
    check(called('Send').at(-1)[3] === 'keep draft', 'draft not sent');
    press('Escape');
    await button('Settings');
    await until(() => document.activeElement?.dataset?.pin === pin('b'), 'focus returned to the device');

    // 11. Add device: who was found, the code, a phone without MeDrop, and help.
    await click('Add device');
    await until(() => scope().querySelector('img.qr'), 'add qr');
    await text('Offline');
    check(!scope().innerText.includes('Tim'), 'LocalSend devices cannot be added');
    await shot('add-light-1024', 1024, 700);
    await shot('add-light-720', 720, 480);
    await click('homeserver, Needs MeDrop');
    await text('Get MeDrop on homeserver');
    await text('curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh');
    await click('Back');
    await click('win-rig, Needs MeDrop');
    await text('irm https://moneytosms.github.io/MeDrop/install.ps1 | iex');
    await click('Copy');
    await text('Copied');
    await click('Back');
    const row = words => until(() => [...scope().querySelectorAll('.more-ways .row')].find(b => b.innerText.includes(words)), words);

    guestFails = 'not available yet';
    (await row('A phone without MeDrop')).click();
    await text('The page didn’t open');
    await text('Not ready in this version yet');
    guestFails = 'no private network';
    await click('Try again');
    await text('Connect to Wi-Fi first');
    guestFails = '';
    await click('Try again');
    await text('Nobody opened it yet');
    await until(() => scope().querySelector('img.qr'), 'guest code');
    check(called('QRCode').at(-1)[0] === view.guest.url, 'wrong guest code');
    // A file dropped while the sheet is open goes to the page, not to a device behind it.
    const sentBefore = called('Send').length;
    dropFiles(20, 20, ['/synthetic/dropped.pdf']);
    await until(() => called('OpenGuest').at(-1)[0][0] === '/synthetic/dropped.pdf', 'drop on the sheet');
    check(called('Send').length === sentBefore, 'a drop on the sheet was sent to a device');
    await text('Choose other files');
    set({guest: {...view.guest, files: [], visited: true}});
    await text('A phone opened the page');
    set({guest: {...view.guest, phones: [{name: 'iPhone', file: 'Beach.jpg', percent: 40}]}});
    await text('Sending Beach.jpg to the iPhone, 40%');
    await shot('guest-light-1024', 1024, 700);
    set({guest: {...view.guest, phones: [{name: 'iPhone', file: 'Beach.jpg', percent: 100, sent: 2}]}});
    await text('Sent 2 files to the iPhone');
    // With a phone on the page, files are added to it: its link stays.
    const opened = called('OpenGuest').length;
    await click('Add files');
    await until(() => called('AddGuestFiles').at(-1)?.[0][0] === '/synthetic/report.pdf', 'guest files');
    check(called('OpenGuest').length === opened, 'adding files replaced the page');
    await text('report.pdf');
    await click('Close');
    drop(await dev('Guest phone'), ['/synthetic/for-guest.pdf']);
    await until(() => called('AddGuestFiles').at(-1)[0][0] === '/synthetic/for-guest.pdf', 'drop for the guest');
    (await dev('Guest phone')).click();
    await text('It gets 2 files and can send files back');
    set({guest: undefined});
    await text('The page is closed');
    await click('Open it again');
    await text('Nobody opened it yet');
    await click('Close the page');
    await until(() => called('CloseGuest').length === 1 && !document.querySelector('dialog[open]'), 'guest closed');
    await noDev('Guest phone');

    await click('Add device');
    (await row('It isn’t showing up?')).click();
    await text('Address of this device');
    await text('192.168.1.20:49821');
    await text('eeee eeee');
    const copies = [...scope().querySelectorAll('.help .row button')].filter(b => b.textContent === 'Copy');
    copies[0].click(); copies[1].click();
    await until(() => called('CopyText').at(-1)[0].startsWith('eeee eeee'), 'copy my code');
    check(called('CopyText').at(-2)[0] === '192.168.1.20:49821', 'copy my address');
    check(!(await button('Check again')).disabled, 'check again');
    type(scope().querySelector('[aria-label="Address of the other device"]'), '192.168.1.44');
    await click('One address');
    await click('Use');
    await text('This can’t change while MeDrop is running');
    check(called('StartPrivateDaemon')[0][0] === '192.168.1.20:49821', 'wrong address');
    await shot('help-light-1024', 1024, 700);
    set({listening: {...ON, fixed: true}});
    await click('Automatic');
    await click('Use automatic');
    await text('MeDrop starts again');
    await click('Use automatic');
    await until(() => called('RestartEngine').length === 1, 'back to automatic');
    set({listening: ON});
    await click('Connect');
    await until(() => called('PairWith').at(-1)[1] === '192.168.1.44:49821', 'connect by address');
    await click('Close');

    // A fixed address never offers to turn receiving on.
    set({listening: {asked: true, on: false, reachable: false, fixed: true}});
    await click('Add device');
    await text('Not on Wi-Fi');
    check(!scope().innerText.includes('Turn on receiving'), 'fixed listener offered Turn on receiving');
    await click('Close');
    set({listening: ON});

    // 12. Settings lies over the desk; files dropped there wait on the desk.
    await click('Settings');
    await until(() => document.querySelector('.settings-over'), 'settings');
    check(document.querySelector('.scene').inert, 'the desk behind settings still works');
    dropFiles(300, 300, ['/synthetic/over-settings.pdf']);
    await text('over-settings.pdf');
    await click('Don’t send');

    // Two steps to remove a device; it leaves the desk.
    (await dev('Asha')).click();
    await click('Remove Asha');
    check(!called('Revoke').length, 'removed immediately');
    await click('Really remove?');
    await noDev('Asha');
    check(called('Revoke')[0].join() === `Asha,${pin('d')}`, 'wrong device revoked');

    // More than fit: the desk goes on sideways.
    set({nearby: [], people: [...'abcdf0123456'].map((c, i) => ({name: 'Device ' + i, device: i % 2 ? 'computer' : 'phone', fingerprint: pin(c), mine: true, presence: 'ready'}))});
    await dev('Device 11');
    const scroller = document.querySelector('.scroller');
    check(scroller.scrollWidth > scroller.clientWidth, 'twelve devices do not scroll');
    set({incoming: [{...ask, id: 'q5', peer: 'Device 11', fingerprint: pin('6')}]});
    await until(() => scroller.scrollLeft > 0, 'the asking device does not come into view');
    await click('Decline');
    set({people: PEOPLE.slice(0, 2)});
    await noDev('Device 11');

    // 13. The engine stopped, or is an old one.
    const started = engineStarts;
    set({received: [{kind: 'file', name: 'left.txt', path: '/synthetic/Downloads/left.txt', size: 1, sender: 'Pixel', received: new Date().toISOString(), transfer_key: 'k-j-0', digest: 'd'}]});
    await button('All received');
    down = 'local daemon did not respond';
    set({});
    await text('MeDrop stopped');
    check(await onTop('Start again'), 'something covers Start again');
    check(engineStarts === started + 1, 'engine starts ' + engineStarts);
    const again = engineStarts;
    await click('Start again');
    check(engineStarts === again + 1, 'Start again did not start');
    await click('Restart MeDrop');
    await dev('Pixel');
    down = 'local daemon did not respond'; closing = 2; // the old one needs a moment to close
    set({});
    await text('MeDrop stopped');
    await noDev('Pixel');
    await dev('Pixel');
    down = 'daemon rejected the request (HTTP 404)';
    set({});
    await text('MeDrop was updated');
    check(await onTop('Finish updating'), 'something covers Finish updating');
    await click('Finish updating');
    await dev('Pixel');
    set({stale: undefined}); // an older engine answers, but cannot say
    await noDev('Pixel');
    await text('MeDrop was updated');
    set({stale: true}); // its program was replaced under it
    await text('MeDrop was updated');
    set({stale: false});
    await dev('Pixel');

    // First run: the questions, then straight to adding a device.
    set({self: {...view.self, setup: true}});
    await text('Set up MeDrop');
    await shot('welcome');
    await click('Add my first device');
    await gone('Set up MeDrop');
    await text('Add a device');
    check(called('SetMyKind').join() === 'laptop' && called('SetVisibility').at(-1).join() === 'everyone', 'first run saved the wrong answers');

    document.body.dataset.qa = 'pass';
  } catch (error) {
    document.body.dataset.qa = 'fail:' + error.message;
  }
});
