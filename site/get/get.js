'use strict';
// The other side of internal/weblink. The part of the address after "#" is
// the secret: it is never sent anywhere. Public servers only pass sealed
// introductions; the files come over a direct WebRTC data channel.
(async () => {
  const $ = id => document.getElementById(id);
  const encoder = new TextEncoder(), decoder = new TextDecoder();
  const content = query => document.querySelector(query).content;
  // The page policy is the one list of servers.
  const relays = content('meta[http-equiv="Content-Security-Policy"]').split('connect-src')[1].split(';')[0].trim().split(/\s+/);
  const stun = content('meta[name="stun"]').split(' ').filter(Boolean);
  const memoryLimit = 500e6; // the most held in memory when there is no storage
  const maxFiles = 100;

  const hex = bytes => Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
  const random = n => crypto.getRandomValues(new Uint8Array(n));
  const delay = (ms, value) => new Promise(resolve => setTimeout(resolve, ms, value));

  function size(n) {
    if (n < 1000) return n + ' B';
    const units = ['KB', 'MB', 'GB', 'TB'];
    let i = -1;
    do { n /= 1000; i++; } while (n >= 999.5 && i < units.length - 1);
    return (n < 10 ? n.toFixed(1) : Math.round(n)) + ' ' + units[i];
  }

  // ---- what the person sees ----

  const reasons = {
    link: ['This link is not complete', 'Ask the sender for it again.'],
    old: ['This browser cannot open the link', 'Try a newer Chrome, Edge, Firefox or Safari.'],
    servers: ['Could not connect', 'The servers that introduce the two sides could not be reached. Check your connection.'],
    nobody: ['The sender did not answer', 'The link may be closed, used or expired, or the sender is offline.'],
    taken: ['This link is already in use', 'It works in one browser only. Ask the sender for a new one.'],
    blocked: ['No direct way through', 'A network between you and the sender blocks it. Try other Wi-Fi or mobile data, and ask for a new link.'],
    lost: ['The connection was lost', 'Ask the sender for a new link.'],
    bye: ['The sender closed the link', 'Ask for a new one if you still need the files.'],
  };

  function card(title, text, again) {
    $('card').hidden = false;
    $('title').textContent = title;
    $('text').textContent = text;
    $('again').hidden = !again;
  }
  $('again').onclick = () => location.reload();

  let over = false; // nothing more will happen
  function fail(reason) {
    if (over) return;
    over = true;
    card(...reasons[reason], reason === 'servers' || reason === 'nobody');
    $('get').hidden = true;
    for (const f of files) if (f.state === 'busy') { drop(f); say(f, 'Not finished', 'bad'); }
    close();
  }

  // ---- sealed introductions ----

  const text = location.hash.slice(1);
  if (!/^[A-Za-z0-9_-]{43}$/.test(text)) return card(...reasons.link);
  if (!window.isSecureContext || !crypto.subtle || !window.RTCPeerConnection || !window.noble) return card(...reasons.old);

  const secret = Uint8Array.from(atob(text.replace(/-/g, '+').replace(/_/g, '/') + '='), c => c.charCodeAt(0));
  const base = await crypto.subtle.importKey('raw', secret, 'HKDF', false, ['deriveBits']);
  const derive = async (purpose, direction) => new Uint8Array(await crypto.subtle.deriveBits(
    {name: 'HKDF', hash: 'SHA-256', salt: new Uint8Array(0), info: encoder.encode(`medrop link 1\0${purpose}\0${direction}`)}, base, 256));
  const aead = async (direction, use) => crypto.subtle.importKey('raw', await derive('seal', direction), 'AES-GCM', false, [use]);
  const toApp = await aead('to-app', 'encrypt'), toPage = await aead('to-page', 'decrypt');
  const postTopic = hex(await derive('topic', 'to-app')), listenTopic = hex(await derive('topic', 'to-page'));

  async function seal(message) {
    const json = encoder.encode(JSON.stringify(message));
    const plain = new Uint8Array(1200);
    if (json.length > plain.length - 2) throw new Error('introduction too long');
    new DataView(plain.buffer).setUint16(0, json.length);
    plain.set(json, 2);
    const iv = random(12);
    const sealed = new Uint8Array(await crypto.subtle.encrypt({name: 'AES-GCM', iv}, toApp, plain));
    return btoa(String.fromCharCode(...iv, ...sealed));
  }

  async function open(wire) {
    if (typeof wire !== 'string' || wire.length !== 1640) return null;
    try {
      const raw = Uint8Array.from(atob(wire), c => c.charCodeAt(0));
      const plain = new Uint8Array(await crypto.subtle.decrypt({name: 'AES-GCM', iv: raw.subarray(0, 12)}, toPage, raw.subarray(12)));
      const n = new DataView(plain.buffer).getUint16(0);
      const m = JSON.parse(decoder.decode(plain.subarray(2, 2 + n)));
      return Math.abs(Date.now() - m.t) < 15 * 60000 ? m : null;
    } catch (e) {
      return null;
    }
  }

  // A server only takes signed events. Each gets a key of its own, so they
  // cannot be linked by their author.
  function event(topic, body) {
    const key = noble.schnorr.utils.randomSecretKey();
    const pubkey = hex(noble.schnorr.getPublicKey(key));
    const created_at = Math.floor(Date.now() / 1000), kind = 25050, tags = [['x', topic]];
    const id = noble.sha256(encoder.encode(JSON.stringify([0, pubkey, created_at, kind, tags, body])));
    return {id: hex(id), pubkey, created_at, kind, tags, content: body, sig: hex(noble.schnorr.sign(id, key))};
  }

  function servers(onText) {
    const live = new Set(), sockets = [];
    let ready;
    const first = new Promise(resolve => { ready = resolve; });
    for (const url of relays) {
      let ws, count = 0, since = Date.now();
      try { ws = new WebSocket(url); } catch (e) { continue; }
      sockets.push(ws);
      ws.onopen = () => ws.send(JSON.stringify(['REQ', 'l', {kinds: [25050], '#x': [listenTopic], limit: 0}]));
      ws.onclose = () => live.delete(ws);
      ws.onmessage = e => {
        if (Date.now() - since > 60000) { since = Date.now(); count = 0; }
        if (++count > 120 || typeof e.data !== 'string' || e.data.length > 8192) return;
        let m;
        try { m = JSON.parse(e.data); } catch (err) { return; }
        if (!Array.isArray(m)) return;
        if (m[0] === 'EOSE') { live.add(ws); ready(true); }
        if (m[0] === 'EVENT' && m[2]) onText(m[2].content);
      };
    }
    return {
      ready: () => Promise.race([first, delay(15000, false)]),
      post(body) {
        for (const ws of live) if (ws.readyState === 1) ws.send(JSON.stringify(['EVENT', event(postTopic, body)]));
      },
      close() { for (const ws of sockets) ws.close(); },
    };
  }

  // ---- the direct connection ----

  // The link belongs to one browser. Remember which one, so a reload works.
  let client;
  try { client = sessionStorage.getItem('medrop-link'); } catch (e) { /* private browsing */ }
  if (!/^[0-9a-f]{32}$/.test(client || '')) {
    client = hex(random(16));
    try { sessionStorage.setItem('medrop-link', client); } catch (e) { /* private browsing */ }
  }
  let number = 0;

  function fields(sdp) {
    const value = name => (sdp.split(/\r?\n/).find(l => l.startsWith(name)) || '').slice(name.length);
    const a = [];
    for (const line of sdp.split(/\r?\n/)) {
      if (!line.startsWith('a=candidate:')) continue;
      const [, component, transport, , ip, port, , type] = line.split(' ');
      // Names ending in .local hide an address and cannot be used from outside.
      if (component !== '1' || transport.toLowerCase() !== 'udp' || !/^[0-9a-fA-F.:]+$/.test(ip)) continue;
      const kind = {host: 'h', srflx: 's'}[type];
      if (kind && a.length < 12) a.push(kind + (ip.includes(':') ? `[${ip}]` : ip) + ':' + port);
    }
    return {u: value('a=ice-ufrag:'), p: value('a=ice-pwd:'), f: value('a=fingerprint:sha-256 ').replace(/:/g, '').toLowerCase(), a};
  }

  // Written from checked fields, so nothing that arrived is used as it is.
  function answerSDP(m, mid) {
    const ice = /^[A-Za-z0-9+/]{4,256}$/;
    if (!ice.test(m.u) || !ice.test(m.p) || !/^[0-9a-f]{64}$/.test(m.f)) throw new Error('bad answer');
    const lines = ['v=0', 'o=- 1 1 IN IP4 0.0.0.0', 's=-', 't=0 0', 'a=group:BUNDLE ' + mid,
      'm=application 9 UDP/DTLS/SCTP webrtc-datachannel', 'c=IN IP4 0.0.0.0', 'a=mid:' + mid,
      'a=ice-ufrag:' + m.u, 'a=ice-pwd:' + m.p, 'a=fingerprint:sha-256 ' + m.f.toUpperCase().match(/../g).join(':'),
      'a=setup:active', 'a=sctp-port:5000', 'a=max-message-size:65536'];
    (Array.isArray(m.a) ? m.a.slice(0, 12) : []).forEach((c, i) => {
      const found = /^([hs])(\[[0-9a-fA-F:.]{2,45}\]|[0-9.]{7,15}):([0-9]{1,5})$/.exec(c);
      if (!found) return;
      const [, kind, ip, port] = found;
      lines.push(`a=candidate:${i + 1} 1 udp ${kind === 'h' ? 2130706431 : 1694498815} ${ip.replace(/[[\]]/g, '')} ${port} typ ${kind === 'h' ? 'host' : 'srflx raddr 0.0.0.0 rport 9'}`);
    });
    return lines.join('\r\n') + '\r\n';
  }

  function gathered(pc) {
    return Promise.race([delay(3000), new Promise(resolve => {
      const check = () => { if (pc.iceGatheringState === 'complete') resolve(); };
      pc.addEventListener('icegatheringstatechange', check);
      check();
    })]);
  }

  // connect resolves with an open channel, or rejects with a reason.
  async function connect() {
    let answered, session;
    const answer = new Promise(resolve => { answered = resolve; });
    const line = servers(async wire => {
      const m = await open(wire);
      if (m && m.s === session) answered(m);
    });
    let pc;
    try {
      if (!await line.ready()) throw 'servers';
      pc = new RTCPeerConnection({iceServers: stun.length ? [{urls: stun}] : []});
      const dc = pc.createDataChannel('medrop');
      dc.binaryType = 'arraybuffer';
      const opened = new Promise(resolve => dc.addEventListener('open', () => resolve(true)));
      await pc.setLocalDescription(await pc.createOffer());
      await gathered(pc);
      const mine = fields(pc.localDescription.sdp);
      const mid = /a=mid:([A-Za-z0-9]{1,16})/.exec(pc.localDescription.sdp)[1];
      session = hex(random(16));
      number = Math.max(number + 1, Date.now());
      let m;
      for (let i = 0; i < 10 && !m && !over; i++) {
        // Servers keep nothing, so ask again until the sender answers.
        line.post(await seal({k: 'offer', t: Date.now(), c: client, n: number, s: session, ...mine}));
        m = await Promise.race([answer, delay(3000)]);
      }
      if (!m) throw 'nobody';
      if (m.k !== 'answer') throw 'taken';
      await pc.setRemoteDescription({type: 'answer', sdp: answerSDP(m, mid)});
      // Listen before waiting: the sender speaks as soon as the channel opens.
      listen(pc, dc);
      if (!await Promise.race([opened, delay(25000, false)])) throw 'blocked';
    } catch (reason) {
      if (pc) pc.close();
      throw typeof reason === 'string' ? reason : 'blocked';
    } finally {
      line.close();
    }
  }

  // ---- keeping the files ----

  function safeName(name) {
    return String(name).replace(/[\\/\p{Cc}\p{Cf}]/gu, '').replace(/^\.+/, '').slice(0, 200) || 'file';
  }

  // First choice: a service worker turns the bytes into a normal download.
  let worker; // registered once; looking again for each file can take seconds
  function streamWorker() {
    worker ||= navigator.serviceWorker.register('sw.js')
      .then(() => Promise.race([navigator.serviceWorker.ready, delay(4000)]))
      .then(registration => registration.active);
    return worker;
  }

  async function streamSink(name, bytes) {
    const {readable, writable} = new TransformStream();
    const active = await streamWorker();
    const channel = new MessageChannel();
    const said = word => new Promise(resolve => {
      channel.port1.addEventListener('message', e => { if (e.data === word) resolve(true); });
    });
    const waiting = said('waiting'), started = said('started');
    channel.port1.start();
    const id = hex(random(16));
    active.postMessage({id, name, size: bytes, readable, port: channel.port2}, [readable, channel.port2]);
    // The frame must not ask before the worker has the stream.
    if (!await Promise.race([waiting, delay(3000, false)])) throw new Error('the worker did not answer');
    const frame = document.createElement('iframe');
    frame.hidden = true;
    frame.src = '_stream/' + id;
    document.body.append(frame);
    if (!await Promise.race([started, delay(5000, false)])) {
      frame.remove();
      throw new Error('the download did not start');
    }
    const writer = writable.getWriter();
    const awake = setInterval(() => active.postMessage({}), 10000);
    return {
      write: data => writer.write(data),
      async finish() { await writer.close(); clearInterval(awake); setTimeout(() => frame.remove(), 60000); },
      abort() { clearInterval(awake); writer.abort().catch(() => {}); setTimeout(() => frame.remove(), 1000); },
    };
  }

  function save(blob, name) {
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = name;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 60000);
  }

  // Second: this page's private storage on disk, saved once it is whole.
  async function storageSink(name, bytes) {
    const {quota, usage} = await navigator.storage.estimate();
    if (quota - usage < bytes) throw new Error('no room');
    const stored = 'medrop-' + Date.now() + '-' + hex(random(8));
    const worker = new Worker('opfs.js');
    const ask = (message, move) => new Promise((resolve, reject) => {
      worker.onmessage = e => e.data ? resolve() : reject(new Error('storage'));
      worker.onerror = () => reject(new Error('storage'));
      worker.postMessage(message, move || []);
    });
    await ask({op: 'open', name: stored});
    return {
      write(data) { const copy = data.slice().buffer; return ask({op: 'write', data: copy}, [copy]); },
      async finish() {
        await ask({op: 'close', name: stored});
        worker.terminate();
        const root = await navigator.storage.getDirectory();
        const file = await (await root.getFileHandle(stored)).getFile();
        const blob = new File([file], name, {type: 'application/octet-stream'});
        save(blob, name);
        return () => save(blob, name);
      },
      abort() { ask({op: 'drop', name: stored}).catch(() => {}).finally(() => worker.terminate()); },
    };
  }

  // Last: memory, for files that are not too large.
  function memorySink(name, bytes) {
    if (bytes > memoryLimit) throw new Error('too big');
    let parts = [];
    return {
      write: async data => { parts.push(data); },
      async finish() {
        const blob = new Blob(parts, {type: 'application/octet-stream'});
        save(blob, name);
        return () => save(blob, name);
      },
      abort() { parts = []; },
    };
  }

  async function makeSink(name, bytes) {
    if ('serviceWorker' in navigator) {
      // Fails where a stream cannot be handed to a worker, as in Safari.
      try { return await streamSink(name, bytes); } catch (e) { console.warn('no stream download', e); }
    }
    if (navigator.storage && navigator.storage.getDirectory) {
      try { return await storageSink(name, bytes); } catch (e) { console.warn('no storage', e); }
    }
    return memorySink(name, bytes);
  }

  // What an earlier visit left behind.
  (async () => {
    const root = await navigator.storage.getDirectory();
    for await (const name of root.keys()) {
      const at = /^medrop-([0-9]+)-/.exec(name);
      if (at && Date.now() - at[1] > 3600000) await root.removeEntry(name);
    }
  })().catch(() => {});

  // ---- receiving ----

  const files = [];
  let expected = 0, channel, peer, wanted = false, current, receiving = false, retrying = false, lastDraw = 0;

  function send(message) {
    if (channel && channel.readyState === 'open') channel.send(JSON.stringify(message));
  }

  function close() {
    const pc = peer;
    peer = channel = null;
    if (pc) pc.close();
  }
  addEventListener('pagehide', () => { if (peer) peer.close(); });

  function say(f, what, kind) {
    f.note.textContent = what;
    f.note.className = kind || '';
  }

  function row(name, bytes) {
    const li = document.createElement('li'), box = document.createElement('div');
    const title = document.createElement('b'), note = document.createElement('small'), bar = document.createElement('i');
    title.textContent = name;
    title.dir = 'auto';
    box.append(title, note);
    li.append(box, bar);
    $('files').append(li);
    const f = {name: safeName(name), size: bytes, state: 'new', li, note, bar, received: 0};
    say(f, size(bytes));
    return f;
  }

  function drop(f) {
    if (f.sink) f.sink.abort();
    f.sink = f.hash = null;
    f.received = 0;
    f.state = 'new';
    f.bar.style.transform = '';
  }

  function draw(force) {
    if (!force && Date.now() - lastDraw < 100) return;
    lastDraw = Date.now();
    const total = files.reduce((n, f) => n + f.size, 0);
    const got = files.reduce((n, f) => n + (f.state === 'done' ? f.size : f.received), 0);
    $('summary').textContent = (files.length === 1 ? '1 file' : files.length + ' files') + ', ' + size(total);
    const busy = wanted && files.some(f => f.state === 'new' || f.state === 'busy');
    $('get').disabled = busy || !channel;
    $('get').textContent = busy ? 'Downloading ' + (total ? Math.floor(got * 100 / total) : 0) + '%' : 'Download';
    if (current) {
      current.bar.style.transform = `scaleX(${current.size ? current.received / current.size : 1})`;
      say(current, size(current.received) + ' of ' + size(current.size));
    }
  }

  async function next() {
    if (!wanted || current || !channel || over) return;
    const f = files.find(f => f.state === 'new' || f.state === 'busy');
    if (!f) return finished();
    current = f;
    const dc = channel;
    if (!f.sink) {
      try {
        f.sink = await makeSink(f.name, f.size);
      } catch (e) {
        f.state = 'bad';
        say(f, 'Too large for this browser to save. Open the link in Chrome on a computer.', 'bad');
        current = null;
        return next();
      }
      f.hash = noble.sha256.create();
      f.chain = Promise.resolve();
      f.received = f.acked = 0;
    }
    f.state = 'busy';
    // The connection may have changed while waiting; the new one asks again.
    if (dc === channel) send({op: 'get', f: files.indexOf(f), at: f.received});
  }

  function finished() {
    wanted = false;
    draw(true);
    const bad = files.filter(f => f.state !== 'done').length;
    if (bad) {
      card(bad === 1 ? '1 file did not arrive' : bad + ' files did not arrive', 'Press Download to try again.');
      return;
    }
    over = true;
    $('get').hidden = true;
    card('All done', 'Your files are in your downloads.');
  }

  function stopped(f, why) {
    if (current !== f) return;
    receiving = false;
    send({op: 'stop', f: files.indexOf(f)});
    drop(f);
    f.state = 'bad';
    say(f, why, 'bad');
    current = null;
    next();
    draw(true);
  }

  function chunk(data) {
    const f = current;
    if (!f || !receiving) return;
    if (f.received + data.length > f.size) return stopped(f, 'More arrived than was listed.');
    f.hash.update(data);
    f.received += data.length;
    const end = f.received, sink = f.sink;
    // Acknowledged once written, so the sender never runs far ahead of the disk.
    f.chain = f.chain.then(() => sink.write(data)).then(() => {
      if (f.sink === sink && (end - f.acked >= 1 << 20 || end === f.size)) {
        f.acked = end;
        send({op: 'ack', f: files.indexOf(f), at: end});
      }
    }).catch(() => { if (f.sink === sink) stopped(f, 'Saving was stopped.'); });
    draw();
  }

  async function end(f, sum) {
    receiving = false;
    const sink = f.sink;
    await f.chain;
    if (f.sink !== sink) return;
    if (f.received !== f.size || hex(f.hash.digest()) !== sum) {
      return stopped(f, 'Did not match what was sent, so it was not kept.');
    }
    try {
      f.save = await sink.finish();
    } catch (e) {
      return stopped(f, 'Saving was stopped.');
    }
    f.sink = f.hash = null;
    f.state = 'done';
    f.bar.style.transform = 'scaleX(1)';
    say(f, size(f.size) + ', saved', 'ok');
    if (f.save) {
      const button = document.createElement('button');
      button.type = 'button';
      button.textContent = 'Save';
      button.onclick = f.save;
      f.li.insertBefore(button, f.bar);
    }
    current = null;
    send({op: 'got', f: files.indexOf(f)});
    next();
    draw(true);
  }

  function message(m) {
    if (m.op === 'files' && Number.isInteger(m.n) && m.n > 0 && m.n <= maxFiles) {
      expected = m.n;
    } else if (m.op === 'file') {
      // After a reconnection the list is already here.
      if (files.length < expected && Number.isSafeInteger(m.size) && m.size >= 0) files.push(row(m.name, m.size));
      ready();
    } else if (m.op === 'begin' && current && m.f === files.indexOf(current) && m.at === current.received) {
      receiving = true;
    } else if (m.op === 'end' && receiving && m.f === files.indexOf(current)) {
      end(current, m.sha256);
    } else if (m.op === 'fail' && current && m.f === files.indexOf(current)) {
      stopped(current, m.why === 'changed' ? 'The sender changed or removed this file.' : 'Asked for too many times.');
    } else if (m.op === 'bye' && !over) {
      fail('bye');
    }
  }

  function ready() {
    if (files.length !== expected || over) return;
    $('card').hidden = true;
    $('get').hidden = false;
    draw(true);
    next();
  }

  function listen(pc, dc) {
    peer = pc;
    let waiting, worked = false;
    const lost = () => {
      // One that never opened is connect's to report, not something to resume.
      if (peer !== pc || !worked) return;
      clearTimeout(waiting);
      close();
      receiving = false;
      current = null;
      reconnect();
    };
    pc.addEventListener('connectionstatechange', () => {
      clearTimeout(waiting);
      if (pc.connectionState === 'failed') lost();
      if (pc.connectionState === 'disconnected') waiting = setTimeout(lost, 6000);
    });
    dc.addEventListener('open', () => { worked = true; channel = dc; if (expected && files.length === expected) ready(); });
    dc.addEventListener('close', () => { if (channel === dc) lost(); });
    dc.addEventListener('message', e => {
      if (peer !== pc) return;
      if (typeof e.data !== 'string') return chunk(new Uint8Array(e.data));
      try { message(JSON.parse(e.data)); } catch (err) { console.warn(err); }
    });
  }

  // A short drop: connect again and go on from where the file stopped.
  async function reconnect() {
    if (over || retrying) return;
    retrying = true;
    card('Connection lost', 'Trying again.');
    $('get').disabled = true;
    const until = Date.now() + 55000;
    while (!over && Date.now() < until) {
      try {
        await connect();
        retrying = false;
        return;
      } catch (reason) {
        if (reason === 'taken') break;
        await delay(2000);
      }
    }
    retrying = false;
    fail('lost');
  }

  $('get').onclick = () => {
    wanted = true;
    $('card').hidden = true;
    for (const f of files) if (f.state === 'bad') { f.state = 'new'; say(f, size(f.size)); }
    next();
    draw(true);
  };

  card('Connecting', 'Looking for the sender.');
  try {
    await connect();
  } catch (reason) {
    fail(reason);
  }
})();
