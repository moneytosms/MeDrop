'use strict';
(() => {
  const $ = id => document.getElementById(id);
  const encoder = new TextEncoder(), decoder = new TextDecoder();
  const apple = /iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  // iPhone and iPad have to hold a whole download in memory before saving it:
  // a plain http page has no way to write it to disk piece by piece.
  const appleLimit = 500 * 1024 * 1024;

  const icons = {
    down: 'M12 4v11m-5-5 5 5 5-5M5 20h14',
    up: 'M12 16V5m-5 5 5-5 5 5M5 20h14',
    check: 'M5 12.5 10 17.5 19 7',
    cross: 'M6 6l12 12M18 6 6 18',
    wait: 'M12 7v5l3 2M12 3a9 9 0 1 0 .01 0',
    link: 'M9 15l6-6M10 6l1-1a5 5 0 0 1 7 7l-1 1M14 18l-1 1a5 5 0 0 1-7-7l1-1',
  };
  function icon(name) {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    const path = document.createElementNS(ns, 'path');
    path.setAttribute('d', icons[name]);
    svg.append(path);
    return svg;
  }

  function size(n) {
    if (n < 1000) return n + ' B';
    const units = ['KB', 'MB', 'GB'];
    let i = -1;
    do { n /= 1000; i++; } while (n >= 999.5 && i < units.length - 1);
    return (n < 10 ? n.toFixed(1) : Math.round(n)) + ' ' + units[i];
  }
  const count = n => n === 1 ? '1 file' : n + ' files';

  // ---- the encrypted line to the computer ----

  class Failure extends Error {
    constructor(code) { super(code); this.code = code; }
  }

  const hex = bytes => Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
  const random = n => crypto.getRandomValues(new Uint8Array(n));

  let key, client, seq = Date.now() * 1000;
  try {
    const raw = atob(location.hash.slice(1).replace(/-/g, '+').replace(/_/g, '/'));
    if (raw.length === 16) key = Uint8Array.from(raw, c => c.charCodeAt(0));
  } catch (e) { /* not a code */ }
  // The link belongs to one browser. Remember which one, so a reload works.
  try { client = localStorage.getItem('medrop'); } catch (e) { /* private browsing */ }
  if (!/^[0-9a-f]{32}$/.test(client || '')) {
    client = hex(random(16));
    try { localStorage.setItem('medrop', client); } catch (e) { /* private browsing */ }
  }

  async function call(head, data, signal) {
    const n = ++seq;
    const json = encoder.encode(JSON.stringify({c: client, n, ...head}));
    const plain = new Uint8Array(4 + json.length + (data ? data.length : 0));
    new DataView(plain.buffer).setUint32(0, json.length);
    plain.set(json, 4);
    if (data) plain.set(data, 4 + json.length);
    const nonce = random(12);
    const sealed = noble.gcm(key, nonce, encoder.encode('medrop guest 1 request')).encrypt(plain);
    const message = new Uint8Array(12 + sealed.length);
    message.set(nonce);
    message.set(sealed, 12);

    let response, body;
    try {
      response = await fetch('/api', {method: 'POST', body: message, cache: 'no-store', signal});
      if (response.ok) body = new Uint8Array(await response.arrayBuffer());
    } catch (e) {
      throw new Failure(signal && signal.aborted ? 'cancelled' : 'offline');
    }
    if (response.status === 403) throw new Failure('code');
    if (!response.ok) throw new Failure('offline');
    let answer;
    try {
      const aad = encoder.encode('medrop guest 1 reply ' + client + ' ' + n);
      const opened = noble.gcm(key, body.subarray(0, 12), aad).decrypt(body.subarray(12));
      const length = new DataView(opened.buffer, opened.byteOffset).getUint32(0);
      answer = JSON.parse(decoder.decode(opened.subarray(4, 4 + length)));
      answer.data = opened.subarray(4 + length);
    } catch (e) {
      throw new Failure('altered');
    }
    if (answer.e === 'inuse') throw new Failure('inuse');
    return answer;
  }

  // A phone drops the line when it locks or changes apps, so what can safely be
  // asked twice is asked again for a few seconds before giving up.
  async function steady(head, data, signal) {
    for (let wait = 500; ; wait *= 2) {
      try {
        return await call(head, data, signal);
      } catch (e) {
        if (e.code !== 'offline' || wait > 4000) throw e;
        await sleep(wait, signal);
      }
    }
  }

  // ---- whole-page states ----

  let dead = false;
  function notice(kind) {
    const [glyph, title, text, retry] = {
      code: ['link', 'This link doesn’t work', 'Scan the code again.'],
      inuse: ['cross', 'This link is already in use', 'Ask for a new code on the other device.'],
      offline: ['wait', 'Can’t reach the other device', 'This link has closed, or the Wi-Fi changed. Tap the phones again, or ask for a new code.', true],
    }[kind];
    dead = !retry;
    $('app').hidden = true;
    const box = $('notice');
    box.hidden = false;
    box.querySelector('.icon').replaceChildren(icon(glyph));
    box.querySelector('h2').textContent = title;
    box.querySelector('p').textContent = text;
    box.querySelector('button').hidden = !retry;
  }
  const fatal = code => code === 'code' || code === 'inuse' || code === 'offline';

  // ---- downloading ----

  let computer = '', chunk = 0, maxSize = 0, files = [], downloading = false;

  const limit = () => apple ? Math.min(appleLimit, maxSize) : maxSize;

  function row(file, i) {
    const li = document.createElement('li');
    li.style.animationDelay = Math.min(i, 8) * 40 + 'ms';
    let thumb;
    if (file.preview) {
      thumb = document.createElement('img');
      thumb.alt = '';
      thumb.src = 'data:image/jpeg;base64,' + file.preview;
    } else {
      thumb = document.createElement('span');
      const dot = file.name.lastIndexOf('.');
      thumb.textContent = dot > 0 ? file.name.slice(dot + 1, dot + 5).toUpperCase() : 'FILE';
    }
    thumb.className = 'thumb';
    const words = document.createElement('div');
    const name = document.createElement('b');
    name.textContent = file.name;
    name.dir = 'auto';
    const info = document.createElement('small');
    const button = document.createElement('button');
    button.type = 'button';
    button.setAttribute('aria-label', 'Download ' + file.name);
    button.append(icon('down'));
    button.onclick = () => download([file]);
    words.append(name, info);
    li.append(thumb, words, button, document.createElement('i'));
    Object.assign(file, {index: i, li, info, button, bar: li.lastChild, url: '', done: 0});
    say(file);
    $('files').append(li);
  }

  function say(file, text, kind) {
    if (file.size > limit()) {
      text = size(file.size) + ' · Too big for this browser';
      kind = 'bad';
      file.button.hidden = true;
    }
    file.info.textContent = text || size(file.size);
    file.info.className = kind || '';
  }

  function progress(file, part) {
    file.bar.style.opacity = part === null ? 0 : 1;
    if (part !== null) file.bar.style.transform = 'scaleX(' + part + ')';
  }

  async function fetchFile(file, step) {
    const pieces = Math.max(1, Math.ceil(file.size / chunk));
    const parts = [], queue = [];
    const stop = new AbortController();
    try {
      for (let done = 0, asked = 0; done < pieces; done++) {
        for (; asked < pieces && queue.length < 3; asked++) {
          const request = steady({op: 'get', f: file.index, o: asked * chunk}, null, stop.signal);
          request.catch(() => {});
          queue.push(request);
        }
        const got = await queue.shift();
        if (got.e) throw new Failure(got.e);
        const offset = done * chunk;
        if ((got.o || 0) !== offset || got.data.length !== Math.min(chunk, file.size - offset)) throw new Failure('altered');
        parts.push(new Blob([got.data]));
        step(got.data.length);
      }
    } finally {
      stop.abort();
    }
    // Always saved as a plain file: a received page must never open here.
    return new Blob(parts, {type: 'application/octet-stream'});
  }

  function save(file) {
    const a = document.createElement('a');
    a.href = file.url;
    a.download = file.name;
    document.body.append(a);
    a.click();
    a.remove();
  }

  // Saved copies are kept so a tap can save one again, within what a phone holds.
  function makeRoom(wanted) {
    let held = wanted;
    for (const f of files) if (f.url) held += f.size;
    for (const f of files) {
      if (held <= appleLimit) return;
      if (!f.url) continue;
      held -= f.size;
      URL.revokeObjectURL(f.url);
      f.url = '';
      f.button.replaceChildren(icon('down'));
    }
  }

  function downloadButton(label, part) {
    const button = $('get');
    button.querySelector('span').textContent = label;
    button.querySelector('i').style.transform = 'scaleX(' + (part || 0) + ')';
    button.classList.toggle('busy', part !== undefined);
  }

  async function download(list) {
    if (downloading) return;
    list = list.filter(f => f.size <= limit());
    if (list.length === 1 && list[0].url) return save(list[0]);
    downloading = true;
    $('get').disabled = true;
    for (const f of files) f.button.disabled = true;
    const total = list.reduce((sum, f) => sum + f.size, 0);
    let sum = 0, failed = 0;
    for (const file of list) {
      let have = 0;
      try {
        if (!file.url) {
          if (apple) makeRoom(file.size);
          say(file, 'Downloading…');
          progress(file, 0);
          const blob = await fetchFile(file, n => {
            have += n;
            sum += n;
            progress(file, file.size ? have / file.size : 1);
            downloadButton(Math.floor(total ? sum / total * 100 : 100) + '%', total ? sum / total : 1);
          });
          file.url = URL.createObjectURL(blob);
        }
        save(file);
        say(file, size(file.size) + ' · Downloaded', 'ok');
        file.done = 1;
        file.button.replaceChildren(icon('check'));
        file.button.setAttribute('aria-label', 'Save ' + file.name + ' again');
      } catch (e) {
        failed++;
        sum += file.size - have;
        if (fatal(e.code)) {
          downloading = false;
          return notice(e.code);
        }
        say(file, e.code === 'changed' ? 'Changed on the computer' : 'Didn’t arrive intact. Try again', 'bad');
      }
      progress(file, null);
    }
    downloading = false;
    $('get').disabled = false;
    for (const f of files) f.button.disabled = false;
    downloadButton(failed ? 'Try again' : list.length > 1 ? 'Downloaded ' + count(list.length) : 'Downloaded');
    $('get').dataset.done = failed ? 'failed' : 'ok';
    if (!sending && files.every(f => f.done)) {
      card('done', 'All done', apple ? 'Saved ones are in the Files app, under Downloads.' : 'Once it’s saved, you can close this page.', null, 'Send files back', () => { idle(); $('pick').click(); });
    }
  }

  // ---- sending ----

  let sending = null;

  function card(kind, title, text, part, button, action) {
    const box = $('card');
    box.hidden = false;
    box.dataset.state = kind;
    const mark = $('cardIcon');
    const [glyph, tone] = {waiting: ['wait', 'wait'], sending: ['up', ''], done: ['check', 'ok'], declined: ['cross', 'bad'], failed: ['cross', 'bad']}[kind];
    if (mark.dataset.kind !== kind) {
      mark.dataset.kind = kind;
      mark.className = 'icon ' + tone;
      mark.replaceChildren(icon(glyph));
    }
    $('cardTitle').textContent = title;
    $('cardText').textContent = text;
    $('cardBar').hidden = part === null;
    if (part !== null) $('cardBar').firstChild.style.transform = 'scaleX(' + part + ')';
    $('cardButton').textContent = button;
    $('cardButton').onclick = action;
    $('send').hidden = true;
    $('get').hidden = true;
  }

  function idle() {
    $('card').hidden = true;
    $('cardIcon').dataset.kind = '';
    $('send').hidden = false;
    $('get').hidden = !files.length;
  }

  async function upload(chosen) {
    const total = chosen.reduce((sum, f) => sum + f.size, 0);
    const what = chosen.length === 1 ? chosen[0].name : count(chosen.length) + ' · ' + size(total);
    const job = sending = {stop: new AbortController(), id: ''};
    const signal = job.stop.signal;
    const cancel = () => {
      job.stop.abort();
      if (job.id) call({op: 'cancel', u: job.id}).catch(() => {});
      sending = null;
      idle();
    };
    const end = (kind, title, text, button, action) => {
      sending = null;
      card(kind, title, text, null, button, action);
    };
    const again = () => upload(chosen);
    if (chosen.length > 100) return end('failed', 'Too many files', 'Send up to 100 at a time.', 'Close', idle);
    if (chosen.some(f => f.size > maxSize)) return end('failed', 'Too big', 'Files can be up to 2 GB each.', 'Close', idle);
    card('waiting', 'Accept on ' + computer, what, null, 'Cancel', cancel);
    try {
      let answer;
      // Asking twice within two seconds is refused; wait and ask again.
      for (;;) {
        // Not tied to Cancel: the computer's question must be known to be withdrawn.
        answer = await call({op: 'offer', files: chosen.map(f => ({name: f.name, size: f.size}))});
        if (answer.e !== 'busy') break;
        await sleep(700, signal);
      }
      if (answer.e) throw new Failure(answer.e);
      job.id = answer.u;
      if (signal.aborted) return void call({op: 'cancel', u: job.id}).catch(() => {});
      while (answer.state === 'waiting') {
        await sleep(1000, signal);
        answer = await steady({op: 'state', u: job.id}, null, signal);
        if (answer.e) throw new Failure(answer.e);
      }
      if (answer.state !== 'accepted') throw new Failure('declined');
      let sent = 0;
      const show = () => card('sending', 'Sending · ' + Math.floor(total ? sent / total * 100 : 100) + '%', what, total ? sent / total : 1, 'Cancel', cancel);
      show();
      for (let i = 0; i < chosen.length; i++) {
        const file = chosen[i];
        let offset = 0;
        do {
          const want = Math.min(chunk, file.size - offset);
          let data;
          try {
            data = new Uint8Array(await file.slice(offset, offset + want).arrayBuffer());
          } catch (e) {
            throw new Failure('source');
          }
          if (data.length !== want) throw new Failure('source');
          const done = await steady({op: 'put', u: job.id, f: i, o: offset}, data, signal);
          if (done.e) throw new Failure(done.e);
          offset += want;
          sent += want;
          if (!signal.aborted) show();
        } while (offset < file.size);
      }
      end('done', 'Sent', what + '. You can close this page.', 'Send more', () => { idle(); $('pick').click(); });
    } catch (e) {
      if (signal.aborted) return;
      if (fatal(e.code)) {
        sending = null;
        idle();
        return notice(e.code);
      }
      if (job.id) call({op: 'cancel', u: job.id}).catch(() => {});
      if (e.code === 'declined') return end('declined', 'Declined', computer + ' didn’t accept.', 'Close', idle);
      const why = {source: 'A file changed on this phone.', storage: computer + ' couldn’t save it.', gone: 'Stopped on ' + computer + '.'}[e.code];
      end('failed', 'Didn’t send', why || 'Something went wrong.', 'Try again', again);
    }
  }

  const sleep = (ms, signal) => new Promise((resolve, reject) => {
    if (signal.aborted) return reject(new Failure('cancelled'));
    const timer = setTimeout(resolve, ms);
    signal.addEventListener('abort', () => { clearTimeout(timer); reject(new Failure('cancelled')); }, {once: true});
  });

  // ---- start ----

  async function start() {
    if (!key || !window.noble) return notice('code');
    let hello;
    try {
      hello = await call({op: 'hello'});
      if (hello.e) throw new Failure('offline');
    } catch (e) {
      return notice(fatal(e.code) ? e.code : 'offline');
    }
    ({computer, chunk, max: maxSize} = hello);
    files = hello.files || [];
    $('notice').hidden = true;
    $('app').hidden = false;
    $('computer').textContent = computer;
    document.title = computer + ' · MeDrop';
    $('getapp').hidden = apple;
    // Opens MeDrop when it is installed, and otherwise the page to get it.
    if (/Android/.test(navigator.userAgent)) {
      $('getapp').href = 'intent://open#Intent;scheme=medrop;package=dev.deviceshare.android;S.browser_fallback_url=' + encodeURIComponent($('getapp').href) + ';end';
      $('getapp').textContent = 'Use the MeDrop app';
    }
    $('files').replaceChildren();
    files.forEach(row);
    offering();
  }

  // The header and buttons for the files listed now.
  function offering() {
    const total = files.reduce((sum, f) => sum + f.size, 0);
    $('summary').textContent = files.length ? count(files.length) + ' · ' + size(total) : 'Ready for your files';
    $('get').hidden = !files.length || !$('card').hidden;
    delete $('get').dataset.done;
    $('get').disabled = !files.some(f => f.size <= limit());
    downloadButton(files.length > 1 ? 'Download all' : 'Download');
    $('send').className = files.length ? '' : 'primary';
  }

  // Files picked after the page was opened appear without a reload.
  async function more() {
    const answer = await call({op: 'state'});
    if ((answer.count || 0) <= files.length) return;
    const hello = await call({op: 'hello'});
    if (hello.e || downloading) return;
    if (!sending && $('card').dataset.state === 'done') idle();
    for (const file of (hello.files || []).slice(files.length)) {
      files.push(file);
      row(file, files.length - 1);
    }
    offering();
  }

  // Trying again fetches only what did not arrive, so nothing is saved twice.
  $('get').onclick = () => download($('get').dataset.done === 'failed' ? files.filter(f => !f.done) : files);
  $('send').onclick = () => $('pick').click();
  $('pick').onchange = () => {
    const chosen = Array.from($('pick').files);
    $('pick').value = '';
    if (chosen.length && !sending) upload(chosen);
  };
  $('notice').querySelector('button').onclick = () => location.reload();
  addEventListener('hashchange', () => location.reload());
  // Leaving mid transfer loses it. iPhones do not ask; other browsers do.
  addEventListener('beforeunload', e => { if (sending || downloading) e.preventDefault(); });
  // Look for added files, and notice a closed link without keeping it open:
  // asking does not count as use.
  let asking = false;
  setInterval(() => {
    if (asking || dead || document.hidden || sending || downloading || $('app').hidden) return;
    asking = true;
    more().catch(e => {
      if (!fatal(e.code)) return;
      // The other side pressed Done after everything arrived: nothing went wrong.
      if ($('card').dataset.state === 'done' && !$('card').hidden) {
        dead = true;
        $('cardButton').hidden = true;
      } else notice(e.code);
    }).finally(() => { asking = false; });
  }, 2000);

  start();
})();
