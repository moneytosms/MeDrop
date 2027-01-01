// The home screen: follows the engine and says what stands on the desk. How it looks and moves is in desk/.
import {useEffect, useEffectEvent, useRef, useState} from 'react';
import {createRoot} from 'react-dom/client';
import './home.css';
import {AddSheet, PairingSheet, canPair, useCode, usePairingCode} from './desk/add';
import type {FrontThing} from './desk/front';
import {Scene, type SceneHandle} from './desk/scene';
import type {Stand, Status} from './desk/stander';
import {ThingFigure, heldLook, lookTitle, useWords, type Look} from './desk/thing';
import {Top, seenBy} from './desk/top';
import {DevicePage, TextSheet} from './device';
import {Welcome} from './welcome';
import {deviceForm} from './picture';
import {SettingsPage} from './settings';
import {SyncAskSheet} from './sync';
import {Icon, MENUBAR, NOTIFY, Sheet, UPDATES, active, api, clean, count, dropTarget, errorText, eta, isTextField, offerToGuest, personLabel, problem, sameRates, sendProblem, sendReason, size, stopped, store, updateRates, wails, when, type Ask, type HomeView, type Nearby, type Person, type RateSample, type Received, type Sending} from './ui';
import {UpdateToast} from './update';

const UNDO_MS = 6000;
const SENT_MS = 4000;
const DAY_MS = 24 * 60 * 60 * 1000;

// A send to a LocalSend device carries the name it had, not the id it has in the list of devices.
const jobsFor = (n: Nearby, sending: Sending[], people: Person[]) => sending.filter(s => s.peer === n.name && !people.some(p => p.fingerprint === s.fingerprint));

// What its transfers say about a device, or nothing when they say nothing.
function sendStatus(jobs: Sending[], away: boolean, sent: boolean, samples: Map<string, RateSample>): Status | undefined {
  const now = jobs.filter(active);
  if (now.length) {
    const total = now.reduce((n, s) => n + s.bytes, 0), done = now.reduce((n, s) => n + s.sent, 0);
    const progress = total ? Math.min(done / total, .97) : 0;
    const going = now.filter(s => s.state === 'sending');
    if (going.length) {
      const what = now.length > 1 ? 'Sending ' + count(now.length, 'thing') : now[0]!.files > 1 ? 'Sending ' + count(now[0]!.files, 'file') : 'Sending';
      const known = going.map(s => samples.get(s.id)).filter(s => s && s.bps > 0), speed = known.reduce((n, s) => n + s!.bps, 0);
      if (speed && known.length === going.length && total > done) return {text: what + ', ' + eta((total - done) / speed) + ' left', progress};
      return {text: done ? what + ', ' + Math.floor(progress * 100) + '%' : what, progress};
    }
    if (now.some(s => s.state === 'asking')) return {text: 'Waiting for a yes', progress};
    if (now.every(s => s.state === 'paused')) return {text: 'Paused', progress};
    const reason = away ? '' : now.map(s => sendReason(s.error)).find(Boolean);
    return reason ? {text: reason, tone: 'bad', progress} : {text: away ? 'Away, sends when back' : 'Waiting', progress};
  }
  if (sent && jobs[0]?.state === 'done') {
    if (jobs[0].error === 'Already delivered') return {text: 'Already delivered', done: true, tone: 'live'};
    const skipped = Math.max(0, Math.floor(jobs[0].skipped || 0));
    return {text: skipped > 0 ? 'Sent, ' + skipped + ' skipped' : 'Sent', done: true, tone: 'live'};
  }
  return undefined;
}
function personStatus(p: Person, sending: Sending[], sent: boolean, samples: Map<string, RateSample>): Status {
  return sendStatus(sending.filter(s => s.fingerprint === p.fingerprint), p.presence === 'away', sent, samples)
    || (p.presence === 'ready' ? {text: p.via === 'internet' ? 'Ready, over the internet' : 'Ready', tone: 'live'}
      : {text: p.presence === 'away' ? 'Away, sends when back' : 'Looking for it'});
}

// One thing per transfer, however many files it had. A file deleted and resent
// lands at the same path with a new transfer key; keep only the newest entry.
function transfers(items: Received[]) {
  const groups = new Map<string, Received[]>(), seenPaths = new Set<string>();
  for (const item of items) {
    if (item.kind === 'file' && item.path) {
      if (seenPaths.has(item.path)) continue;
      seenPaths.add(item.path);
    }
    const key = item.kind === 'file' && item.transfer_key ? item.transfer_key.replace(/-\d+$/, '') : item.path + item.received;
    groups.set(key, [...groups.get(key) || [], item]);
  }
  return [...groups];
}

const keysOf = (items: Received[]) => items.map(i => ({transfer_key: i.transfer_key, digest: i.digest || ''}));

function Note({item, copied}: {item: Received, copied: boolean}) {
  return copied ? <>Copied</> : <>from <bdi>{clean(item.sender)}</bdi>, {when(item.received)}</>;
}

// Everything that arrived, newest first.
function ReceivedSheet({groups, words, undo, error, onOpen, onHide, onClear, onUndo, onClose}: {
  groups: [string, Received[]][], words: (path: string) => string, undo: boolean, error?: string,
  onOpen: (item: Received) => Promise<unknown>, onHide: (items: Received[]) => void, onClear: () => void, onUndo: () => void, onClose: () => void,
}) {
  const [copied, setCopied] = useState('');
  return <Sheet title="All received" className="wide" onClose={onClose} error={error}>
    {groups.length ? <ul className="received-list">{groups.map(([key, items]) => {
      const item = items[0]!, text = item.kind !== 'file';
      const look: Look = {kind: item.kind, name: item.name, path: item.path, text: words(item.path), files: items.length};
      const title = text ? lookTitle(look) : clean(item.name);
      return <li key={key} className="received">
        <button type="button" className="received-main bare" aria-label={(text ? 'Copy ' : 'Show ') + title} onClick={() => void onOpen(item).then(() => { if (text) { setCopied(key); setTimeout(() => setCopied(''), 1500); } })}>
          <ThingFigure look={look} height={50}/>
          <span className="received-copy"><strong className="cut" title={title}><bdi>{title}</bdi></strong>
            <small>{copied === key ? 'Copied' : <>{items.length > 1 && 'and ' + (items.length - 1) + ' more, '}from <bdi>{clean(item.sender)}</bdi>, {when(item.received)}</>}</small></span>
        </button>
        <button type="button" className="icon" aria-label={'Hide ' + title} onClick={() => onHide(items)}><Icon name="close" size={14}/></button>
      </li>;
    })}</ul> : <p className="hint">Nothing here. What people send you shows up here.</p>}
    <div className="received-foot">
      {undo ? <button type="button" onClick={onUndo}>Undo</button> : groups.length > 0 && <button type="button" onClick={onClear}>Clear</button>}
      <small>Hiding something here keeps the file.</small>
    </div>
  </Sheet>;
}

// Accept or Decline. Return and Escape work too, but not in the first moment, so nobody answers by accident.
function AskCard({ask, stranger, onAnswer}: {ask: Ask, stranger?: boolean, onAnswer: (accept: boolean) => Promise<unknown>}) {
  const [answered, setAnswered] = useState(false);
  const answeredRef = useRef(false), readyAt = useRef(0);
  const files = ask.files || 1;
  const answer = (accept: boolean) => {
    if (answeredRef.current) return;
    answeredRef.current = true;
    setAnswered(true);
    void onAnswer(accept).catch(() => { answeredRef.current = false; setAnswered(false); });
  };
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
  return <>
    {stranger && <ThingFigure look={askLook(ask)} height={92}/>}
    <p className="ask-words" role="status"><span>{stranger ? 'wants to send' : <><bdi>{clean(ask.peer)}</bdi> wants to send</>}</span><strong>{ask.kind !== 'file' ? 'A message' : files > 1 ? count(files, 'file') : <bdi>{clean(ask.name)}</bdi>}</strong><small>{size(ask.bytes || ask.size)}</small></p>
    <div className="pair">
      <button type="button" disabled={answered} onClick={() => answer(false)}>Decline</button>
      <button type="button" className="primary" disabled={answered} onClick={() => answer(true)}>Accept</button>
    </div>
  </>;
}
const askLook = (a: Ask): Look => ({kind: a.kind, name: a.name, text: a.kind !== 'file' ? 'A message for you' : undefined, files: a.files});

// A device that has just been connected is the same device that stood further back a moment ago.
function useStandIds(people: Person[], nearby: Nearby[]) {
  const ids = useRef(new Map<string, string>()), before = useRef<Nearby[]>([]);
  const nearId = (n: Nearby) => 'n:' + (n.id || n.address);
  for (const p of people) if (!ids.current.has(p.fingerprint)) {
    const was = before.current.find(n => clean(n.name) === clean(p.name) && !nearby.some(o => nearId(o) === nearId(n)));
    ids.current.set(p.fingerprint, was ? nearId(was) : p.fingerprint);
  }
  useEffect(() => { before.current = nearby; });
  return {person: (p: Person) => ids.current.get(p.fingerprint)!, near: nearId};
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
  const [view, setView] = useState(''); // '', 'add', 'guest', 'help', 'received', 'settings', a device's fingerprint, or 'app:' and an id
  const [laterAsks, setLaterAsks] = useState<string[]>([]); // closed without an answer; still listed in Settings
  const [editingSelf, setEditingSelf] = useState(false);
  const [appText, setAppText] = useState<string>();
  const [accepted, setAccepted] = useState('');
  const [copiedKey, setCopiedKey] = useState('');
  // Latched: the first answer saved already ends first run for the engine.
  const [welcome, setWelcome] = useState<'no' | 'open' | 'done'>('no');
  if (welcome === 'no' && home?.self.setup) setWelcome('open');
  const [undoItems, setUndoItems] = useState<{transfer_key: string, digest: string}[] | null>(null);
  const undoTimer = useRef<number | undefined>(undefined);
  const dragDepth = useRef(0);
  const scene = useRef<SceneHandle>(null);
  const [sent, setSent] = useState<Record<string, number>>({});
  const [rates, setRates] = useState<Record<string, string>>({});
  const rateSamples = useRef(new Map<string, RateSample>());
  const last = useRef<HomeView>(undefined);
  const lastOpener = useRef<HTMLElement | null>(null);
  const lastOpenerKey = useRef('');
  const restoreFocus = useRef(false);

  const arrived = useEffectEvent((next: HomeView) => {
    const before = last.current;
    // The engine only counts while it sends. What a paused or waiting send already got across still counts.
    next.sending = next.sending.map(s => s.sent || !active(s) ? s : {...s, sent: before?.sending.find(b => b.id === s.id)?.sent || 0});
    last.current = next;
    setHome(next);
    setDown(next.stale === false ? '' : 'old'); // an engine from before an update is still running
    const nextRates = updateRates(rateSamples.current, next.sending, Date.now());
    setRates(old => sameRates(old, nextRates) ? old : nextRates);
    if (next.pairing && (view === 'add' || view === 'help')) setView('');
    if (!before || before.revision === next.revision) return;
    void notifyNew(before, next);
    const done = next.sending.filter(s => s.state === 'done' && before.sending.find(b => b.id === s.id)?.state !== 'done');
    if (done.length) setSent(old => ({...old, ...Object.fromEntries(done.map(s => [s.fingerprint || s.peer, Date.now()]))}));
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
          else if (misses++ > 3) setDown('stopped'); // an engine that is still closing refuses a new one for a few seconds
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
    const wait = Math.max(0, Math.min(...times) + SENT_MS - Date.now());
    const timer = setTimeout(() => {
      const now = Date.now();
      setSent(old => Object.fromEntries(Object.entries(old).filter(([, at]) => now - at < SENT_MS)));
    }, wait);
    return () => clearTimeout(timer);
  }, [sent]);
  useEffect(() => () => clearTimeout(undoTimer.current), []);
  const pairingID = home?.pairing?.id, incomingID = home?.incoming[0]?.id;
  useEffect(() => { setError(''); }, [view, pairingID, incomingID]);

  const run = (f: () => Promise<unknown>) => { setError(''); f().catch(e => setError(problem(e))); };
  const clearHeld = () => { setHeld([]); setHeldText(''); setHeldSent([]); };
  const hasHeld = held.length > 0 || heldText !== '';
  const open = (next: string) => {
    setError('');
    if (next && !view) {
      lastOpenerKey.current = next;
      lastOpener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    }
    if (!next && view) restoreFocus.current = true;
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
      if (prev?.isConnected && prev !== document.body) { prev.focus({preventScroll: true}); return; }
      const target = key === 'add' ? '.add-btn' : key === 'settings' ? 'button[aria-label="Settings"]' : key.startsWith('app:') ? `[data-stand="${CSS.escape('n:' + key.slice(4))}"]` : `.dev-hit[data-pin="${CSS.escape(key)}"]`;
      document.querySelector<HTMLElement>(target)?.focus({preventScroll: true});
    });
  }, [view]);
  const close = () => open('');
  const everyone = home && !down ? home.people : [], near = home && !down ? home.nearby : [];
  const ids = useStandIds(everyone, near);
  // Gives files or text to whatever stands there. The thing flies while the engine is told.
  const give = (stand: Stand, paths: string[], text = '', from?: {x: number, y: number} | null, keepHeld = false) => run(async () => {
    const person = everyone.find(p => p.fingerprint === stand.pin), app = near.find(n => ids.near(n) === stand.id);
    if (stand.kind === 'new' && app) {
      if (text) holdText(text); else hold(paths);
      await api().PairWith(app.name, app.address, '');
      return;
    }
    if (stand.kind === 'guest' && !paths.length) { setError('Only files can go to a phone without MeDrop'); return; }
    if (from !== null) scene.current?.fly(heldLook(paths, text), stand.id, from);
    if (keepHeld) setHeldSent(old => [...old, stand.id]);
    try {
      if (person) await api().Send(person.name, person.fingerprint, paths, text);
      else if (app) await api().SendNearby(app.id || '', paths, text);
      else if (stand.kind === 'guest') await offerToGuest(home?.guest, paths);
    } catch (e) { setHeldSent(old => old.filter(id => id !== stand.id)); throw e; }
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
    setView(old => ['add', 'help', 'received', 'settings'].includes(old) ? '' : old);
  });
  const dropped = useEffectEvent((x: number, y: number, files: string[]) => {
    dragDepth.current = 0;
    scene.current?.leave();
    if (view === 'settings') { hold(files); setView(''); return; }
    const sheet = document.querySelector('dialog[open]');
    if (sheet?.getAttribute('data-pin') === 'guest') { run(() => offerToGuest(home?.guest, files)); return; }
    // Nothing goes to a device hidden behind a sheet.
    const stand = sheet ? undefined : scene.current?.at(x, y);
    if (stand) give(stand, files, '', {x, y}); else hold(files);
  });
  useEffect(() => {
    void api().InitialShareSelection().then(files => handed(files)).catch(() => {});
    wails()?.OnFileDrop?.((x, y, files) => dropped(x, y, files), true);
    const off = wails()?.EventsOn?.('share-selection', files => handed(files));
    return () => { off?.(); wails()?.OnFileDropOff?.(); };
  }, []);

  // While files are carried over the window, the scene follows the pointer.
  useEffect(() => {
    const hasFiles = (e: DragEvent) => !!e.dataTransfer?.types && [...e.dataTransfer.types].includes('Files');
    const onEnter = (e: DragEvent) => { if (hasFiles(e)) dragDepth.current++; };
    const onOver = (e: DragEvent) => { if (!hasFiles(e)) return; e.preventDefault(); if (!document.querySelector('dialog[open]')) scene.current?.over(e.clientX, e.clientY); };
    const onLeave = (e: DragEvent) => { if (!hasFiles(e)) return; dragDepth.current = Math.max(0, dragDepth.current - 1); if (dragDepth.current === 0) scene.current?.leave(); };
    const onDrop = () => { dragDepth.current = 0; scene.current?.leave(); };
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
    if (view || editingSelf || e.defaultPrevented || document.querySelector('dialog[open]')) return;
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
    if (view || editingSelf || e.defaultPrevented || document.querySelector('dialog[open]')) return;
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
    clearTimeout(undoTimer.current);
    setUndoItems(null);
    if (api().RestoreReceived) run(() => api().RestoreReceived!(undoItems));
  };
  const hideReceived = (items: Received[]) => { const keys = keysOf(items); showUndo(keys.filter(k => k.digest)); run(() => api().DismissReceived(keys)); };
  const clearReceived = () => { showUndo(keysOf(home!.received).filter(k => k.digest)); run(() => api().ClearReceived()); };
  const openReceived = async (item: Received) => {
    try {
      if (item.kind === 'file') await api().ShowReceived(item.path);
      else await api().CopyText(await api().InboxText(item.path));
    } catch (e) { setError(problem(e)); throw e; }
  };

  const sending = home?.sending || [], groups = transfers(home?.received || []);
  const words = useWords(groups.flatMap(([, items]) => items[0]!.kind !== 'file' ? [items[0]!.path] : []).slice(0, view === 'received' ? 50 : 6));
  const asked = !!home && (home.listening.asked || !!home.listening.fixed), up = !!home && !down;
  useEffect(() => { void api().SetMenuBar?.(store.get(MENUBAR) !== '0'); }, []);
  // Once a day while running, unless switched off in settings.
  const [update, setUpdate] = useState(''), updateChecked = useRef(0);
  useEffect(() => {
    const check = () => {
      if (!up || store.get(UPDATES) === '0' || Date.now() - updateChecked.current < DAY_MS) return;
      updateChecked.current = Date.now();
      void api().NewerVersion?.().then(setUpdate).catch(() => { updateChecked.current = 0; }); // offline: again within the hour
    };
    check();
    const timer = setInterval(check, 60 * 60 * 1000);
    return () => clearInterval(timer);
  }, [up, view]);
  const seen = home ? seenBy(home) : 'off', reachable = !!home && home.listening.reachable;
  const alone = up && asked && !home.people.length && !home.nearby.length && !home.guest;
  const myCode = usePairingCode(alone && canPair(home));
  const guestCode = useCode(() => api().QRCode(home!.guest!.url), !!home?.guest?.url, home?.guest?.url);

  // Who stands on the desk, from left to right: my devices, other people, a phone without MeDrop, and further back who could be added.
  const stands: Stand[] = [];
  const add = (s: Omit<Stand, 'label' | 'back'> & {label?: string, back?: boolean}) => stands.push({back: false, label: clean(s.name) + (s.status.text ? ', ' + s.status.text : ''), ...s});
  const self = (name: string, line: string, awake = 0, extra: Partial<Stand> = {}) => add({id: 'self', kind: 'self', name, form: deviceForm(home!.self.kind), awake, status: {text: line}, ...extra});
  if (down === 'old') self('MeDrop was updated', 'Finish the update to go on');
  else if (down) self('MeDrop stopped', 'Nothing can be sent or arrive');
  else if (up && !asked) self('Receive files here?', `People nearby will see “${clean(home.self.name)}”. You accept each time.`, 0, {pin: home.self.fingerprint, version: home.self.picture});
  else if (alone) {
    if (seen === 'off') self('Nothing can arrive', 'Receiving is off');
    else if (!reachable) self('Not on Wi-Fi', 'Nearby devices need Wi-Fi, a hotspot, or Tailscale');
    else self('Open MeDrop on your other device', 'Then scan this code with it, or wait until it shows up here', 1, {
      screen: myCode.png ? <img className="self-code" src={'data:image/png;base64,' + myCode.png} alt=""/> : <span className="self-code"/>,
    });
  } else if (up) {
    for (const p of [...home.people].sort((a, b) => Number(b.mine) - Number(a.mine))) add({
      id: ids.person(p), pin: p.fingerprint, version: p.picture, kind: 'person', name: personLabel(p), form: deviceForm(p.device, p.os),
      awake: p.presence === 'ready' ? 1 : p.presence === 'away' ? 0 : .3, status: personStatus(p, sending, p.fingerprint in sent, rateSamples.current),
    });
    if (home.guest) add({
      id: 'guest', kind: 'guest', name: 'Guest phone', form: 'phone', awake: 1,
      status: home.guest.visited ? {text: 'Opened the page', tone: 'live'} : {text: home.guest.files.length ? 'Scan to get ' + count(home.guest.files.length, 'file') : 'Waiting for a scan'},
      screen: guestCode.png ? <img className="self-code" src={'data:image/png;base64,' + guestCode.png} alt=""/> : <span className="self-code"/>,
    });
    for (const n of home.nearby) {
      const jobs = n.app ? jobsFor(n, sending, home.people) : [], busy = jobs.some(active);
      add({
        id: ids.near(n), kind: n.app ? 'app' : 'new', name: clean(n.name), form: deviceForm(n.device, n.os), back: true, awake: busy ? 1 : 0,
        status: n.app && sendStatus(jobs, false, jobs.some(s => (s.fingerprint || s.peer) in sent), rateSamples.current) || {text: n.app ? 'LocalSend' : 'Not added yet'},
        label: clean(n.name) + (n.app ? ', uses LocalSend, send to it' : ', connect'),
      });
    }
  }
  const standOf = (pin: string, name = '') => stands.find(s => s.pin === pin && s.kind === 'person') || stands.find(s => s.kind === 'app' && s.name === clean(name));
  const fromStand = ({sender, transfer_key}: Received) => { const p = transfer_key.startsWith('localsend-') ? undefined : everyone.find(o => o.name === sender); return p && ids.person(p); };

  // What lies in front: first what came back, then what arrived.
  const payloads = new Map<string, () => Promise<[string[], string]>>();
  const front: FrontThing[] = [];
  if (up) {
    for (const s of sending.filter(stopped)) {
      const from = standOf(s.fingerprint, s.peer), who = from?.name || clean(s.peer);
      front.push({
        id: 's:' + s.id, look: {kind: s.kind, name: s.name, files: s.files, text: s.kind === 'file' ? undefined : 'Your message'}, from: from?.id, only: from?.id || '-', hint: 'Not sent:',
        note: <><strong>{sendProblem(s)}</strong><bdi>{who}</bdi></>,
        buttons: <><button type="button" onClick={() => run(() => api().QueueAction(s.id, 'retry'))}>Try again</button><button type="button" className="icon" aria-label="Clear" onClick={() => run(() => api().QueueAction(s.id, 'discard'))}><Icon name="close" size={14}/></button></>,
      });
    }
    for (const [key, items] of groups.slice(0, 6)) {
      const item = items[0]!, text = item.kind !== 'file';
      front.push({
        id: 'r:' + key, look: {kind: item.kind, name: item.name, path: item.path, text: words(item.path), files: items.length}, from: fromStand(item), hint: text ? 'Copy' : 'Show',
        note: <Note item={item} copied={copiedKey === key}/>,
        open: () => { void openReceived(item).then(() => { if (text) { setCopiedKey(key); setTimeout(() => setCopiedKey(''), 1500); } }).catch(() => {}); },
        giveOn: () => { void payloads.get('r:' + key)!().then(([paths, t]) => { if (t) holdText(t); else hold(paths); }).catch(e => setError(problem(e))); },
      });
      payloads.set('r:' + key, async () => text ? [[], await api().InboxText(item.path)] : [items.map(i => i.path), '']);
    }
  }
  const person = up ? home.people.find(p => p.fingerprint === view) : undefined;
  const app = up && view.startsWith('app:') ? home.nearby.find(n => n.app && ids.near(n) === 'n:' + view.slice(4)) : undefined;
  const settings = up && view === 'settings';
  const {pairing, incoming = [], sync_asks: syncAsks} = (up ? home : {}) as Partial<HomeView>;
  // A request is held out by the added device it comes from, as long as that can be seen. Everyone else is a stranger: only words.
  const ask = incoming[0], askStand = ask?.fingerprint && !view && !pairing && !hasHeld ? stands.find(s => s.kind === 'person' && s.pin === ask.fingerprint) : undefined;
  const answer = (a: Ask) => (yes: boolean) => {
    if (yes) setAccepted(a.id);
    setError('');
    return api().AnswerIncoming(a.id, yes).catch(e => { setAccepted(''); setError(problem(e)); throw e; });
  };
  const syncAsk = syncAsks?.find(a => !laterAsks.includes(a.id));
  const onStand = (s: Stand) => {
    if (s.kind === 'self') { if (up && asked) open('add'); return; }
    if (hasHeld) { if (!heldSent.includes(s.id)) give(s, held, heldText, {x: innerWidth / 2 - 104, y: innerHeight - 90}, s.kind !== 'new'); return; }
    if (s.kind === 'new') { const n = near.find(o => ids.near(o) === s.id); if (n) run(() => api().PairWith(n.name, n.address, '')); }
    else if (s.kind === 'guest') open('guest');
    else open(s.kind === 'app' ? 'app:' + s.id.slice(2) : s.pin!);
  };
  const onGive = (thing: FrontThing, s: Stand) => {
    if (thing.id === 'held') { if (!heldSent.includes(s.id)) give(s, held, heldText, null, s.kind !== 'new'); }
    else if (thing.id.startsWith('s:')) run(() => api().QueueAction(thing.id.slice(2), 'retry'));
    else void payloads.get(thing.id)?.().then(([paths, text]) => give(s, paths, text, null)).catch(e => setError(problem(e)));
  };
  const look = heldLook(held, heldText);
  const errorHere = error && !person && !settings && view !== 'add' && view !== 'help' && view !== 'guest' && view !== 'received' && !pairing && appText === undefined;

  return <div className="home" style={dropTarget}>
    <div className="scene" data-hidden={settings || undefined} inert={settings}>
      <Scene ref={scene} stands={stands} focus={person && ids.person(person)} front={front} onStand={onStand} onGive={onGive}
        searching={alone && seen !== 'off' && reachable} gloom={!up || !asked || alone && (seen === 'off' || !reachable)}
        asking={askStand && {stand: askStand.id, look: askLook(ask!), out: accepted === ask!.id, card: <AskCard key={ask!.id} ask={ask!} onAnswer={answer(ask!)}/>}}
        held={hasHeld ? {look, give: {id: 'held', look, note: '', hint: 'Waiting:'}, words: <>
          <span role="status"><strong><bdi>{lookTitle(look) || 'Text'}</bdi></strong><small>Choose who gets it</small></span>
          {heldSent.length ? <button type="button" onClick={clearHeld}>Done</button> : <button type="button" className="icon" aria-label="Don’t send" onClick={clearHeld}><Icon name="close"/></button>}
        </>} : undefined}
        hint={down === 'old' ? <button type="button" className="primary" onClick={() => run(() => api().RestartEngine())}>Finish updating</button>
          : down ? <><button type="button" className="primary" onClick={() => run(() => api().StartEngine())}>Start again</button><button type="button" onClick={() => run(() => api().RestartEngine())}>Restart MeDrop</button></>
          : up && !asked ? <><button type="button" onClick={() => run(() => api().SetReceiving(false))}>Not now</button><button type="button" className="primary" onClick={() => run(() => api().SetReceiving(true))}>Turn on</button></>
          : alone && seen === 'off' ? <button type="button" className="primary" onClick={() => run(() => api().SetReceiving(true))}>Turn on receiving</button>
          : alone && reachable ? <button type="button" onClick={() => open('help')}>Get MeDrop on it</button>
          : up && !alone ? home.people.length ? 'Drop files on a device' : 'Click a device to connect' : undefined}
        after={!up ? undefined : undoItems ? <button type="button" onClick={undoReceived}>Undo</button> : groups.length ? <button type="button" onClick={() => open('received')}>All received</button> : undefined}/>
      {up && asked && <Top home={home} hidden={!!person} run={run} onAdd={() => open('add')} onSettings={() => open('settings')} onEditing={setEditingSelf}/>}
      {up && asked && !alone && !person && (seen === 'off' ? <p className="quiet-line">Nothing can arrive<button type="button" onClick={() => run(() => api().SetReceiving(true))}>Turn on</button></p>
        : !reachable && <p className="quiet-line" role="status">Not on Wi-Fi. Nearby devices need Wi-Fi, a hotspot, or Tailscale</p>)}
    </div>
    {errorHere && <div className="toast error-bar" role="alert"><p className="error">{error}</p><button type="button" className="quiet" onClick={() => setError('')}>Dismiss</button></div>}
    {update && !view && !errorHere && !pairing && !ask && store.get(UPDATES) !== '0' && <UpdateToast version={update} onLater={() => setUpdate('')}/>}
    {person && <DevicePage key={person.fingerprint} person={person} sending={sending} rates={rates} status={personStatus(person, sending, person.fingerprint in sent, rateSamples.current)}
      error={error} onClearError={() => setError('')} run={run} onBack={close}
      send={(paths, text) => { const s = stands.find(o => o.pin === person.fingerprint); if (s) give(s, paths, text, {x: innerWidth * .62, y: innerHeight * .4}); }}/>}
    {settings && <div className="settings-over"><SettingsPage home={home} error={error} run={run} onBack={close} onNotificationsChange={on => { void api().SetRequestNotifications?.(on); }}/></div>}
    {up && welcome === 'open' && <Welcome home={home} onDone={addDevice => { setWelcome('done'); if (addDevice) setView('add'); }}/>}
    {up && (view === 'add' || view === 'guest' || view === 'help') && <AddSheet key={view} home={home} start={view === 'add' ? undefined : view} offer={held} error={error} run={run} onClose={close}/>}
    {view === 'received' && up && <ReceivedSheet groups={groups} words={words} undo={!!undoItems} error={error} onOpen={openReceived} onHide={hideReceived} onClear={clearReceived} onUndo={undoReceived} onClose={close}/>}
    {app && appText === undefined && <Sheet title={clean(app.name)} onClose={close} error={error}>
      <p className="hint">This device uses the LocalSend app. It asks there before anything is saved.</p>
      <div className="pair">
        <button type="button" onClick={() => setAppText('')}><Icon name="text" size={16}/>Text</button>
        <button type="button" className="primary" onClick={() => run(async () => { const picked = await api().ChooseFiles(); if (picked?.length) { close(); give(stands.find(s => s.id === ids.near(app))!, picked); } })}><Icon name="file" size={16}/>Send files</button>
      </div>
    </Sheet>}
    {app && appText !== undefined && <TextSheet title={clean(app.name)} text={appText} error={error} onChange={setAppText} onClose={() => { setAppText(undefined); close(); }} onSend={() => { give(stands.find(s => s.id === ids.near(app))!, [], appText); setAppText(undefined); close(); }}/>}
    {pairing ? <PairingSheet key={pairing.id} pairing={pairing} home={home!} error={error} run={run}/>
      : ask && !askStand ? <Sheet key={ask.id} title={clean(ask.peer)} error={error}><AskCard ask={ask} stranger onAnswer={answer(ask)}/></Sheet>
      : !ask && syncAsk && view !== 'add' && view !== 'help' && view !== 'guest' && <SyncAskSheet key={syncAsk.id} ask={syncAsk} run={run} onClose={() => setLaterAsks(old => [...old, syncAsk.id])}/>}
  </div>;
}

createRoot(document.getElementById('app')!).render(<Home/>);
