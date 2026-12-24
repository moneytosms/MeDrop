import {useEffect, useEffectEvent, useRef, useState, type CSSProperties, type ReactNode} from 'react';
import {createRoot} from 'react-dom/client';
import './home.css';
import {NativePairCamera, type NativePairingCameraAPI} from './native-pair-camera';
import {PairCamera} from './pair-camera';

type Person = {name: string, device?: string, fingerprint: string, mine: boolean, presence: 'ready' | 'away' | 'unknown'};
type Nearby = {name: string, address: string, device?: string};
type Pairing = {id: string, name: string, device?: string, code?: string, state: 'connecting' | 'compare' | 'waiting' | 'done' | 'declined' | 'failed', reason?: string, incoming: boolean};
type Ask = {id: string, peer: string, fingerprint: string, name: string, kind: string, size: number, files?: number, bytes?: number};
type Sending = {id: string, peer: string, fingerprint: string, kind: string, name: string, files: number, bytes: number, sent: number, state: string, error?: string, skipped?: number};
type Received = {transfer_key: string, name: string, path: string, kind: string, size: number, sender: string, received: string};
type HomeView = {
  revision: string, self: {name: string, fingerprint: string}, listening: {asked: boolean, on: boolean, reachable: boolean, fixed?: boolean},
  people: Person[], nearby: Nearby[], pairing?: Pairing, incoming: Ask[], sending: Sending[], received: Received[], folder: string,
};
type API = NativePairingCameraAPI & {
  Home(since: string, hidden: boolean): Promise<HomeView>; SetWindowHidden?(hidden: boolean): Promise<boolean>; WindowIsHidden?(): Promise<boolean>; SetRequestNotifications?(enabled: boolean): Promise<void>; RememberRequestNotification?(id: string): Promise<void>; CanQuit?(): Promise<boolean>; Quit?(): Promise<void>; StartEngine(): Promise<void>; RestartEngine(): Promise<void>;
  SetReceiving(on: boolean): Promise<void>; ChooseSaveFolder(): Promise<void>;
  PairWith(name: string, address: string, card: string): Promise<void>; ConfirmPairing(id: string, mine: boolean): Promise<void>;
  CancelPairing(id: string): Promise<void>; PairingCode(): Promise<{card: string, qr_png: string}>;
  AnswerIncoming(id: string, accept: boolean): Promise<void>; SetMine(peer: string, pin: string, mine: boolean): Promise<void>;
  ShowReceived(path: string): Promise<void>; InboxText(path: string): Promise<string>; CopyText(text: string): Promise<void>;
  Send(peer: string, pin: string, paths: string[], text: string): Promise<void>; ChooseFiles(): Promise<string[] | null>; ChooseFolder(): Promise<string>;
  QueueAction(id: string, action: string): Promise<void>; Revoke(name: string, pin: string): Promise<void>;
  InitialShareSelection(): Promise<string[] | null>; Notify(title: string, body: string): Promise<void>;
  GetAutostart(): Promise<{supported: boolean, installed: boolean}>; InstallAutostart(): Promise<void>; RemoveAutostart(): Promise<void>;
  GetShareMenu?(): Promise<{supported: boolean, installed: boolean}>; SetShareMenu?(on: boolean): Promise<void>;
};
type Runtime = {OnFileDrop?(fn: (x: number, y: number, paths: string[]) => void, targetOnly: boolean): void, OnFileDropOff?(): void, EventsOn?(name: string, fn: (files: string[]) => void): () => void};

const api = () => (window as unknown as {go: {main: {App: API}}}).go.main.App;
const wails = () => (window as unknown as {runtime?: Runtime}).runtime;
const dropTarget = {'--wails-drop-target': 'drop'} as CSSProperties;
const errorText = (e: unknown) => e instanceof Error ? e.message : String(e);
const count = (n: number, one: string) => n === 1 ? '1 ' + one : n + ' ' + one + 's';
const baseName = (path: string) => path.split(/[\\/]/).filter(Boolean).at(-1) || path;
// Names come from other devices. Drop anything that could disguise them.
const clean = (s: string) => s.replace(/[\p{Cc}\p{Cf}]/gu, '');
const firstLine = (s: string) => {
  for (const line of s.split(/\r\n|\r|\n|\u2028|\u2029/)) {
    const t = clean(line).trim();
    if (t) return t.slice(0, 512);
  }
  return '';
};
const isTextField = (el: EventTarget | null) => el instanceof Element && (el.matches('input, textarea, select') || (el as HTMLElement).isContentEditable);
const active = (s: Sending) => ['waiting', 'asking', 'sending', 'paused'].includes(s.state);
const stopped = (s: Sending) => ['failed', 'declined', 'expired'].includes(s.state);

const store = {
  get: (key: string) => { try { return localStorage.getItem(key); } catch { return null; } },
  set: (key: string, value: string) => { try { localStorage.setItem(key, value); } catch { /* unavailable in this WebView */ } },
};
const THEME = 'device-share-theme', NOTIFY = 'device-share-notifications';

function size(n: number) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const step = n < 1 ? 0 : Math.min(units.length - 1, Math.floor(Math.log10(n) / 3));
  return new Intl.NumberFormat(undefined, {maximumSignificantDigits: 3}).format(n / 1000 ** step) + ' ' + units[step];
}
function eta(seconds: number) {
  const s = Math.max(1, Math.ceil(seconds));
  if (s < 60) return s + ' s';
  if (s < 3600) {
    const m = Math.floor(s / 60), r = s % 60;
    return r ? m + ' min ' + r + ' s' : m + ' min';
  }
  const h = Math.floor(s / 3600), m = Math.round((s % 3600) / 60);
  return m ? h + ' h ' + m + ' min' : h + ' h';
}
type RateSample = {firstAt: number, firstSent: number, at: number, sent: number, progressAt: number, bps: number};
function updateRates(samples: Map<string, RateSample>, sending: Sending[], now: number): Record<string, string> {
  const seen = new Set<string>();
  const out: Record<string, string> = {};
  for (const s of sending) {
    if (s.state !== 'sending') continue;
    seen.add(s.id);
    const prev = samples.get(s.id);
    if (!prev || s.sent < prev.sent) {
      samples.set(s.id, {firstAt: now, firstSent: s.sent, at: now, sent: s.sent, progressAt: now, bps: 0});
      continue;
    }
    if (s.sent > prev.sent) {
      prev.progressAt = now;
      const totalDt = now - prev.firstAt;
      if (totalDt >= 1000) {
        const dt = now - prev.at;
        if (prev.bps === 0) {
          prev.bps = (s.sent - prev.firstSent) / (totalDt / 1000);
          prev.at = now;
          prev.sent = s.sent;
        } else if (dt >= 200) {
          const inst = (s.sent - prev.sent) / (dt / 1000);
          prev.bps = prev.bps * 0.65 + inst * 0.35;
          prev.at = now;
          prev.sent = s.sent;
        }
      } else {
        prev.at = now;
        prev.sent = s.sent;
      }
    }
    if (prev.bps > 0 && now - prev.firstAt >= 1000 && now - prev.progressAt <= 3000) {
      const speed = size(prev.bps) + '/s', remaining = s.bytes - s.sent;
      out[s.id] = remaining > 0 ? speed + ', ' + eta(remaining / prev.bps) : speed;
    }
  }
  for (const id of samples.keys()) if (!seen.has(id)) samples.delete(id);
  return out;
}
const sameRates = (a: Record<string, string>, b: Record<string, string>) => {
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every(k => a[k] === b[k]);
};
function when(stamp: string) {
  const at = new Date(stamp), minutes = Math.floor((Date.now() - at.getTime()) / 60_000);
  if (minutes < 1) return 'now';
  if (minutes < 60) return minutes + ' min ago';
  if (at.toDateString() === new Date().toDateString()) return at.toLocaleTimeString([], {hour: 'numeric', minute: '2-digit'});
  return at.toLocaleDateString([], {day: 'numeric', month: 'short'});
}
function sendProblem(s: Sending) {
  if (s.state === 'declined') return 'Declined';
  if (s.state === 'expired') return 'Took too long';
  const e = s.error || '';
  if (e === 'no answer') return 'No answer';
  if (/^source|snapshotted|no such file|cannot find/.test(e)) return 'The file changed';
  if (/dial|connect|timeout|unreachable|deadline/i.test(e)) return 'Can’t reach it';
  return 'Didn’t send';
}
const pairProblem = (reason = '') => ({
  'not reachable': 'Can’t reach it. Is MeDrop open there?',
  'a different device answered': 'A different device answered',
  'busy, try again': 'It’s busy. Try again in a moment',
  'needs a newer version': 'Update MeDrop on that device first',
}[reason] || 'Didn’t connect');
function problem(e: unknown) {
  const text = errorText(e);
  if (/unsupported source|not a regular file|invalid filename|no regular files/.test(text)) return 'Some of that can’t be sent';
  if (/not a pairing code|invalid address/.test(text)) return 'That code isn’t from MeDrop';
  if (/receiving is off/.test(text)) return 'Turn on receiving first';
  if (/finish the current request/.test(text)) return 'Finish the other request first';
  if (/moved or deleted/.test(text)) return 'That file was moved or deleted';
  if (/did not confirm this send/.test(text)) return 'Check before sending that again';
  return 'That didn’t work. Try again';
}

const paths: Record<string, ReactNode> = {
  computer: <><rect x="4" y="5" width="16" height="11" rx="1.5"/><path d="M2 19h20"/></>,
  phone: <><rect x="7" y="3" width="10" height="18" rx="2"/><path d="M11 18h2"/></>,
  file: <><path d="M7 3h7l4 4v14H7z"/><path d="M14 3v4h4"/></>,
  folder: <path d="M3 7.5A1.5 1.5 0 0 1 4.5 6H9l2 2.5h8.5A1.5 1.5 0 0 1 21 10v7.5a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z"/>,
  text: <path d="M5 6h14M5 12h14M5 18h8"/>,
  link: <path d="M10 14a4 4 0 0 0 6 .5l3-3a4 4 0 0 0-5.7-5.7L12 7M14 10a4 4 0 0 0-6-.5l-3 3a4 4 0 0 0 5.7 5.7L12 17"/>,
  settings: <><path d="M4 8h9M17 8h3M4 16h3M11 16h9"/><circle cx="15" cy="8" r="2"/><circle cx="9" cy="16" r="2"/></>,
  plus: <path d="M12 5v14M5 12h14"/>,
  close: <path d="m7 7 10 10M17 7 7 17"/>,
  check: <path d="m6 12.5 4 4 8-9"/>,
};
function Icon({name, size = 18}: {name: string, size?: number}) {
  return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">{paths[name]}</svg>;
}
// The ring closes only when the other device has checked and kept everything.
function Avatar({icon, badge, name, progress, size = 48}: {icon?: string, badge?: string, name: string, progress?: number, size?: number}) {
  const r = size / 2 - 1.5, around = 2 * Math.PI * r;
  return <span className="avatar" style={{width: size, height: size}} data-done={progress === 1 || undefined}>
    {progress === 1 ? <Icon name="check" size={size / 2}/> : icon ? <Icon name={icon} size={size / 2}/> : <span style={{fontSize: size * .4}}>{[...clean(name).trim()][0]?.toUpperCase() || '?'}</span>}
    {badge && <span className="badge"><Icon name={badge} size={12}/></span>}
    {progress !== undefined && <svg className="ring" width={size} height={size} aria-hidden="true">
      <circle cx={size / 2} cy={size / 2} r={r} strokeDasharray={around} strokeDashoffset={around * (1 - progress)}/>
    </svg>}
  </span>;
}
const personIcon = (p: {mine?: boolean, device?: string}) => p.mine ? p.device === 'phone' ? 'phone' : 'computer' : undefined;

function Sheet({title, onClose, error, pin, children}: {title: string, onClose?: () => void, error?: string, pin?: string, children: ReactNode}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const dialog = ref.current!;
    dialog.showModal();
    dialog.focus(); // no button is one stray Enter away
    return () => { dialog.close(); if (opener?.isConnected) opener.focus(); };
  }, []);
  return <dialog ref={ref} tabIndex={-1} aria-label={title} data-pin={pin} onCancel={e => { e.preventDefault(); onClose?.(); }} onClick={e => { if (e.target === e.currentTarget) onClose?.(); }}>
    <div className="sheet">
      <div className="sheet-head"><h1><bdi>{title}</bdi></h1>{onClose && <button className="icon" aria-label="Close" onClick={onClose}><Icon name="close"/></button>}</div>
      {children}
      {error && <p role="alert" className="error">{error}</p>}
    </div>
  </dialog>;
}
function Switch({label, on, disabled, onChange}: {label: string, on: boolean, disabled?: boolean, onChange: (on: boolean) => void}) {
  return <label className="row"><span>{label}</span><input type="checkbox" role="switch" checked={on} disabled={disabled} onChange={e => onChange(e.target.checked)}/></label>;
}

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
    <img src="/mark.svg" width="64" height="64" alt=""/>
    {down === 'old' ? <><p>MeDrop was updated</p><button className="primary" onClick={() => run(() => api().RestartEngine())}>Finish updating</button></>
      : down ? <><p>MeDrop stopped</p><button className="primary" onClick={() => run(() => api().StartEngine())}>Start again</button></> : null}
    {error && <p role="alert" className="error">{error}</p>}
  </main>;
  if (!home.listening.asked && !home.listening.fixed) return <main className="home blank" style={dropTarget}>
    <img src="/mark.svg" width="64" height="64" alt=""/>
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
      <img src="/mark.svg" width="24" height="24" alt=""/><strong><bdi>{clean(home.self.name)}</bdi></strong>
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
        {!people.length && !nearby.length && <div className="nobody"><svg viewBox="0 0 240 240" aria-hidden="true"><circle cx="120" cy="120" r="48"/><circle cx="120" cy="120" r="80"/><circle cx="120" cy="120" r="112"/></svg><img src="/mark.svg" width="48" height="48" alt=""/><p>Open MeDrop on your other device</p></div>}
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
