import {useEffect, useEffectEvent, useRef, useState, type CSSProperties} from 'react';
import {createRoot} from 'react-dom/client';
import './home.css';
import {DevicePage} from './device';
import {NativePairCamera} from './native-pair-camera';
import {PairCamera} from './pair-camera';
import {DeviceFigure, deviceForm, useThumbnail} from './picture';
import {SettingsPage, type SettingsSection} from './settings';
import {SyncAskSheet} from './sync';
import {Avatar, Icon, Mark, NOTIFY, Sheet, active, api, baseName, clean, count, deviceIcon, dropTarget, errorText, eta, firstLine, isTextField, pairProblem, personLabel, problem, sameRates, sendProblem, size, stopped, store, updateRates, wails, when, type Ask, type HomeView, type Pairing, type Person, type RateSample, type Received, type Sending, type Tailnet} from './ui';

const MAX_CHIPS = 6;
const UNDO_MS = 6000;
const INSTALL_SH = 'curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh';
const INSTALL_PS1 = 'irm https://moneytosms.github.io/MeDrop/install.ps1 | iex';
const WEBSITE = 'moneytosms.github.io/MeDrop';

type InstallKind = 'phone' | 'unix' | 'windows';
const INSTALL_KINDS: [InstallKind, string][] = [['phone', 'Android'], ['unix', 'Mac or Linux'], ['windows', 'Windows']];

function installKind(t: Tailnet): InstallKind {
  if (deviceForm(t.device, t.os) !== 'laptop') return 'phone';
  return (t.os || '').toLowerCase().includes('win') ? 'windows' : 'unix';
}

// The one thing to do on the other device to get MeDrop there.
function InstallSteps({kind, onError}: {kind: InstallKind, onError: (e: unknown) => void}) {
  const [copied, setCopied] = useState(false);
  const value = kind === 'phone' ? WEBSITE : kind === 'windows' ? INSTALL_PS1 : INSTALL_SH;
  useEffect(() => { setCopied(false); }, [kind]);
  const copy = async () => {
    try {
      await api().CopyText(value);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch (e) { onError(e); }
  };
  return <div className="install-box">
    <p>{{phone: 'Open this in its browser', unix: 'Paste this into Terminal', windows: 'Paste this into PowerShell'}[kind]}</p>
    <p className="install-cmd">{value}</p>
    <button className="primary" onClick={() => void copy()}>{copied ? 'Copied' : 'Copy'}</button>
  </div>;
}

type CardStatus = {text: string, tone?: 'live' | 'bad' | 'muted', progress?: number, done?: boolean};

function deviceStatus(p: Person, sending: Sending[], sent: boolean, samples: Map<string, RateSample>): CardStatus {
  const jobs = sending.filter(s => s.fingerprint === p.fingerprint), now = jobs.filter(active);
  if (now.length) {
    const total = now.reduce((n, s) => n + s.bytes, 0), done = now.reduce((n, s) => n + s.sent, 0);
    const progress = total ? Math.min(done / total, .97) : 0;
    const sendingJob = now.find(s => s.state === 'sending');
    if (sendingJob) {
      const sample = samples.get(sendingJob.id);
      if (sample && sample.bps > 0 && sendingJob.bytes > sendingJob.sent) {
        return {text: 'Sending, ' + eta((sendingJob.bytes - sendingJob.sent) / sample.bps) + ' left', progress, tone: 'muted'};
      }
      return {text: done ? 'Sending, ' + Math.floor(progress * 100) + '%' : 'Sending', progress, tone: 'muted'};
    }
    if (now.some(s => s.state === 'asking')) return {text: 'Waiting for a yes', progress, tone: 'muted'};
    if (now.every(s => s.state === 'paused')) return {text: 'Paused', progress, tone: 'muted'};
    return {text: p.presence === 'away' ? 'Away, sends when back' : 'Waiting', progress, tone: 'muted'};
  }
  if (jobs[0] && stopped(jobs[0])) return {text: sendProblem(jobs[0]), tone: 'bad'};
  if (sent && jobs[0]?.state === 'done') {
    const skipped = Math.max(0, Math.floor(jobs[0].skipped || 0));
    return {text: skipped > 0 ? 'Sent, ' + skipped + ' skipped' : 'Sent', done: true, tone: 'live'};
  }
  if (p.presence === 'ready') return {text: 'Ready', tone: 'live'};
  if (p.presence === 'away') return {text: 'Away, sends when back', tone: 'muted'};
  return {text: '', tone: 'muted'};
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

function ReceivedRow({items, leaving, onDismiss, onError}: {
  items: Received[], leaving: boolean, onDismiss: (items: Received[]) => void, onError: (e: unknown) => void,
}) {
  const [copied, setCopied] = useState(false);
  const [preview, setPreview] = useState('');
  const item = items[0]!, isText = item.kind !== 'file';
  const thumb = useThumbnail(item.path, !isText);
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
  return <li className={`received${leaving ? ' leaving' : ''}`}>
    <button className="received-main" onClick={() => void act()} aria-label={(isText ? 'Copy ' : 'Show ') + title}>
      <span className="received-thumb" aria-hidden="true">
        {thumb ? <img src={thumb} alt=""/> : <Icon name={item.kind === 'url' ? 'link' : isText ? 'text' : 'file'} size={18}/>}
      </span>
      <span className="received-copy">
        <strong title={title}><bdi>{title}</bdi></strong>
        <small>{copied ? 'Copied' : <>{items.length > 1 && '+' + (items.length - 1) + ' · '}<bdi>{clean(item.sender)}</bdi>, {when(item.received)}</>}</small>
      </span>
    </button>
    <button className="received-dismiss" onClick={() => onDismiss(items)} aria-label={'Hide ' + title}><Icon name="close" size={14}/></button>
  </li>;
}

function FirstPairPanel({listening, run, onError}: {
  listening: HomeView['listening'], run: (f: () => Promise<unknown>) => void, onError: (e: unknown) => void,
}) {
  const {on, reachable, fixed} = listening, ready = (on || !!fixed) && reachable;
  const [qr, setQR] = useState('');
  const [qrError, setQRError] = useState('');
  const [kind, setKind] = useState<InstallKind>('phone');
  const [retryTick, setRetryTick] = useState(0);
  useEffect(() => {
    if (!ready) { setQR(''); setQRError(''); return; }
    let live = true;
    setQRError('');
    void api().PairingCode().then(c => { if (live) setQR(c.qr_png); }).catch(() => { if (live) setQRError('Couldn’t load the code'); });
    return () => { live = false; };
  }, [ready, retryTick]);
  return <section className="first-pair" aria-label="Connect your first device">
    <div className="first-card first-card-left">
      {ready ? qr ? <>
        <img className="qr" src={'data:image/png;base64,' + qr} alt="Code to scan with the other device"/>
        <p>Scan with MeDrop on your other device</p>
      </> : qrError ? <>
        <p className="error">{qrError}</p>
        <button onClick={() => setRetryTick(t => t + 1)}>Try again</button>
      </> : <>
        <div className="qr-empty" aria-hidden="true"><Mark size={40}/></div>
        <p>Scan with MeDrop on your other device</p>
      </>
      : (on || fixed) ? <p>Connect to Wi-Fi first</p>
      : <>
        <p>Others can’t find this device</p>
        <button className="primary" onClick={() => run(() => api().SetReceiving(true))}>Turn on receiving</button>
      </>}
    </div>
    <div className="first-card first-card-right">
      <h2>Get MeDrop on it</h2>
      <div className="segments" role="group" aria-label="Kind of device">
        {INSTALL_KINDS.map(([id, label]) => <button key={id} aria-pressed={kind === id} onClick={() => setKind(id)}>{label}</button>)}
      </div>
      <InstallSteps kind={kind} onError={onError}/>
    </div>
  </section>;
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
      <Avatar name={name} icon={deviceIcon(pairing.device)} size={64} progress={state === 'done' ? 1 : undefined}/>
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

function InstallSheet({target, onClose, onError}: {target: Tailnet, onClose: () => void, onError: (e: unknown) => void}) {
  return <Sheet title={'Get MeDrop on ' + clean(target.name)} onClose={onClose}>
    <InstallSteps kind={installKind(target)} onError={onError}/>
  </Sheet>;
}

function AddSheet({home, error, run, onInstall, onClose}: {
  home: HomeView, error?: string, run: (f: () => Promise<unknown>) => void, onInstall: (t: Tailnet) => void, onClose: () => void,
}) {
  const {on, reachable, fixed} = home.listening, ready = (on || !!fixed) && reachable;
  const [qr, setQR] = useState('');
  const [qrError, setQRError] = useState('');
  const [scan, setScan] = useState<'' | 'web' | 'native'>('');
  const tailnet = home.tailnet || [];
  useEffect(() => {
    if (!ready) return;
    let live = true;
    setQRError('');
    void api().PairingCode().then(c => { if (live) setQR(c.qr_png); }).catch(() => { if (live) setQRError('Couldn’t load the code'); });
    return () => { live = false; };
  }, [ready]);
  const found = (card: string) => { setScan(''); run(() => api().PairWith('', '', card)); };
  return <Sheet title="Add a device" onClose={onClose} error={error || qrError}>
    {home.nearby.length > 0 && <div className="stack">{home.nearby.map(n => <button key={n.address} className="nearby-row" onClick={() => run(() => api().PairWith(n.name, n.address, ''))}><Icon name={deviceIcon(n.device)} size={18}/><span className="cut"><bdi>{clean(n.name)}</bdi></span><Icon name="plus" size={16}/></button>)}</div>}
    {scan ? scan === 'native' ? <NativePairCamera getAPI={api} onCard={found}/> : <PairCamera onCard={found} fallback="Scan from the other device instead"/>
      : ready ? <div className="center">{qr && <img className="qr" src={'data:image/png;base64,' + qr} alt="Code to scan with the other device"/>}<p>Scan with MeDrop on the other device</p></div>
      : (on || fixed) ? <p className="center">Connect to Wi-Fi first</p>
      : <div className="center"><p>Others can’t find this device</p><button className="primary" onClick={() => run(() => api().SetReceiving(true))}>Turn on receiving</button></div>}
    <button onClick={() => { if (scan) setScan(''); else void api().NativePairingCameraAvailable().catch(() => false).then(yes => setScan(yes ? 'native' : 'web')); }}>{scan ? 'Show my code' : 'Scan its code'}</button>
    {tailnet.length > 0 && <section aria-label="On your Tailscale">
      <h2>On your Tailscale</h2>
      <div className="tailnet-list">
        {tailnet.map(t => <button key={t.name} className="tailnet-row" data-offline={!t.online || undefined} onClick={() => onInstall(t)}>
          <span className="cut"><bdi>{clean(t.name)}</bdi></span>
          <small>{t.online ? 'Needs MeDrop' : 'Offline'}</small>
        </button>)}
      </div>
    </section>}
  </Sheet>;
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
  for (const ask of now.sync_asks || []) if (!before.sync_asks?.some(a => a.id === ask.id)) await say('sync:' + ask.id, clean(ask.label || ask.peer) + ' wants to sync a folder');
  if (now.pairing?.incoming && now.pairing.state === 'compare' && before.pairing?.state !== 'compare') await say('pairing:' + now.pairing.id, clean(now.pairing.name) + ' wants to connect');
}

function Home() {
  const [home, setHome] = useState<HomeView>();
  const [down, setDown] = useState('');
  const [error, setError] = useState('');
  const [held, setHeld] = useState<string[]>([]);
  const [heldText, setHeldText] = useState('');
  const [heldSent, setHeldSent] = useState<string[]>([]);
  const [dragging, setDragging] = useState(false);
  const [view, setView] = useState(''); // '', 'add', 'settings', or a device's fingerprint
  const [settingsSection, setSettingsSection] = useState<SettingsSection | undefined>(undefined);
  const [installTarget, setInstallTarget] = useState<Tailnet | null>(null);
  const [laterAsks, setLaterAsks] = useState<string[]>([]); // closed without an answer; still listed in Settings
  const [editingSelf, setEditingSelf] = useState(false);
  const [selfDraft, setSelfDraft] = useState('');
  const [leavingKeys, setLeavingKeys] = useState<Set<string>>(() => new Set());
  const [undoItems, setUndoItems] = useState<{transfer_key: string, digest: string}[] | null>(null);
  const undoTimer = useRef<number | undefined>(undefined);
  const pendingHide = useRef(new Set<number>());
  const dragDepth = useRef(0);
  const [sent, setSent] = useState<Record<string, number>>({});
  const [, setRates] = useState<Record<string, string>>({});
  const rateSamples = useRef(new Map<string, RateSample>());
  const last = useRef<HomeView>(undefined);
  const lastOpener = useRef<HTMLElement | null>(null);
  const lastOpenerKey = useRef('');
  const restoreFocus = useRef(false);
  const selfInputRef = useRef<HTMLInputElement>(null);

  const arrived = useEffectEvent((next: HomeView) => {
    const before = last.current;
    last.current = next;
    setHome(next);
    setDown('');
    const nextRates = updateRates(rateSamples.current, next.sending, Date.now());
    setRates(old => sameRates(old, nextRates) ? old : nextRates);
    if (next.pairing && view === 'add') setView('');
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
  useEffect(() => {
    if (editingSelf) {
      selfInputRef.current?.focus();
      selfInputRef.current?.select();
    }
  }, [editingSelf]);
  useEffect(() => () => {
    if (undoTimer.current !== undefined) clearTimeout(undoTimer.current);
    for (const id of pendingHide.current) clearTimeout(id);
    pendingHide.current.clear();
  }, []);
  const pairingID = home?.pairing?.id, incomingID = home?.incoming[0]?.id;
  useEffect(() => { setError(''); }, [view, pairingID, incomingID, installTarget]);

  const run = (f: () => Promise<unknown>) => { setError(''); f().catch(e => setError(problem(e))); };
  const clearHeld = () => { setHeld([]); setHeldText(''); setHeldSent([]); };
  const hasHeld = held.length > 0 || heldText !== '';
  const open = (next: string, section?: SettingsSection) => {
    setError('');
    if (next && !view) {
      lastOpenerKey.current = next;
      lastOpener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    }
    if (!next && view) restoreFocus.current = true;
    setSettingsSection(section);
    setView(next);
  };
  useEffect(() => {
    if (view || !restoreFocus.current) return;
    restoreFocus.current = false;
    const key = lastOpenerKey.current;
    lastOpenerKey.current = '';
    const prev = lastOpener.current;
    lastOpener.current = null;
    requestAnimationFrame(() => {
      if (prev?.isConnected) { prev.focus(); return; }
      const target = key === 'add' ? document.querySelector<HTMLElement>('.add-btn')
        : key === 'settings' ? document.querySelector<HTMLElement>('button[aria-label="Settings"]')
        : key ? document.querySelector<HTMLElement>(`.tile[data-pin="${key}"]`)
        : null;
      target?.focus();
    });
  }, [view]);
  const close = () => open('');
  const send = (p: Person, files: string[], text = '', keepHeld = false) => run(async () => {
    if (keepHeld) setHeldSent(old => [...old, p.fingerprint]);
    try { await api().Send(p.name, p.fingerprint, files, text); }
    catch (e) { setHeldSent(old => old.filter(pin => pin !== p.fingerprint)); throw e; }
  });
  const hold = (files: string[]) => {
    setHeldText('');
    setHeld([...new Set([...(heldSent.length ? [] : held), ...files])]);
    setHeldSent([]);
  };
  const holdText = (text: string) => {
    setHeld([]);
    setHeldText(text);
    setHeldSent([]);
  };
  const handed = useEffectEvent((files: string[] | null) => {
    if (!files?.length) return;
    hold(files);
    setView(old => old === 'add' || old === 'settings' ? '' : old);
  });
  const dropped = useEffectEvent((x: number, y: number, files: string[]) => {
    dragDepth.current = 0;
    setDragging(false);
    const pin = document.elementFromPoint(x, y)?.closest<HTMLElement>('[data-pin]')?.dataset.pin;
    const person = home?.people.find(p => p.fingerprint === pin);
    if (person) send(person, files); else hold(files);
  });
  useEffect(() => {
    void api().InitialShareSelection().then(files => handed(files)).catch(() => {});
    wails()?.OnFileDrop?.((x, y, files) => dropped(x, y, files), true);
    const off = wails()?.EventsOn?.('share-selection', files => handed(files));
    return () => { off?.(); wails()?.OnFileDropOff?.(); };
  }, []);

  // Drag-over visual highlight for the whole window while files are dragged in.
  useEffect(() => {
    const hasFiles = (e: DragEvent) => !!e.dataTransfer?.types && [...e.dataTransfer.types].includes('Files');
    const onEnter = (e: DragEvent) => { if (!hasFiles(e)) return; dragDepth.current++; setDragging(true); };
    const onOver = (e: DragEvent) => { if (hasFiles(e)) e.preventDefault(); };
    const onLeave = (e: DragEvent) => { if (!hasFiles(e)) return; dragDepth.current = Math.max(0, dragDepth.current - 1); if (dragDepth.current === 0) setDragging(false); };
    const onDrop = () => { dragDepth.current = 0; setDragging(false); };
    window.addEventListener('dragenter', onEnter);
    window.addEventListener('dragover', onOver);
    window.addEventListener('dragleave', onLeave);
    window.addEventListener('drop', onDrop);
    return () => {
      window.removeEventListener('dragenter', onEnter);
      window.removeEventListener('dragover', onOver);
      window.removeEventListener('dragleave', onLeave);
      window.removeEventListener('drop', onDrop);
    };
  }, []);

  // Home keyboard shortcuts: Escape clears held items, Ctrl/Cmd+O picks files, Ctrl/Cmd+V holds clipboard text.
  const onHomeKey = useEffectEvent((e: KeyboardEvent) => {
    if (view || installTarget || editingSelf || e.defaultPrevented || document.querySelector('dialog[open]')) return;
    if (isTextField(e.target) || isTextField(document.activeElement)) return;
    if (e.key === 'Escape' && hasHeld) {
      e.preventDefault();
      clearHeld();
      return;
    }
    if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'o') {
      e.preventDefault();
      run(async () => {
        const picked = await api().ChooseFiles();
        if (picked?.length) hold(picked);
      });
    }
  });
  const onHomePaste = useEffectEvent((e: ClipboardEvent) => {
    if (view || installTarget || editingSelf || e.defaultPrevented || document.querySelector('dialog[open]')) return;
    if (isTextField(e.target) || isTextField(document.activeElement)) return;
    const text = e.clipboardData?.getData('text/plain') || '';
    if (text.trim()) {
      e.preventDefault();
      holdText(text);
      return;
    }
    if (api().PasteClipboard) {
      e.preventDefault();
      void api().PasteClipboard!().then(raw => { if (raw && raw.trim()) holdText(raw); }).catch(() => {});
    }
  });
  useEffect(() => {
    window.addEventListener('keydown', onHomeKey);
    window.addEventListener('paste', onHomePaste);
    return () => {
      window.removeEventListener('keydown', onHomeKey);
      window.removeEventListener('paste', onHomePaste);
    };
  }, []);

  const showUndo = (keys: {transfer_key: string, digest: string}[]) => {
    if (!keys.length) return;
    if (undoTimer.current !== undefined) clearTimeout(undoTimer.current);
    setUndoItems(keys);
    undoTimer.current = window.setTimeout(() => {
      undoTimer.current = undefined;
      setUndoItems(null);
    }, UNDO_MS);
  };
  const undoReceived = () => {
    if (!undoItems?.length) return;
    const keys = undoItems;
    for (const id of pendingHide.current) clearTimeout(id);
    pendingHide.current.clear();
    setLeavingKeys(new Set());
    if (undoTimer.current !== undefined) { clearTimeout(undoTimer.current); undoTimer.current = undefined; }
    setUndoItems(null);
    if (api().RestoreReceived) run(() => api().RestoreReceived!(keys));
  };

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
  const tailnet = home.tailnet || [];
  const onlineTailnet = tailnet.filter(t => t.online);
  const selfName = clean(home.self.name);
  const startEditSelf = () => { setSelfDraft(selfName); setEditingSelf(true); };
  const saveSelfName = () => {
    if (!editingSelf) return;
    const next = selfDraft.trim();
    setEditingSelf(false);
    if (next === selfName) return;
    run(() => api().SetMyName(next));
  };
  const cancelSelfName = () => { setSelfDraft(selfName); setEditingSelf(false); };

  const dismissRow = (rowKey: string, items: Received[]) => {
    const keys = items.map(i => ({transfer_key: i.transfer_key, digest: i.digest || ''}));
    setLeavingKeys(old => new Set([...old, rowKey]));
    showUndo(keys.filter(k => k.digest));
    const timer = window.setTimeout(() => {
      pendingHide.current.delete(timer);
      run(async () => {
        await api().DismissReceived(keys);
        setLeavingKeys(old => { const next = new Set(old); next.delete(rowKey); return next; });
      });
    }, 120);
    pendingHide.current.add(timer);
  };
  const clearAllReceived = (groups: [string, Received[]][]) => {
    const keys = groups.flatMap(([, items]) => items.map(i => ({transfer_key: i.transfer_key, digest: i.digest || ''})));
    setLeavingKeys(new Set(groups.map(([k]) => k)));
    showUndo(keys.filter(k => k.digest));
    const timer = window.setTimeout(() => {
      pendingHide.current.delete(timer);
      run(async () => {
        await api().ClearReceived();
        setLeavingKeys(new Set());
      });
    }, 120);
    pendingHide.current.add(timer);
  };

  const activeRates: Record<string, string> = {};
  for (const [id, sample] of rateSamples.current) {
    const job = sending.find(s => s.id === id);
    if (job && job.state === 'sending' && sample.bps > 0) {
      const remaining = job.bytes - job.sent;
      activeRates[id] = remaining > 0 ? size(sample.bps) + '/s, ' + eta(remaining / sample.bps) : size(sample.bps) + '/s';
    }
  }

  const person = people.find(p => p.fingerprint === view);
  const groups = transfers(received);

  const mineCount = people.filter(p => p.mine).length;
  const biggestGroup = Math.max(mineCount, people.length - mineCount);
  const group = (title: string, list: Person[]) => list.length > 0 && <section aria-label={title}>
    <h2>{title}</h2>
    <div className="tiles" style={{'--n': biggestGroup} as CSSProperties}>{list.map(p => {
      const label = personLabel(p);
      const st = deviceStatus(p, sending, p.fingerprint in sent, rateSamples.current);
      return <button className="tile" key={p.fingerprint} data-pin={p.fingerprint} data-away={p.presence === 'away' || undefined} data-done={st.done || undefined} style={dropTarget} onClick={() => {
        if (hasHeld) {
          if (!heldSent.includes(p.fingerprint)) send(p, held, heldText, true);
          return;
        }
        open(p.fingerprint);
      }}>
        <div className="tile-stage">
          <DeviceFigure name={label} device={p.device} os={p.os} pin={p.fingerprint} version={p.picture} size="card"/>
        </div>
        <div className="tile-meta">
          <strong><bdi>{label}</bdi></strong>
          <span className={`tile-status${st.tone === 'bad' ? ' error' : ''}`}>
            {st.tone === 'live' && <span className="live-dot" aria-hidden="true"/>}
            {st.text}
          </span>
        </div>
        {st.progress !== undefined && <span className="tile-bar" aria-hidden="true"><span className="tile-bar-fill" style={{width: `${Math.max(2, Math.round(st.progress * 100))}%`}}/></span>}
      </button>;
    })}</div>
  </section>;

  const chipItems: ({kind: 'nearby', item: typeof nearby[number]} | {kind: 'tailnet', item: Tailnet})[] = [
    ...nearby.map(item => ({kind: 'nearby' as const, item})),
    ...onlineTailnet.map(item => ({kind: 'tailnet' as const, item})),
  ];
  const shownChips = chipItems.slice(0, MAX_CHIPS);
  const extraChips = chipItems.length - shownChips.length;
  const chipTitle = tailnet.length > 0 ? 'Nearby and on Tailscale' : 'Nearby';

  const syncAsk = home.sync_asks?.find(a => !laterAsks.includes(a.id));
  const overlay = <>
    {installTarget && <InstallSheet target={installTarget} onClose={() => setInstallTarget(null)} onError={e => setError(problem(e))}/>}
    {pairing ? <PairingSheet key={pairing.id} pairing={pairing} error={error} run={run}/>
      : incoming[0] ? <AskSheet key={incoming[0].id} ask={incoming[0]} error={error} run={run}/>
      : syncAsk && !installTarget && view !== 'add' && <SyncAskSheet key={syncAsk.id} ask={syncAsk} run={run} onClose={() => setLaterAsks(old => [...old, syncAsk.id])}/>}
  </>;

  if (person) {
    const st = deviceStatus(person, sending, person.fingerprint in sent, rateSamples.current);
    return <div className="home" data-dragging={dragging || undefined} style={dropTarget}>
      <DevicePage
        person={person}
        sending={sending}
        rates={activeRates}
        statusText={st.text}
        statusTone={st.tone}
        error={error}
        onClearError={() => setError('')}
        run={run}
        send={send}
        onBack={close}
      />
      {overlay}
    </div>;
  }

  if (view === 'settings') {
    return <div className="home" style={dropTarget}>
      <SettingsPage
        home={home}
        section={settingsSection}
        error={error}
        run={run}
        onBack={close}
        onNotificationsChange={enabled => { void api().SetRequestNotifications?.(enabled); }}
      />
      {overlay}
    </div>;
  }

  const firstPair = <FirstPairPanel listening={listening} run={run} onError={e => setError(problem(e))}/>;
  return <div className="home" data-dragging={dragging || undefined} style={dropTarget}>
    <header className="home-header">
      <Mark size={32}/>
      <div className="self-title">
        {editingSelf ? <input
          ref={selfInputRef}
          className="inline-rename"
          aria-label="This device name"
          value={selfDraft}
          onChange={e => setSelfDraft(e.target.value)}
          onBlur={saveSelfName}
          onKeyDown={e => {
            if (e.key === 'Enter') { e.preventDefault(); saveSelfName(); }
            else if (e.key === 'Escape') { e.preventDefault(); cancelSelfName(); }
          }}
        /> : <>
          <button className="self-name" onClick={startEditSelf} title="Rename this device"><bdi>{selfName}</bdi></button>
          <button className="icon self-pencil" aria-label="Rename this device" onClick={startEditSelf}><Icon name="pencil" size={14}/></button>
        </>}
      </div>
      {!listening.on && !listening.fixed ? <button className="link recv-off" onClick={() => run(() => api().SetReceiving(true))}>Receiving is off</button> : !listening.reachable && <small className="recv-off">No network</small>}
      <span className="space"/>
      <button className="add-btn" onClick={() => open('add')}><Icon name="plus" size={16}/>Add device</button>
      <button className="icon-box" aria-label="Settings" onClick={() => open('settings')}><Icon name="settings" size={18}/></button>
    </header>
    <div className="columns">
      <main>
        {hasHeld && <div className="held" role="status">
          <Icon name={heldText ? 'text' : 'file'}/>
          <span className="cut">
            <strong>{heldText ? <bdi>{firstLine(heldText) || 'Text'}</bdi> : held.length > 1 ? count(held.length, 'item') : <bdi>{clean(baseName(held[0]!))}</bdi>}</strong>
            <small>Choose who gets it</small>
          </span>
          {heldSent.length ? <button onClick={clearHeld}>Done</button> : <button className="icon" aria-label="Don’t send" onClick={clearHeld}><Icon name="close"/></button>}
        </div>}
        {group('My devices', people.filter(p => p.mine))}
        {group('People', people.filter(p => !p.mine))}
        {!people.length && !nearby.length && firstPair}
        {chipItems.length > 0 && <section className="chips-section" aria-label={chipTitle}>
          <h2>{chipTitle}</h2>
          <div className="chips">
            {shownChips.map(entry => entry.kind === 'nearby'
              ? <button className="chip" key={'n:' + entry.item.address} onClick={() => run(() => api().PairWith(entry.item.name, entry.item.address, ''))}><Icon name={deviceIcon(entry.item.device)} size={16}/><span className="cut"><bdi>{clean(entry.item.name)}</bdi></span><Icon name="plus" size={14}/></button>
              : <button className="chip chip-dim" key={'t:' + entry.item.name} onClick={() => setInstallTarget(entry.item)}><span className="cut"><bdi>{clean(entry.item.name)}</bdi> · needs MeDrop</span></button>)}
            {extraChips > 0 && <button className="chip chip-more" onClick={() => open('add')}>+{extraChips}</button>}
          </div>
        </section>}
        {!people.length && nearby.length > 0 && firstPair}
        {people.length > 0 && !sending.length && !hasHeld && <p className="hint">Drop files on a device</p>}
        {error && !view && !installTarget && <div className="error-bar" role="alert"><p className="error">{error}</p><button className="quiet" onClick={() => setError('')}>Dismiss</button></div>}
      </main>
      {(groups.length > 0 || undoItems) && <aside className="received-col" aria-label="Received">
        <div className="received-head">
          <h2>Received</h2>
          {undoItems ? <button className="clear-btn" onClick={undoReceived}>Undo</button>
            : <button className="clear-btn" onClick={() => clearAllReceived(groups)}>Clear</button>}
        </div>
        {groups.length > 0 && <ul className="received-list">{groups.map(([key, items]) => <ReceivedRow key={key} items={items} leaving={leavingKeys.has(key)} onDismiss={rows => dismissRow(key, rows)} onError={e => setError(problem(e))}/>)}</ul>}
      </aside>}
    </div>
    {view === 'add' && <AddSheet home={home} error={error} run={run} onInstall={t => { setView(''); setInstallTarget(t); }} onClose={close}/>}
    {overlay}
  </div>;
}

createRoot(document.getElementById('app')!).render(<Home/>);
