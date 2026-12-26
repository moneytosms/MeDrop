import {useCallback, useEffect, useRef, useState} from 'react';
import {Icon, Sheet, api, baseName, clean, errorText, size, when, type Person} from './ui';

export type SyncGrant = {name: string, peer: string, root: string, fingerprint?: string, revision?: string};
export type SyncWatch = {
  id: string, peer: string, grant: string, source: string, fingerprint?: string,
  interval_seconds: number, paused: boolean, next?: string, last_ok?: string, last_error?: string, failures: number,
};
export type SyncFile = {path: string, status: string, bytes: number};
export type SyncResult = {files: SyncFile[], bytes: number, error?: string};
export type SyncAsk = {id: string, peer: string, label: string, fingerprint: string, name: string};
export type AskSyncReply = {state: 'waiting' | 'allowed' | 'declined' | 'away' | 'unsupported'};

export type SyncAPI = {
  SyncGrants(): Promise<SyncGrant[]>;
  AddSyncGrant(name: string, peer: string, root: string): Promise<SyncGrant>;
  RevokeSyncGrant(name: string): Promise<void>;
  SyncWatches(): Promise<SyncWatch[]>;
  AddSyncWatch(peer: string, grant: string, source: string, intervalSeconds: number): Promise<SyncWatch>;
  SyncWatchAction(id: string, action: 'pause' | 'resume' | 'remove'): Promise<SyncWatch>;
  RunSync(peer: string, grant: string, source: string, dryRun: boolean): Promise<SyncResult>;
  ChooseFolder(): Promise<string>;
  AskSync?(peer: string, pin: string, name: string): Promise<AskSyncReply>;
  AnswerSync?(id: string, accept: boolean, folder: string): Promise<void>;
};

export const syncApi = () => api() as unknown as SyncAPI;

// Shared in-app confirmation sheet (WKWebView has no window.confirm panel).
export function Confirm({title, body, action, danger, onConfirm, onCancel}: {
  title: string; body: string; action: string; danger?: boolean;
  onConfirm: () => void; onCancel: () => void;
}) {
  return <Sheet title={title} onClose={onCancel}>
    <p className="hint">{body}</p>
    <div className="pair">
      <button type="button" onClick={onCancel}>Cancel</button>
      <button type="button" className={danger ? 'link danger' : 'primary'} onClick={onConfirm}>{action}</button>
    </div>
  </Sheet>;
}

export const syncIntervals = [
  {seconds: 60, label: 'Every minute'},
  {seconds: 300, label: 'Every 5 minutes'},
  {seconds: 900, label: 'Every 15 minutes'},
  {seconds: 3600, label: 'Every hour'},
  {seconds: 86400, label: 'Every day'},
] as const;

const folderNamePattern = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$/;

export function validLocalFolder(value: string) {
  if (!value || /[\x00-\x1f\x7f]/.test(value)) return false;
  return value.startsWith('/') || /^[A-Za-z]:[\\/]/.test(value);
}

export function suggestFolderName(path: string) {
  const raw = baseName(path).replace(/[^a-zA-Z0-9_.-]+/g, '-').replace(/^[^a-zA-Z0-9]+/, '');
  return raw.slice(0, 48) || 'folder';
}

export function intervalLabel(seconds: number) {
  const preset = syncIntervals.find(i => i.seconds === seconds);
  if (preset) return preset.label;
  if (seconds % 3600 === 0) return `Every ${seconds / 3600} hours`;
  if (seconds % 60 === 0) return `Every ${seconds / 60} minutes`;
  return `Every ${seconds} seconds`;
}

export const personDisplay = (p: {name: string, label?: string}) => clean(p.label || p.name);

export function syncStatusWords(w: SyncWatch) {
  if (w.paused) return 'Paused';
  if (w.last_error) return syncErrorWords(w.last_error);
  if (w.failures > 0) return 'Can’t sync right now';
  if (w.last_ok && !w.last_ok.startsWith('0001-')) return 'Up to date, ' + when(w.last_ok);
  return 'Waiting for first check';
}

export function syncErrorWords(e: unknown) {
  const msg = errorText(e).toLowerCase();
  if (/no grant|unknown grant|grant not found/.test(msg)) return 'Allow this folder on the other device first';
  if (/dial|connect|timeout|unreachable|no answer|deadline|could not reach/.test(msg)) return 'Can’t reach the other device right now';
  if (/conflict/.test(msg)) return 'Some files changed on both devices';
  if (/does not exist|no such file|cannot find|not available/.test(msg)) return 'That folder couldn’t be found';
  if (/already exists/.test(msg)) return 'A folder with that name is already shared';
  if (/permission|denied/.test(msg)) return 'MeDrop can’t open that folder';
  if (/overlaps/.test(msg)) return 'Choose a folder outside MeDrop’s data';
  if (/invalid grant name|invalid name/.test(msg)) return 'Use letters, numbers, dots, dashes or underscores';
  if (/unknown peer|sender changed|peer changed/.test(msg)) return 'That device changed. Add it again';
  if (/limit/.test(msg)) return 'Too many synced folders already';
  return 'Something went wrong. Try again';
}

export function SyncIcon({size: s = 18}: {size?: number}) {
  return <svg width={s} height={s} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M17 2l4 4-4 4"/><path d="M3 11v-1a4 4 0 0 1 4-4h14"/>
    <path d="M7 22l-4-4 4-4"/><path d="M21 13v1a4 4 0 0 1-4 4H3"/>
  </svg>;
}

export function useSyncData() {
  const [grants, setGrants] = useState<SyncGrant[]>([]);
  const [watches, setWatches] = useState<SyncWatch[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState('');

  const refresh = useCallback(async () => {
    try {
      const b = syncApi();
      const [g, w] = await Promise.all([b.SyncGrants(), b.SyncWatches()]);
      setGrants(Array.isArray(g) ? g : []);
      setWatches(Array.isArray(w) ? w : []);
      setError('');
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setLoaded(true);
    }
  }, []);

  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void refresh();
    }, 5000);
    return () => window.clearInterval(timer);
  }, [refresh]);

  return {grants, watches, loaded, error, refresh};
}

export function matchesPerson(item: {peer: string, fingerprint?: string}, person: Person) {
  if (item.fingerprint && person.fingerprint) return item.fingerprint === person.fingerprint;
  return item.peer === person.name;
}

// Shown on the receiving device when another device asks to keep a folder in sync here.
export function SyncAskSheet({ask, run, onClose}: {
  ask: SyncAsk; run: (f: () => Promise<unknown>) => void; onClose: () => void;
}) {
  const [folder, setFolder] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const label = clean(ask.label || ask.peer);

  const pick = async () => {
    setError('');
    try {
      const chosen = await syncApi().ChooseFolder();
      if (chosen) setFolder(chosen);
    } catch (e) {
      setError(syncErrorWords(e));
    }
  };

  const answer = (accept: boolean) => {
    if (accept && !folder) return;
    setBusy(true); setError('');
    run(async () => {
      try {
        await syncApi().AnswerSync?.(ask.id, accept, accept ? folder : '');
        onClose();
      } catch (e) {
        setError(syncErrorWords(e));
        setBusy(false);
        throw e;
      }
    });
  };

  return <Sheet title={label} onClose={onClose} error={error}>
    <p className="hint">Wants to keep ‘<bdi>{clean(ask.name)}</bdi>’ in sync here</p>
    <div className="row">
      <span>Save in</span>
      <button type="button" className="link folder" title={clean(folder)} onClick={() => void pick()}>
        {folder ? <bdi>{clean(baseName(folder))}</bdi> : 'Choose'}
      </button>
    </div>
    <div className="pair">
      <button type="button" disabled={busy} onClick={() => answer(false)}>Not now</button>
      <button type="button" className="primary" disabled={busy || !folder} onClick={() => answer(true)}>Allow</button>
    </div>
  </Sheet>;
}

type FlowStep = 'device' | 'folder' | 'schedule' | 'preview' | 'waiting';

export function SyncFlowSheet({people, initialPerson, grants, onDone, onClose}: {
  people: Person[]; initialPerson?: Person; grants: SyncGrant[];
  onDone: (message: string) => void; onClose: () => void;
}) {
  const [step, setStep] = useState<FlowStep>(initialPerson ? 'folder' : 'device');
  const [selected, setSelected] = useState<Person | undefined>(initialPerson);
  const [direction, setDirection] = useState<'send' | 'receive'>('send');
  const [folder, setFolder] = useState('');
  const [folderName, setFolderName] = useState('');
  const [schedule, setSchedule] = useState<'once' | 'keep'>('keep');
  const [interval, setIntervalSeconds] = useState(300);
  const [preview, setPreview] = useState<SyncResult>();
  const [confirmStart, setConfirmStart] = useState(false);
  const [waitMessage, setWaitMessage] = useState('');
  const [manualHint, setManualHint] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const pollRef = useRef<number | undefined>(undefined);
  const aliveRef = useRef(true);

  useEffect(() => {
    aliveRef.current = true;
    return () => { aliveRef.current = false; if (pollRef.current) window.clearTimeout(pollRef.current); };
  }, []);

  const deviceName = selected ? personDisplay(selected) : '';
  const stepOrder: FlowStep[] = initialPerson
    ? (direction === 'receive' ? ['folder', 'schedule'] : ['folder', 'schedule', 'preview'])
    : (direction === 'receive' ? ['device', 'folder', 'schedule'] : ['device', 'folder', 'schedule', 'preview']);
  const stepNumber = Math.max(1, stepOrder.indexOf(step) + 1);
  const matchingGrants = grants.filter(g => selected ? matchesPerson(g, selected) : false);

  const pickFolder = async () => {
    setError('');
    try {
      const picked = await syncApi().ChooseFolder();
      if (!picked) return;
      setFolder(picked);
      if (!folderName.trim()) setFolderName(suggestFolderName(picked));
    } catch (e) {
      setError(syncErrorWords(e));
    }
  };

  const validInputs = () => {
    if (!selected) { setError('Choose a device first'); return false; }
    if (!validLocalFolder(folder.trim())) { setError('Choose a folder first'); return false; }
    if (!folderNamePattern.test(folderName.trim())) { setError('Use letters, numbers, dots, dashes or underscores'); return false; }
    return true;
  };

  const runPreview = async () => {
    if (!selected || !validInputs()) return;
    setBusy(true); setError(''); setPreview(undefined);
    try {
      const res = await syncApi().RunSync(selected.name, folderName.trim(), folder.trim(), true);
      setPreview(res);
      setStep('preview');
    } catch (e) {
      // If the other device hasn't allowed this folder yet, still let Start ask it.
      if (/no grant|unknown grant|grant not found/i.test(errorText(e)) && typeof syncApi().AskSync === 'function') {
        setPreview({files: [], bytes: 0});
        setStep('preview');
      } else {
        setError(syncErrorWords(e));
      }
    } finally {
      setBusy(false);
    }
  };

  const allowReceive = async () => {
    if (!selected || !validInputs()) return;
    setBusy(true); setError('');
    try {
      await syncApi().AddSyncGrant(folderName.trim(), selected.name, folder.trim());
      onDone(`${deviceName} can now sync into ${folderName.trim()}`);
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const finishSync = async () => {
    if (!selected) return;
    const src = folder.trim(), target = folderName.trim();
    await syncApi().RunSync(selected.name, target, src, false);
    if (schedule === 'keep') {
      await syncApi().AddSyncWatch(selected.name, target, src, interval);
      onDone(`Keeping ${baseName(src)} in sync with ${deviceName}`);
    } else {
      onDone(`Synced ${baseName(src)} to ${deviceName}`);
    }
  };

  const askAndStart = async () => {
    if (!selected || !validInputs()) return;
    setConfirmStart(false);
    setBusy(true); setError(''); setManualHint(false);
    const askFn = syncApi().AskSync;
    if (typeof askFn !== 'function') {
      try { await finishSync(); }
      catch (e) {
        const words = syncErrorWords(e);
        setError(words);
        if (words.startsWith('Allow this folder')) {
          setManualHint(true);
          setWaitMessage(`On ${deviceName}, open Sync folders and allow ${folderName.trim()}`);
          setStep('waiting');
        }
      } finally { if (aliveRef.current) setBusy(false); }
      return;
    }

    const poll = async () => {
      try {
        const reply = await askFn(selected.name, selected.fingerprint, folderName.trim());
        if (!aliveRef.current) return;
        if (reply.state === 'allowed') {
          await finishSync();
          return;
        }
        if (reply.state === 'waiting') {
          setStep('waiting');
          setWaitMessage(`Say yes on ${deviceName}`);
          setBusy(false);
          pollRef.current = window.setTimeout(() => { void poll(); }, 2000);
          return;
        }
        setBusy(false);
        setStep('waiting');
        if (reply.state === 'declined') {
          setWaitMessage(`${deviceName} said no`);
        } else if (reply.state === 'away') {
          setWaitMessage(`${deviceName} is away. Try again when it’s back`);
        } else {
          setManualHint(true);
          setWaitMessage(`On ${deviceName}, open Sync folders and allow ${folderName.trim()}`);
        }
      } catch (e) {
        if (!aliveRef.current) return;
        setBusy(false);
        setError(syncErrorWords(e));
      }
    };
    void poll();
  };

  if (confirmStart) {
    return <Confirm
      title="Start syncing?"
      body={`Files in ${baseName(folder.trim())} will be sent to ${deviceName}. Existing files there follow its receiving setting.`}
      action="Start syncing"
      onConfirm={() => void askAndStart()}
      onCancel={() => setConfirmStart(false)}
    />;
  }

  const title = step === 'device' ? 'Choose a device'
    : step === 'folder' ? 'Choose a folder'
    : step === 'schedule' ? 'Choose how often'
    : step === 'preview' ? 'Review changes'
    : clean(folderName.trim() || baseName(folder.trim()));

  return <Sheet title={title} onClose={onClose} error={error}>
    {step !== 'waiting' && <small className="settings-step">Step {stepNumber} of {stepOrder.length}</small>}

    {step === 'device' && <div className="stack">
      {people.length === 0 ? <p className="hint">Add a device first</p>
        : people.map(p => <button key={p.fingerprint} type="button" className="sync-pick" onClick={() => { setSelected(p); setError(''); setStep('folder'); }}>
          <Icon name={p.device === 'phone' ? 'phone' : 'computer'}/>
          <span className="cut"><bdi>{personDisplay(p)}</bdi></span>
          <span className="hint">{p.mine ? 'Mine' : 'Someone else’s'}</span>
        </button>)}
    </div>}

    {step === 'folder' && <div className="stack">
      <div className="segments" role="group" aria-label="Direction">
        <button type="button" aria-pressed={direction === 'send'} onClick={() => { setDirection('send'); setError(''); }}>Send to {deviceName}</button>
        <button type="button" aria-pressed={direction === 'receive'} onClick={() => { setDirection('receive'); setError(''); }}>Save here</button>
      </div>
      <div className="row">
        <span>{direction === 'send' ? 'Folder' : 'Save in'}</span>
        <button type="button" className="link folder" title={clean(folder)} onClick={() => void pickFolder()}>
          {folder ? <bdi>{clean(baseName(folder))}</bdi> : 'Choose'}
        </button>
      </div>
      <div className="sync-field">
        <label htmlFor="sync-folder-name">Name</label>
        <input id="sync-folder-name" value={folderName} onChange={e => setFolderName(e.target.value)} placeholder="Projects" spellCheck={false}/>
        {direction === 'send' && matchingGrants.length > 0 && <div className="sync-chips">
          {matchingGrants.map(g => <button key={g.name} type="button" className="sync-chip" onClick={() => setFolderName(g.name)}>{clean(g.name)}</button>)}
        </div>}
      </div>
      <div className="sync-actions">
        {!initialPerson && <button type="button" className="quiet" onClick={() => { setError(''); setStep('device'); }}>Back</button>}
        <span className="space"/>
        <button type="button" className="primary" disabled={!folder.trim() || !folderName.trim()} onClick={() => { if (validInputs()) { setError(''); setStep('schedule'); } }}>Next</button>
      </div>
    </div>}

    {step === 'schedule' && direction === 'receive' && <div className="stack">
      <div className="rows">
        <div className="row"><span>Device</span><span><bdi>{deviceName}</bdi></span></div>
        <div className="row"><span>Folder</span><span className="folder" title={folder.trim()}><bdi>{clean(baseName(folder.trim()))}</bdi></span></div>
      </div>
      <p className="hint"><bdi>{deviceName}</bdi> will be able to sync files into this folder</p>
      <div className="sync-actions">
        <button type="button" className="quiet" onClick={() => { setError(''); setStep('folder'); }}>Back</button>
        <span className="space"/>
        <button type="button" className="primary" disabled={busy} onClick={() => void allowReceive()}>{busy ? 'Saving…' : 'Allow'}</button>
      </div>
    </div>}

    {step === 'schedule' && direction === 'send' && <div className="stack">
      <div className="segments" role="group" aria-label="How often">
        <button type="button" aria-pressed={schedule === 'keep'} onClick={() => setSchedule('keep')}>Keep in sync</button>
        <button type="button" aria-pressed={schedule === 'once'} onClick={() => setSchedule('once')}>Sync once</button>
      </div>
      {schedule === 'keep' && <label className="row"><span>Checks</span>
        <select value={interval} onChange={e => setIntervalSeconds(Number(e.target.value))}>
          {syncIntervals.map(opt => <option key={opt.seconds} value={opt.seconds}>{opt.label}</option>)}
        </select>
      </label>}
      <div className="sync-actions">
        <button type="button" className="quiet" onClick={() => { setError(''); setStep('folder'); }}>Back</button>
        <span className="space"/>
        <button type="button" className="primary" disabled={busy} onClick={() => void runPreview()}>{busy ? 'Checking…' : 'Next'}</button>
      </div>
    </div>}

    {step === 'preview' && preview && <div className="stack">
      <div className="rows">
        <div className="row"><span>Device</span><span><bdi>{deviceName}</bdi></span></div>
        <div className="row"><span>Folder</span><span className="folder" title={folder.trim()}><bdi>{clean(baseName(folder.trim()))}</bdi></span></div>
        <div className="row"><span>Checks</span><span>{schedule === 'keep' ? intervalLabel(interval) : 'Once'}</span></div>
        {preview.bytes > 0 && <div className="row"><span>Size</span><span>{size(preview.bytes)}</span></div>}
      </div>
      <SyncFileList files={preview.files}/>
      <div className="sync-actions">
        <button type="button" className="quiet" onClick={() => { setError(''); setStep('schedule'); }}>Back</button>
        <span className="space"/>
        <button type="button" className="primary" disabled={busy} onClick={() => setConfirmStart(true)}>Start</button>
      </div>
    </div>}

    {step === 'waiting' && <div className="stack">
      <p role="status" className="hint">{waitMessage}</p>
      <div className="sync-actions">
        {manualHint && <button type="button" className="primary" disabled={busy} onClick={() => void askAndStart()}>Try again</button>}
        <span className="space"/>
        <button type="button" onClick={onClose}>Close</button>
      </div>
    </div>}
  </Sheet>;
}

function SyncFileList({files}: {files: SyncFile[]}) {
  if (!files.length) return null;
  return <ul className="sync-files" aria-label="Files to sync">
    {files.slice(0, 40).map((f, i) => <li key={f.path + '-' + i}>
      <span className="cut"><bdi>{clean(f.path)}</bdi></span>
      <small>{size(f.bytes)}</small>
    </li>)}
    {files.length > 40 && <li><small>+{files.length - 40} more</small></li>}
  </ul>;
}

export function WatchDetailSheet({watch, displayDevice, onChanged, onClose}: {
  watch: SyncWatch, displayDevice: string, onChanged: (message: string) => void, onClose: () => void,
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [confirming, setConfirming] = useState<'' | 'sync' | 'remove'>('');
  const [previewFiles, setPreviewFiles] = useState<SyncFile[]>();

  const runSyncNow = async () => {
    setConfirming('');
    setBusy(true); setError('');
    try {
      await syncApi().RunSync(watch.peer, watch.grant, watch.source, false);
      onChanged('Synced');
      setPreviewFiles(undefined);
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const previewConflicts = async () => {
    setBusy(true); setError('');
    try {
      const res = await syncApi().RunSync(watch.peer, watch.grant, watch.source, true);
      setPreviewFiles(res.files);
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const togglePause = async () => {
    setBusy(true); setError('');
    try {
      await syncApi().SyncWatchAction(watch.id, watch.paused ? 'resume' : 'pause');
      onChanged(watch.paused ? 'Sync resumed' : 'Sync paused');
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    setConfirming('');
    setBusy(true); setError('');
    try {
      await syncApi().SyncWatchAction(watch.id, 'remove');
      onChanged('Stopped syncing');
      onClose();
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  if (confirming === 'sync') {
    return <Confirm
      title="Sync now?"
      body={`Files in ${baseName(watch.source)} will be sent to ${displayDevice}. Existing files there follow its receiving setting.`}
      action="Sync now"
      onConfirm={() => void runSyncNow()}
      onCancel={() => setConfirming('')}
    />;
  }
  if (confirming === 'remove') {
    return <Confirm
      title="Stop syncing?"
      body={`${baseName(watch.source)} will stop syncing with ${displayDevice}. Your files stay where they are.`}
      action="Stop syncing"
      danger
      onConfirm={() => void remove()}
      onCancel={() => setConfirming('')}
    />;
  }

  const problemWords = watch.last_error ? syncErrorWords(watch.last_error) : '';
  const isConflict = problemWords.includes('both devices');

  return <Sheet title={clean(baseName(watch.source))} onClose={onClose} error={error}>
    <div className="rows">
      <div className="row"><span>Device</span><span><bdi>{displayDevice}</bdi></span></div>
      <div className="row"><span>Folder</span><span className="folder" title={watch.source}><bdi>{clean(baseName(watch.source))}</bdi></span></div>
      <div className="row"><span>Status</span><span className={problemWords ? 'error' : undefined}>{syncStatusWords(watch)}</span></div>
      <div className="row"><span>Checks</span><span>{intervalLabel(watch.interval_seconds)}</span></div>
    </div>
    {previewFiles && <SyncFileList files={previewFiles}/>}
    {problemWords ? <div className="stack">
      <p className="hint">{problemWords}</p>
      <button type="button" className="primary" disabled={busy} onClick={() => isConflict ? void previewConflicts() : setConfirming('sync')}>
        {isConflict ? 'See files' : 'Try again'}
      </button>
    </div> : <div className="pair">
      <button type="button" disabled={busy} onClick={() => void togglePause()}>{watch.paused ? 'Resume' : 'Pause'}</button>
      <button type="button" className="primary" disabled={busy} onClick={() => setConfirming('sync')}>Sync now</button>
    </div>}
    <button type="button" className="link danger" disabled={busy} onClick={() => setConfirming('remove')}>Stop syncing</button>
  </Sheet>;
}

export function GrantDetailSheet({grant, displayDevice, onChanged, onClose}: {
  grant: SyncGrant, displayDevice: string, onChanged: (message: string) => void, onClose: () => void,
}) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const revoke = async () => {
    setConfirming(false);
    setBusy(true); setError('');
    try {
      await syncApi().RevokeSyncGrant(grant.name);
      onChanged('Stopped syncing');
      onClose();
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  if (confirming) {
    return <Confirm
      title="Stop syncing?"
      body={`${displayDevice} will no longer sync files into ${baseName(grant.root)}. Your files stay where they are.`}
      action="Stop syncing"
      danger
      onConfirm={() => void revoke()}
      onCancel={() => setConfirming(false)}
    />;
  }

  return <Sheet title={clean(grant.name)} onClose={onClose} error={error}>
    <div className="rows">
      <div className="row"><span>Device</span><span><bdi>{displayDevice}</bdi></span></div>
      <div className="row"><span>Folder</span><span className="folder" title={grant.root}><bdi>{clean(baseName(grant.root))}</bdi></span></div>
      <div className="row"><span>Status</span><span>Saving files here</span></div>
    </div>
    <button type="button" className="link danger" disabled={busy} onClick={() => setConfirming(true)}>Stop syncing</button>
  </Sheet>;
}
