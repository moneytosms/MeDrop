// Drives the home screen against a synthetic engine. No real device or state.
const pin = c => c.repeat(64);
const calls = [];
const view = {
  self: {name: 'helios', fingerprint: pin('e')}, listening: {asked: false, on: false, reachable: false},
  people: [], nearby: [], incoming: [], sending: [], received: [], folder: '',
};
let revision = 1, dropFiles, handOver, picked = ['/synthetic/report.pdf'], down = '', engineStarts = 0;
const set = patch => { Object.assign(view, patch); revision++; };
const log = (name, reply) => async (...args) => { calls.push([name, ...args]); return typeof reply === 'function' ? reply(...args) : reply; };
const called = name => calls.filter(c => c[0] === name).map(c => c.slice(1));

window.runtime = {OnFileDrop: fn => { dropFiles = fn; }, OnFileDropOff() {}, EventsOn: (name, fn) => { if (name === 'share-selection') handOver = fn; return () => {}; }};
const inboxTexts = {
  'inbox/x': '\u202ehttps://example.com/share?a=1&b=2\nsecond line',
  'inbox/y': '<script>alert(1)</script>\n\u0007rest of note',
};
let shareMenuState = {supported: true, installed: false};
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
  PairingCode: async () => ({card: 'deviceshare://pair?x', qr_png: 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aHRsAAAAASUVORK5CYII='}),
  AnswerIncoming: log('AnswerIncoming', () => set({incoming: view.incoming.slice(1)})),
  SetMine: log('SetMine', (peer, _pin, mine) => set({people: view.people.map(p => p.name === peer ? {...p, mine} : p)})),
  ShowReceived: log('ShowReceived'), InboxText: log('InboxText', p => inboxTexts[p] ?? 'hello'), CopyText: log('CopyText'),
  Send: log('Send'), ChooseFiles: async () => picked, ChooseFolder: async () => '',
  QueueAction: log('QueueAction', id => set({sending: view.sending.filter(s => s.id !== id)})),
  Revoke: log('Revoke', name => set({people: view.people.filter(p => p.name !== name)})),
  InitialShareSelection: async () => [], Notify: log('Notify'), NativePairingCameraAvailable: async () => false,
  GetAutostart: async () => ({supported: true, installed: false}), InstallAutostart: log('InstallAutostart'), RemoveAutostart: log('RemoveAutostart'),
  GetShareMenu: log('GetShareMenu', async () => ({...shareMenuState})),
  SetShareMenu: log('SetShareMenu', async on => { shareMenuState = {...shareMenuState, installed: on}; }),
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
const gone = s => until(() => !document.body.innerText.includes(s), 'no ' + s);
const scope = () => [...document.querySelectorAll('dialog[open]')].at(-1) || document;
const button = name => until(() => [...scope().querySelectorAll('button')].find(b => !b.disabled && (b.getAttribute('aria-label') === name || b.textContent === name)), 'button ' + name);
const click = async name => (await button(name)).click();
const tile = name => until(() => [...document.querySelectorAll('.tile')].find(t => t.querySelector('strong').textContent === name), 'tile ' + name);
const check = (ok, message) => { if (!ok) throw Error(message + ' ' + JSON.stringify(calls.slice(-4))); };
const theme = t => { document.documentElement.dataset.theme = t; };
async function shot(name, width = 980, height = 700) {
  document.body.dataset.qa = `shot:${name}:${width}:${height}`;
  await until(() => !document.body.dataset.qa, 'screenshot ' + name);
}
const drop = (el, files) => { const r = el.getBoundingClientRect(); dropFiles(r.x + r.width / 2, r.y + r.height / 2, files); };

addEventListener('load', async () => {
  try {
    theme('light');
    await text('Receive files here?');
    await shot('home-01-first');
    await click('Turn on');
    await text('Open MeDrop on your other device');
    check(called('SetReceiving')[0][0] === true, 'receiving not turned on');
    await shot('home-02-nobody');

    // Pairing: tap it, compare, Return must NOT confirm, one tap.
    set({nearby: [{name: 'Pixel 9', address: '192.168.1.8:49821', device: 'phone'}]});
    (await tile('Pixel 9')).click();
    await text('Connecting');
    check(called('PairWith')[0].join() === 'Pixel 9,192.168.1.8:49821,', 'wrong device');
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
    set({pairing: {...view.pairing, state: 'done'}, nearby: [
      {name: 'Ravi’s laptop', address: '192.168.1.9:49821', device: 'computer'},
      {name: 'Maya’s phone', address: '192.168.1.10:49821', device: 'phone'},
      {name: 'Unknown box', address: '192.168.1.11:49821'},
    ], people: [
      {name: 'Pixel 9', device: 'phone', fingerprint: pin('a'), mine: true, presence: 'ready'},
      {name: 'pontus', device: 'computer', fingerprint: pin('b'), mine: true, presence: 'ready'},
      {name: 'studio', device: 'computer', fingerprint: pin('c'), mine: true, presence: 'away'},
      {name: 'Asha', device: 'phone', fingerprint: pin('d'), mine: false, presence: 'ready'},
    ]});
    await text('Connected');
    await gone('Connected');
    await text('Drop files on a device');
    check(!!(await tile('Ravi’s laptop')).querySelector('.badge'), 'computer nearby missing badge');
    check(!!(await tile('Maya’s phone')).querySelector('.badge'), 'phone nearby missing badge');
    check(!(await tile('Unknown box')).querySelector('.badge'), 'unknown nearby should have bare plus');

    // Sending: drop on a device, or hold and send to several.
    drop(await tile('pontus'), ['/synthetic/a.png']);
    await until(() => called('Send').length === 1, 'drop sends');
    check(called('Send')[0].join() === `pontus,${pin('b')},/synthetic/a.png,`, 'drop went elsewhere');
    drop(document.querySelector('header'), ['/synthetic/a.png', '/synthetic/b.png']);
    await text('Choose who gets it');
    await button('Don’t send');
    check(called('Send').length === 1, 'sent without choosing');
    (await tile('Asha')).click();
    await until(() => called('Send').length === 2, 'held files sent to first');
    check(called('Send')[1][0] === 'Asha' && called('Send')[1][2].length === 2, 'wrong held send');
    await text('Choose who gets it');
    await button('Done');
    (await tile('Asha')).click();
    await click('Close');
    check(called('Send').length === 2, 'a second tap sent it twice');
    (await tile('pontus')).click();
    await until(() => called('Send').length === 3, 'held files sent to second');
    check(called('Send')[2][0] === 'pontus' && called('Send')[2][2].length === 2, 'wrong second held send');
    await shot('home-04a-held-narrow', 620, 700);
    handOver(['/synthetic/c.png']); // right-clicked while the app is open
    await text('c.png');
    await button('Don’t send');
    handOver(['/synthetic/d.png']);
    await text('2 items');
    await click('Don’t send');
    await gone('Choose who gets it');

    const send = {peer: 'pontus', fingerprint: pin('b'), kind: 'file', name: 'a.png', files: 1, bytes: 1000};
    const now = Date.now(), at = m => new Date(now - m * 60000).toISOString();
    set({
      sending: [{...send, id: 's1', sent: 640, state: 'sending'}, {...send, id: 's2', peer: 'Asha', fingerprint: pin('d'), sent: 0, state: 'asking'}],
      received: [
        {transfer_key: pin('a') + '-' + pin('1') + '-0', name: 'IMG_2041.jpg', path: '/synthetic/Downloads/IMG_2041.jpg', kind: 'file', size: 9, sender: 'Pixel 9', received: at(2)},
        {transfer_key: pin('a') + '-' + pin('1') + '-1', name: 'IMG_2042.jpg', path: '/synthetic/Downloads/IMG_2042.jpg', kind: 'file', size: 9, sender: 'Pixel 9', received: at(2)},
        {transfer_key: pin('a') + '-' + pin('2') + '-0', name: 'url.txt', path: 'inbox/x', kind: 'url', size: 9, sender: 'pontus', received: at(14)},
        {transfer_key: pin('a') + '-' + pin('3') + '-0', name: 'note.txt', path: 'inbox/y', kind: 'text', size: 9, sender: 'Asha', received: at(20)},
        {transfer_key: pin('a') + '-' + pin('4') + '-0', name: 'trip-budget-with-a-very-long-name-2026.xlsx', path: '/synthetic/Downloads/t.xlsx', kind: 'file', size: 9, sender: 'Asha', received: at(30)},
      ],
    });
    await text('64%');
    await text('Waiting for a yes');
    await text('https://example.com/share?a=1&b=2');
    await text('<script>alert(1)</script>');
    check(!document.body.innerText.includes('\u202e'), 'control char not stripped');
    check(!document.body.innerText.includes('second line'), 'multiline text leaked');
    check(!document.querySelector('aside a'), 'link should never be an anchor');
    check(document.querySelectorAll('.received').length === 4, 'one row per transfer');
    await shot('home-04-devices');
    await shot('home-05-wide', 1280, 800);
    await shot('home-06-narrow', 620, 700);
    theme('dark');
    await shot('home-07-dark');
    await shot('home-07b-dark-narrow', 620, 700);
    theme('light');
    await click('Show IMG_2041.jpg');
    await click('Copy https://example.com/share?a=1&b=2');
    await text('Copied');
    check(called('ShowReceived')[0][0].endsWith('IMG_2041.jpg') && called('CopyText')[0][0] === inboxTexts['inbox/x'], 'received actions');

    // The ring closes only when the receiver has it; skipped shortcuts are noted.
    check(!document.querySelector('[data-done]'), 'ring closed early');
    set({sending: [{...send, id: 's1', sent: 1000, state: 'done', skipped: 2}, view.sending[1]]});
    await text('Sent, 2 skipped');
    check((await tile('pontus')).querySelector('[data-done]'), 'ring not closed');
    set({sending: [{...send, id: 's3', sent: 0, state: 'failed', error: 'dial tcp 10.0.0.1:1: connect: refused'}, ...view.sending]});
    await gone('Sent, 2 skipped');
    await text('Can’t reach it');
    check(!document.body.innerText.includes('10.0.0.1'), 'address shown');

    // One device, including speed and ETA after 1s of progress.
    const big = {...send, id: 's4', name: 'archive.tar', bytes: 470_400_000};
    const savedSending = view.sending;
    set({sending: [{...big, sent: 0, state: 'sending'}, ...savedSending]});
    (await tile('pontus')).click();
    await button('Files');
    await new Promise(r => setTimeout(r, 400));
    set({sending: [{...big, sent: 16_800_000, state: 'sending'}, ...savedSending]});
    await new Promise(r => setTimeout(r, 200));
    check(!document.querySelector('dialog').innerText.includes('/s'), 'rate shown before 1s');
    await new Promise(r => setTimeout(r, 600));
    set({sending: [{...big, sent: 50_400_000, state: 'sending'}, ...savedSending]});
    await until(() => /MB\/s, \d+ s/.test(document.querySelector('dialog').innerText), 'speed and eta');
    await shot('home-08-device');
    theme('dark');
    await shot('home-08b-device-dark', 620, 700);
    theme('light');
    set({sending: savedSending});
    await click('Try again');
    check(called('QueueAction')[0].join() === 's3,retry', 'retry');
    await click('Someone else’s');
    await text('You’re asked before anything is saved');
    await click('Text');
    const area = await until(() => document.querySelector('textarea'), 'text field');
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(area, 'hi there');
    area.dispatchEvent(new Event('input', {bubbles: true}));

    // A request on top keeps what was being written; keyboard guarded by 500ms + focus.
    set({incoming: [{id: 'q1', peer: 'Asha', fingerprint: pin('d'), name: 'beach.jpg', kind: 'file', size: 5, files: 12, bytes: 48200000}]});
    await text('12 files');
    dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}));
    dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await new Promise(r => setTimeout(r, 50));
    check(called('AnswerIncoming').length === 0, 'stray key answered incoming');
    await shot('home-09-ask');
    await new Promise(r => setTimeout(r, 520));
    // With a text field focused, Return/Escape do nothing.
    const tmpInput = document.createElement('input');
    scope().appendChild(tmpInput);
    tmpInput.focus();
    tmpInput.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}));
    tmpInput.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    tmpInput.remove();
    scope().focus();
    check(called('AnswerIncoming').length === 0, 'key in text field answered incoming');
    dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}));
    await gone('12 files');
    check(called('AnswerIncoming')[0].join() === 'q1,true', 'Return accept');
    check(document.querySelector('textarea').value === 'hi there', 'text lost');
    // Escape declines after 500ms.
    set({incoming: [{id: 'q2', peer: 'Asha', fingerprint: pin('d'), name: 'notes.txt', kind: 'file', size: 120}]});
    await text('notes.txt');
    await new Promise(r => setTimeout(r, 550));
    dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
    await gone('notes.txt');
    check(called('AnswerIncoming')[1].join() === 'q2,false', 'Escape decline');
    await click('Send');
    await until(() => !document.querySelector('dialog'), 'sheet closed');
    check(called('Send').at(-1)[3] === 'hi there', 'text not sent');

    (await tile('Asha')).click();
    await click('Remove');
    check(!called('Revoke').length, 'removed at once');
    await click('Really remove?');
    await until(() => !document.querySelector('dialog'), 'removed');
    check(called('Revoke')[0].join() === `Asha,${pin('d')}`, 'wrong device removed');

    await click('Add');
    await until(() => document.querySelector('.qr'), 'code');
    await shot('home-10-add');
    set({pairing: {id: 'p2', name: 'Ravi\u202e', state: 'compare', code: '112233', incoming: true}});
    await text('112 233');
    check(document.querySelectorAll('dialog').length === 1, 'add stayed open');
    await click('No');
    await until(() => !document.querySelector('dialog'), 'pairing refused');
    check(called('ConfirmPairing').length === 1 && called('CancelPairing').at(-1)[0] === 'p2', 'refusal');

    await click('Settings');
    await text('Open at login');
    await text('Right-click menu');
    const menuSwitch = [...scope().querySelectorAll('label')].find(l => l.textContent.includes('Right-click menu')).querySelector('input');
    check(!menuSwitch.checked, 'share menu should start off');
    menuSwitch.click();
    await until(() => menuSwitch.checked, 'share menu turned on');
    check(called('SetShareMenu')[0][0] === true, 'SetShareMenu not called');
    await shot('home-11-settings');
    theme('dark');
    await shot('home-12-settings-dark');
    await shot('home-12b-settings-dark-narrow', 620, 700);
    await click('Close');
    // Hidden when unsupported or absent.
    shareMenuState = {supported: false, installed: false};
    await click('Settings');
    await text('Open at login');
    await new Promise(r => setTimeout(r, 50));
    check(!document.querySelector('dialog').innerText.includes('Right-click menu'), 'unsupported share menu shown');
    await click('Close');
    const origGetShareMenu = window.go.main.App.GetShareMenu;
    delete window.go.main.App.GetShareMenu;
    await click('Settings');
    await text('Open at login');
    await new Promise(r => setTimeout(r, 50));
    check(!document.querySelector('dialog').innerText.includes('Right-click menu'), 'absent share menu shown');
    window.go.main.App.GetShareMenu = origGetShareMenu;
    await click('Close');

    // The engine is started once by itself, then a person decides.
    const started = engineStarts;
    down = 'local daemon did not respond';
    set({});
    await text('MeDrop stopped');
    check(engineStarts === started + 1, 'engine starts ' + engineStarts);
    down = 'daemon rejected the request (HTTP 404)';
    await text('MeDrop was updated');
    await click('Finish updating');
    await tile('pontus');

    // Regression: focus returns to the opening tile when a sheet closes.
    const pontusTile = await tile('pontus');
    pontusTile.focus();
    pontusTile.click();
    await button('Close');
    await click('Close');
    await until(() => !document.querySelector('dialog[open]'), 'sheet closed for focus return');
    check(document.activeElement === pontusTile, 'focus did not return to opening tile');

    // Regression: a newer failed send must not stay hidden behind an older Sent status.
    set({sending: [{...send, id: 'd-ok', sent: 1000, state: 'done'}]});
    await text('Sent');
    set({sending: [
      {...send, id: 'd-fail', sent: 0, state: 'failed', error: 'dial tcp 10.0.0.1:1: refused'},
      {...send, id: 'd-ok', sent: 1000, state: 'done'},
    ]});
    await text('Can’t reach it');
    check(!pontusTile.querySelector('[data-done]'), 'stale done ring stayed after failure');

    // Regression: handOver while typing must not wipe unsent text draft.
    pontusTile.click();
    await click('Text');
    const draftBox = await until(() => document.querySelector('textarea'), 'draft box');
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(draftBox, 'keep me');
    draftBox.dispatchEvent(new Event('input', {bubbles: true}));
    handOver(['/synthetic/handoff.pdf']);
    await new Promise(r => setTimeout(r, 80));
    check(document.querySelector('textarea')?.value === 'keep me', 'handOver wiped unsent draft');
    await click('Close');
    await click('Don’t send');

    // Files handed over come into view even with Settings open.
    await (await button('Settings')).click();
    await until(() => document.querySelector('dialog[open]'), 'settings open');
    handOver(['/synthetic/seen.pdf']);
    await until(() => !document.querySelector('dialog[open]'), 'settings gave way to files');
    await click('Don’t send');

    // Regression: 375px width with long unbroken device and sender names does not overflow.
    const unbroken = 'SupercalifragilisticexpialidociousUnbrokenDeviceName1234567890';
    set({
      people: [...view.people, {name: unbroken, device: 'computer', fingerprint: pin('f'), mine: true, presence: 'ready'}],
      received: [{transfer_key: pin('f') + '-0', name: 'long-file-name-without-spaces-2026.tar.gz', path: '/synthetic/Downloads/l.tar.gz', kind: 'file', size: 9, sender: unbroken, received: new Date().toISOString()}],
    });
    await text(unbroken);
    await shot('home-13-375-long', 375, 700);
    // Regression: sheet h1 does not clip or overflow with a long unbroken name.
    (await tile(unbroken)).click();
    await until(() => document.querySelector('dialog[open]'), 'long name sheet');
    await shot('home-14-375-long-sheet', 375, 700);
    const dlg = document.querySelector('dialog[open]');
    check(dlg.querySelector('h1').scrollWidth <= dlg.querySelector('h1').clientWidth + 1, 'sheet h1 overflowed');
    await click('Close');

    // Regression: fixed listener never offers "Turn on receiving".
    set({listening: {asked: true, on: false, reachable: false, fixed: true}});
    await click('Add');
    await text('Connect to Wi-Fi first');
    check(!scope().innerText.includes('Turn on receiving'), 'fixed listener offered Turn on receiving');
    await click('Close');

    document.body.dataset.qa = 'pass';
  } catch (error) {
    document.body.dataset.qa = 'fail:' + error.message;
  }
});
