import {useEffect, useEffectEvent, useRef, useState} from 'react';
import {createRoot} from 'react-dom/client';
import './home.css';
import {NativePairCamera} from './native-pair-camera';
import {PairCamera} from './pair-camera';
import {Avatar, Icon, Mark, NOTIFY, Sheet, Switch, THEME, active, api, baseName, clean, count, dropTarget, errorText, firstLine, isTextField, pairProblem, paths, personIcon, problem, sameRates, sendProblem, size, stopped, store, updateRates, wails, when, type Ask, type HomeView, type Nearby, type Pairing, type Person, type RateSample, type Received, type Sending} from './ui';

function status(p: Person, sending: Sending[], sent: boolean): {note?: string, bad?: boolean, progress?: number} {
  const jobs = sending.filter(s => s.fingerprint === p.fingerprint), now = jobs.filter(active);
  if (now.length) {
    const total = now.reduce((n, s) => n + s.bytes, 0), done = now.reduce((n, s) => n + s.sent, 0);
    const progress = total ? Math.min(done / total, .97) : 0;
    if (now.some(s => s.state === 'sending')) return {progress, note: done ? Math.floor(progress * 100) + '%' : 'Starting'};
    if (now.some(s => s.state === 'asking')) return {progress, note: 'Waiting for a yes'};
    if (now.every(s => s.state === 'paused')) return {progress, note: 'Paused'};
    return {progress, note: p.presence === 'away' ? 'Away, sends later' : 'Waiting'};
  }
  if (jobs[0] && stopped(jobs[0])) return {note: sendProblem(jobs[0]), bad: true};
  if (sent && jobs[0]?.state === 'done') {
    const skipped = Math.max(0, Math.floor(jobs[0].skipped || 0));
    return {progress: 1, note: skipped > 0 ? 'Sent, ' + skipped + ' skipped' : 'Sent'};
  }
  return p.presence === 'away' ? {note: 'Away'} : {};
}

// One row per transfer, however many files it had.
function transfers(items: Received[]) {
  const groups = new Map<string, Received[]>();
  for (const item of items) {
    const key = item.kind === 'file' && item.transfer_key ? item.transfer_key.replace(/-\d+$/, '') : item.path + item.received;
    groups.set(key, [...groups.get(key) || [], item]);
  }
  return [...groups];
}
function ReceivedRow({items, onError}: {items: Received[], onError: (e: unknown) => void}) {
  const [copied, setCopied] = useState(false);
  const [preview, setPreview] = useState('');
  const item = items[0]!, isText = item.kind !== 'file';
  useEffect(() => {
    setPreview('');
    if (!isText) return;
    let live = true;
    void api().InboxText(item.path).then(raw => { if (live) setPreview(firstLine(raw)); }).catch(() => {});
    return () => { live = false; };
  }, [item.path, isText]);
  const title = isText ? (preview || (item.kind === 'url' ? 'Link' : 'Text')) : clean(item.name);
  const act = async () => {
    try {
      if (!isText) return await api().ShowReceived(item.path);
      await api().CopyText(await api().InboxText(item.path));
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch (e) { onError(e); }
  };
  return <li className="received">
    <Icon name={item.kind === 'url' ? 'link' : isText ? 'text' : 'file'}/>
    <span><strong title={title}><bdi>{title}</bdi></strong><small>{items.length > 1 && '+' + (items.length - 1) + ' · '}<bdi>{clean(item.sender)}</bdi>, {when(item.received)}</small></span>
    <button className="link" onClick={() => void act()} aria-label={(isText ? 'Copy ' : 'Show ') + title}>{copied ? 'Copied' : isText ? 'Copy' : 'Show'}</button>
  </li>;
}

function PairingSheet({pairing, error, run}: {pairing: Pairing, error?: string, run: (f: () => Promise<unknown>) => void}) {
  const {id, state} = pairing, name = clean(pairing.name);
  const close = () => run(() => api().CancelPairing(id));
  const finished = useEffectEvent(close);
  useEffect(() => {
    if (state !== 'done') return;
    const timer = setTimeout(() => finished(), 1600);
    return () => clearTimeout(timer);
  }, [state]);
  return <Sheet title={name} onClose={close} error={error}>
    <div className="center">
      <Avatar name={name} icon={pairing.device === 'phone' ? 'phone' : 'computer'} size={64} progress={state === 'done' ? 1 : undefined}/>
      {pairing.code && (state === 'compare' || state === 'waiting') && <output className="code">{pairing.code.slice(0, 3)} {pairing.code.slice(3)}</output>}
      <p role="status">{{connecting: 'Connecting', compare: 'Same code on both?', waiting: 'Now say yes on the other one', done: 'Connected', declined: 'Not connected', failed: pairProblem(pairing.reason)}[state]}</p>
    </div>
    {state === 'compare' && <div className="stack">
      <button className="primary" onClick={() => run(() => api().ConfirmPairing(id, true))}>Yes, it’s mine</button>
      <button onClick={() => run(() => api().ConfirmPairing(id, false))}>Yes, it’s someone else’s</button>
      <button className="quiet" onClick={close}>No</button>
    </div>}
    {state === 'failed' && <button onClick={close}>Close</button>}
  </Sheet>;
}

function AskSheet({ask, error, run}: {ask: Ask, error?: string, run: (f: () => Promise<unknown>) => void}) {
  const [answered, setAnswered] = useState(false);
  const answeredRef = useRef(false);
  const readyAt = useRef(0);
  const files = ask.files || 1, name = clean(ask.peer);
  const answer = (accept: boolean) => { if (answeredRef.current) return; answeredRef.current = true; setAnswered(true); run(() => api().AnswerIncoming(ask.id, accept).catch(e => { answeredRef.current = false; setAnswered(false); throw e; })); };
  const onKey = useEffectEvent((e: KeyboardEvent) => {
    if (e.defaultPrevented || e.repeat || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
    if (e.key !== 'Enter' && e.key !== 'Escape') return;
    if (isTextField(e.target) || isTextField(document.activeElement)) return;
    if (Date.now() < readyAt.current) { e.preventDefault(); return; }
    if (e.key === 'Escape') { e.preventDefault(); answer(false); return; }
    if (document.activeElement instanceof HTMLButtonElement) return;
    e.preventDefault();
    answer(true);
  });
  useEffect(() => {
    readyAt.current = Date.now() + 500;
    addEventListener('keydown', onKey);
    return () => removeEventListener('keydown', onKey);
  }, [ask.id]);
  return <Sheet title={name} error={error}>
    <div className="center">
      <Avatar name={name} size={64}/>
      <p><strong>{ask.kind !== 'file' ? 'A message' : files > 1 ? count(files, 'file') : <bdi>{clean(ask.name)}</bdi>}</strong><small>{size(ask.bytes || ask.size)}</small></p>
    </div>
    <div className="pair">
      <button disabled={answered} onClick={() => answer(false)}>Decline</button>
      <button className="primary" disabled={answered} onClick={() => answer(true)}>Accept</button>
    </div>
  </Sheet>;
}

function PersonSheet({person, sending, rates, error, run, send, onClose}: {
  person: Person, sending: Sending[], rates: Record<string, string>, error?: string, run: (f: () => Promise<unknown>) => void, send: (p: Person, paths: string[], text?: string) => void, onClose: () => void,
}) {
  const [text, setText] = useState<string>();
  const [removing, setRemoving] = useState(false);
  const jobs = sending.filter(s => s.fingerprint === person.fingerprint);
  const failed = jobs[0] && stopped(jobs[0]) ? jobs[0] : undefined;
  const setMine = (mine: boolean) => { if (mine !== person.mine) run(() => api().SetMine(person.name, person.fingerprint, mine)); };
  if (text !== undefined) return <Sheet title={clean(person.name)} pin={person.fingerprint} onClose={onClose} error={error}>
    <form className="stack" onSubmit={e => { e.preventDefault(); if (text) send(person, [], text); }}>
      <textarea aria-label="Text" autoFocus rows={5} value={text} onChange={e => setText(e.target.value)} onKeyDown={e => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) e.currentTarget.form!.requestSubmit(); }}/>
      <button className="primary" disabled={!text}>Send</button>
    </form>
  </Sheet>;
  return <Sheet title={clean(person.name)} pin={person.fingerprint} onClose={onClose} error={error}>
    <div className="choices">
      <button onClick={() => run(async () => { const picked = await api().ChooseFiles(); if (picked?.length) send(person, picked); })}><Icon name="file" size={24}/>Files</button>
      <button onClick={() => run(async () => { const picked = await api().ChooseFolder(); if (picked) send(person, [picked]); })}><Icon name="folder" size={24}/>Folder</button>
      <button onClick={() => setText('')}><Icon name="text" size={24}/>Text</button>
    </div>
    {jobs.filter(active).map(s => {
      const rate = rates[s.id];
      return <div className="row" key={s.id}><span className="send-info"><span className="cut"><bdi>{s.kind !== 'file' ? 'Text' : s.files > 1 ? count(s.files, 'file') : clean(s.name)}</bdi></span>{rate && <small>{rate}</small>}</span><button className="link" onClick={() => run(() => api().QueueAction(s.id, 'cancel'))}>Cancel</button></div>;
    })}
    {failed && <div className="row"><span className="cut error">{sendProblem(failed)}</span>
      <button className="link" onClick={() => run(() => api().QueueAction(failed.id, 'discard'))}>Clear</button>
      <button className="link" onClick={() => run(() => api().QueueAction(failed.id, 'retry'))}>Try again</button></div>}
    <div>
      <div className="segments" role="group" aria-label="Whose device">
        <button aria-pressed={person.mine} onClick={() => setMine(true)}>My device</button>
        <button aria-pressed={!person.mine} onClick={() => setMine(false)}>Someone else’s</button>
      </div>
      <small>{person.mine ? 'Files from it save by themselves' : 'You’re asked before anything is saved'}</small>
    </div>
    <div className="row">
      <details><summary>Security code</summary><code>{person.fingerprint.match(/.{1,4}/g)?.join(' ')}</code></details>
      <button className="link danger" onClick={() => removing ? run(async () => { await api().Revoke(person.name, person.fingerprint); onClose(); }) : setRemoving(true)}>{removing ? 'Really remove?' : 'Remove'}</button>
    </div>
  </Sheet>;
}

function AddSheet({home, error, run, onClose}: {home: HomeView, error?: string, run: (f: () => Promise<unknown>) => void, onClose: () => void}) {
  const {on, reachable, fixed} = home.listening, ready = (on || !!fixed) && reachable;
  const [qr, setQR] = useState('');
  const [qrError, setQRError] = useState('');
  const [scan, setScan] = useState<'' | 'web' | 'native'>('');
  useEffect(() => {
    if (!ready) return;
    let live = true;
    setQRError('');
    void api().PairingCode().then(c => { if (live) setQR(c.qr_png); }).catch(() => { if (live) setQRError('Couldn’t load the code'); });
    return () => { live = false; };
  }, [ready]);
  const found = (card: string) => { setScan(''); run(() => api().PairWith('', '', card)); };
  return <Sheet title="Add a device" onClose={onClose} error={error || qrError}>
    {home.nearby.length > 0 && <div className="stack">{home.nearby.map(n => <NearbyTile key={n.address} nearby={n} run={run}/>)}</div>}
    {scan ? scan === 'native' ? <NativePairCamera getAPI={api} onCard={found}/> : <PairCamera onCard={found} fallback="Scan from the other device instead"/>
      : ready ? <div className="center">{qr && <img className="qr" src={'data:image/png;base64,' + qr} alt="Code to scan with the other device"/>}<p>Scan with MeDrop on the other device</p></div>
      : (on || fixed) ? <p className="center">Connect to Wi-Fi first</p>
      : <div className="center"><p>Others can’t find this device</p><button className="primary" onClick={() => run(() => api().SetReceiving(true))}>Turn on receiving</button></div>}
    <button onClick={() => { if (scan) setScan(''); else void api().NativePairingCameraAvailable().catch(() => false).then(yes => setScan(yes ? 'native' : 'web')); }}>{scan ? 'Show my code' : 'Scan its code'}</button>
  </Sheet>;
}

function SettingsSheet({home, error, run, onClose, onNotificationsChange}: {home: HomeView, error?: string, run: (f: () => Promise<unknown>) => void, onClose: () => void, onNotificationsChange: (enabled: boolean) => void}) {
  const [login, setLogin] = useState<{supported: boolean, installed: boolean}>();
  const [menu, setMenu] = useState<{supported: boolean, installed: boolean}>();
  const [notify, setNotify] = useState(store.get(NOTIFY) !== '0');
  const [showQuit, setShowQuit] = useState(false);
  useEffect(() => { let live = true; void api().CanQuit?.().then(value => { if (live) setShowQuit(value); }); return () => { live = false; }; }, []);
  const [theme, setTheme] = useState(document.documentElement.dataset.theme || 'system');
  useEffect(() => {
    let live = true;
    void api().GetAutostart().then(v => { if (live) setLogin(v); }).catch(() => {});
    if (typeof api().GetShareMenu === 'function') {
      void api().GetShareMenu!().then(v => { if (live) setMenu(v); }).catch(() => {});
    }
    return () => { live = false; };
  }, []);
  return <Sheet title="Settings" onClose={onClose} error={error}>
    <div className="rows">
      <Switch label="Receiving" on={home.listening.on || !!home.listening.fixed} disabled={home.listening.fixed} onChange={on => run(() => api().SetReceiving(on))}/>
      <div className="row"><span>Save to</span><button className="link folder" title={clean(home.folder)} onClick={() => run(() => api().ChooseSaveFolder())}>{home.folder ? <bdi>{clean(baseName(home.folder))}</bdi> : 'Choose'}</button></div>
      <Switch label="Notifications" on={notify} onChange={on => { setNotify(on); store.set(NOTIFY, on ? '1' : '0'); onNotificationsChange(on); }}/>
      {login?.supported && <Switch label="Open at login" on={login.installed} onChange={on => run(async () => { await (on ? api().InstallAutostart() : api().RemoveAutostart()); setLogin(await api().GetAutostart()); })}/>}
      {menu?.supported && typeof api().SetShareMenu === 'function' && <Switch label="Right-click menu" on={menu.installed} onChange={on => run(async () => { await api().SetShareMenu!(on); setMenu(await api().GetShareMenu!()); })}/>}
      <label className="row"><span>Appearance</span><select value={theme} onChange={e => { setTheme(e.target.value); document.documentElement.dataset.theme = e.target.value; store.set(THEME, e.target.value); }}>
        <option value="system">System</option><option value="light">Light</option><option value="dark">Dark</option>
      </select></label>
    </div>
    {showQuit && <button className="quiet" onClick={() => { void api().Quit?.(); }}>Quit MeDrop</button>}
    <button className="quiet" onClick={() => { location.hash = 'advanced'; location.reload(); }}>Advanced</button>
  </Sheet>;
}

function NearbyTile({nearby, run}: {nearby: Nearby, run: (f: () => Promise<unknown>) => void}) {
  const icon = nearby.device === 'phone' || nearby.device === 'computer' ? nearby.device : undefined;
  return <button className="tile" onClick={() => run(() => api().PairWith(nearby.name, nearby.address, ''))}><Avatar name={nearby.name} icon={icon || 'plus'} badge={icon ? 'plus' : undefined}/><strong><bdi>{clean(nearby.name)}</bdi></strong></button>;
}

async function notifyNew(before: HomeView, now: HomeView) {
  if (document.hasFocus() || store.get(NOTIFY) === '0') return;
  if (await api().WindowIsHidden?.()) return;
  const say = async (id: string, body: string) => {
    if (store.get(NOTIFY) === '0') return;
    await api().RememberRequestNotification?.(id);
    void api().Notify('MeDrop', body).catch(() => {});
  };
  const seen = new Set(before.received.map(r => r.transfer_key));
  for (const [, items] of transfers(now.received.filter(r => !seen.has(r.transfer_key)))) {
    const item = items[0]!;
    await say('received:' + item.transfer_key, (item.kind !== 'file' ? 'Text' : count(items.length, 'file')) + ' from ' + clean(item.sender));
  }
  for (const ask of now.incoming) if (!before.incoming.some(a => a.id === ask.id)) {
    await say('transfer:' + ask.id, clean(ask.peer) + (ask.files && ask.files > 1 ? ` wants to send ${ask.files} items` : ' wants to send an item'));
  }
  if (now.pairing?.incoming && now.pairing.state === 'compare' && before.pairing?.state !== 'compare') await say('pairing:' + now.pairing.id, clean(now.pairing.name) + ' wants to connect');
}

function Home() {
  const [home, setHome] = useState<HomeView>();
  const [down, setDown] = useState('');
  const [error, setError] = useState('');
  const [held, setHeld] = useState<string[]>([]);
  const [heldSent, setHeldSent] = useState<string[]>([]); // who already got them
  const [sheet, setSheet] = useState(''); // add, settings or a device's identity
  const [sent, setSent] = useState<Record<string, number>>({});
  const [rates, setRates] = useState<Record<string, string>>({});
  const rateSamples = useRef(new Map<string, RateSample>());
  const last = useRef<HomeView>(undefined);

  const arrived = useEffectEvent((next: HomeView) => {
    const before = last.current;
    last.current = next;
    setHome(next);
    setDown('');
    const nextRates = updateRates(rateSamples.current, next.sending, Date.now());
    setRates(old => sameRates(old, nextRates) ? old : nextRates);
    if (next.pairing && sheet === 'add') setSheet('');
    if (!before || before.revision === next.revision) return;
    void notifyNew(before, next);
    const done = next.sending.filter(s => s.state === 'done' && before.sending.find(b => b.id === s.id)?.state !== 'done');
    if (done.length) setSent(old => ({...old, ...Object.fromEntries(done.map(s => [s.fingerprint, Date.now()]))}));
  });
  useEffect(() => {
    let live = true;
    void (async () => {
      let since = '', misses = 0;
      while (live) {
        try {
          const next = await api().Home(since, document.hidden);
          if (!live) return;
          since = next.revision; misses = 0;
          arrived(next);
        } catch (e) {
          since = '';
          if (!live) return;
          if (/HTTP 404/.test(errorText(e))) setDown('old');
          else if (misses++ > 0) setDown('stopped');
          else { try { await api().StartEngine(); continue; } catch { setDown('stopped'); } }
          await new Promise(resolve => setTimeout(resolve, 1500));
        }
      }
    })();
    // Look around at once when the window comes back.
    const reportVisibility = () => {
      void api().SetWindowHidden?.(document.hidden).then(resumed => {
        if (!live || !resumed || document.hidden) return;
        void api().Home('', false).then(current => { if (live) { last.current = current; arrived(current); } }).catch(() => {});
      });
    };
    const reportNotifications = () => { void api().SetRequestNotifications?.(store.get(NOTIFY) !== '0'); };
    window.addEventListener('focus', reportVisibility);
    window.addEventListener('blur', reportVisibility);
    document.addEventListener('visibilitychange', reportVisibility);
    reportVisibility();
    reportNotifications();
    return () => { live = false; document.removeEventListener('visibilitychange', reportVisibility); window.removeEventListener('focus', reportVisibility); window.removeEventListener('blur', reportVisibility); };
  }, []);
  useEffect(() => {
    const times = Object.values(sent);
    if (!times.length) return;
    const wait = Math.max(0, Math.min(...times) + 4000 - Date.now());
    const timer = setTimeout(() => {
      const now = Date.now();
      setSent(old => Object.fromEntries(Object.entries(old).filter(([, at]) => now - at < 4000)));
    }, wait);
    return () => clearTimeout(timer);
  }, [sent]);
  const pairingID = home?.pairing?.id, incomingID = home?.incoming[0]?.id;
  useEffect(() => { setError(''); }, [sheet, pairingID, incomingID]);

  const run = (f: () => Promise<unknown>) => { setError(''); f().catch(e => setError(problem(e))); };
  const clearHeld = () => { setHeld([]); setHeldSent([]); };
  const send = (p: Person, files: string[], text = '', keepHeld = false) => run(async () => {
    if (keepHeld) setHeldSent(old => [...old, p.fingerprint]);
    try { await api().Send(p.name, p.fingerprint, files, text); }
    catch (e) { setHeldSent(old => old.filter(pin => pin !== p.fingerprint)); throw e; }
    if (!keepHeld) setSheet('');
  });
  const open = (name: string) => { setError(''); setSheet(name); };
  // More files join those still held, unless somebody already got them.
  const hold = (files: string[]) => { setHeld([...new Set([...(heldSent.length ? [] : held), ...files])]); setHeldSent([]); };
  const handed = useEffectEvent((files: string[] | null) => { if (!files?.length) return; hold(files); setSheet(old => old === 'add' || old === 'settings' ? '' : old); }); // a half-written text stays
  const dropped = useEffectEvent((x: number, y: number, files: string[]) => {
    const pin = document.elementFromPoint(x, y)?.closest<HTMLElement>('[data-pin]')?.dataset.pin;
    const person = home?.people.find(p => p.fingerprint === pin);
    if (person) send(person, files); else hold(files);
  });
  useEffect(() => {
    void api().InitialShareSelection().then(files => handed(files)).catch(() => {});
    wails()?.OnFileDrop?.((x, y, files) => dropped(x, y, files), true);
    // Files chosen in the file manager while the app is already open.
    const off = wails()?.EventsOn?.('share-selection', files => handed(files));
    return () => { off?.(); wails()?.OnFileDropOff?.(); };
  }, []);

  if (down || !home) return <main className="home blank" style={dropTarget}>
    <Mark size={64}/>
    {down === 'old' ? <><p>MeDrop was updated</p><button className="primary" onClick={() => run(() => api().RestartEngine())}>Finish updating</button></>
      : down ? <><p>MeDrop stopped</p><button className="primary" onClick={() => run(() => api().StartEngine())}>Start again</button></> : null}
    {error && <p role="alert" className="error">{error}</p>}
  </main>;
  if (!home.listening.asked && !home.listening.fixed) return <main className="home blank" style={dropTarget}>
    <Mark size={64}/>
    <h1>Receive files here?</h1>
    <p>People nearby will see “<bdi>{clean(home.self.name)}</bdi>”. Only devices you add can send.</p>
    <div className="stack"><button className="primary" onClick={() => run(() => api().SetReceiving(true))}>Turn on</button><button className="quiet" onClick={() => run(() => api().SetReceiving(false))}>Not now</button></div>
    {error && <p role="alert" className="error">{error}</p>}
  </main>;

  const {people, nearby, pairing, incoming, sending, received, listening} = home;
  const group = (title: string, list: Person[]) => list.length > 0 && <section aria-label={title}><h2>{title}</h2><div className="tiles">{list.map(p => {
    const {note, bad, progress} = status(p, sending, p.fingerprint in sent);
    return <button className="tile" key={p.fingerprint} data-pin={p.fingerprint} data-away={p.presence === 'away' || undefined} style={dropTarget} onClick={() => held.length && !heldSent.includes(p.fingerprint) ? send(p, held, '', true) : open(p.fingerprint)}>
      <Avatar name={p.name} icon={personIcon(p)} progress={progress}/>
      <span><strong><bdi>{clean(p.name)}</bdi></strong>{note && <small className={bad ? 'error' : undefined}>{note}</small>}</span>
    </button>;
  })}</div></section>;
  const person = people.find(p => p.fingerprint === sheet);
  const close = () => open('');
  const groups = transfers(received);
  return <div className="home" style={dropTarget}>
    <header>
      <Mark size={24}/><strong><bdi>{clean(home.self.name)}</bdi></strong>
      {!listening.on && !listening.fixed ? <button className="link" onClick={() => run(() => api().SetReceiving(true))}>Receiving is off</button> : !listening.reachable && <small>No network</small>}
      <span className="space"/>
      <button onClick={() => open('add')}><Icon name="plus" size={16}/>Add</button>
      <button className="icon" aria-label="Settings" onClick={() => open('settings')}><Icon name="settings"/></button>
    </header>
    <div className="columns">
      <main>
        {held.length > 0 && <div className="held" role="status"><Icon name="file"/><span className="cut"><strong>{held.length > 1 ? count(held.length, 'item') : <bdi>{clean(baseName(held[0]!))}</bdi>}</strong><small>Choose who gets it</small></span>{heldSent.length ? <button onClick={clearHeld}>Done</button> : <button className="icon" aria-label="Don’t send" onClick={clearHeld}><Icon name="close"/></button>}</div>}
        {group('My devices', people.filter(p => p.mine))}
        {group('People', people.filter(p => !p.mine))}
        {nearby.length > 0 && <section aria-label="Nearby"><h2>Nearby</h2><div className="tiles">{nearby.map(n => <NearbyTile key={n.address} nearby={n} run={run}/>)}</div></section>}
        {!people.length && !nearby.length && <div className="nobody"><svg viewBox="0 0 240 240" aria-hidden="true"><circle cx="120" cy="120" r="48"/><circle cx="120" cy="120" r="80"/><circle cx="120" cy="120" r="112"/></svg><Mark size={48}/><p>Open MeDrop on your other device</p></div>}
        {people.length > 0 && !sending.length && !held.length && <p className="hint">Drop files on a device</p>}
        {error && !sheet && <p role="alert" className="error">{error}</p>}
      </main>
      {groups.length > 0 && <aside aria-label="Received"><h2>Received</h2><ul>{groups.map(([key, items]) => <ReceivedRow key={key} items={items} onError={e => setError(problem(e))}/>)}</ul></aside>}
    </div>
    {person ? <PersonSheet key={sheet} person={person} sending={sending} rates={rates} error={error} run={run} send={send} onClose={close}/>
      : sheet === 'add' ? <AddSheet home={home} error={error} run={run} onClose={close}/>
      : sheet === 'settings' ? <SettingsSheet home={home} error={error} run={run} onClose={close} onNotificationsChange={enabled => { void api().SetRequestNotifications?.(enabled); }}/> : null}
    {/* Requests open on top, so nothing being written is lost. */}
    {pairing ? <PairingSheet key={pairing.id} pairing={pairing} error={error} run={run}/>
      : incoming[0] && <AskSheet key={incoming[0].id} ask={incoming[0]} error={error} run={run}/>}
  </div>;
}

createRoot(document.getElementById('app')!).render(<Home/>);
