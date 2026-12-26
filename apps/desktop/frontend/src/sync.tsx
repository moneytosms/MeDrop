import {useCallback, useEffect, useState} from 'react';
import {Icon, Sheet, api, baseName, clean, errorText, size, when, type Person} from './ui';

export type SyncGrant = {name: string, peer: string, root: string, fingerprint?: string, revision?: string};
export type SyncWatch = {
  id: string, peer: string, grant: string, source: string, fingerprint?: string,
  interval_seconds: number, paused: boolean, next?: string, last_ok?: string, last_error?: string, failures: number,
};
export type SyncFile = {path: string, status: string, bytes: number};
export type SyncResult = {files: SyncFile[], bytes: number, error?: string};

export type SyncAPI = {
  SyncGrants(): Promise<SyncGrant[]>;
  AddSyncGrant(name: string, peer: string, root: string): Promise<SyncGrant>;
  RevokeSyncGrant(name: string): Promise<void>;
  SyncWatches(): Promise<SyncWatch[]>;
  AddSyncWatch(peer: string, grant: string, source: string, intervalSeconds: number): Promise<SyncWatch>;
  SyncWatchAction(id: string, action: 'pause' | 'resume' | 'remove'): Promise<SyncWatch>;
  RunSync(peer: string, grant: string, source: string, dryRun: boolean): Promise<SyncResult>;
  ChooseFolder(): Promise<string>;
};

export const syncApi = () => api() as unknown as SyncAPI;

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
  return `Every ${seconds} s`;
}

export function personDisplay(p: {name: string, label?: string}) {
  return clean(p.label || p.name);
}

export function syncStatusWords(w: SyncWatch) {
  if (w.paused) return 'Paused';
  if (w.last_error) return 'Needs attention';
  if (w.failures > 0) return w.failures === 1 ? '1 failed try' : `${w.failures} failed tries`;
  if (w.last_ok && !w.last_ok.startsWith('0001-')) return 'Up to date, ' + when(w.last_ok);
  return 'Waiting for first check';
}

export function formatSyncStamp(value?: string) {
  if (!value) return 'Not yet';
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || d.getUTCFullYear() <= 1) return 'Not scheduled';
  return d.toLocaleString();
}

export function syncErrorWords(e: unknown) {
  const raw = errorText(e);
  return raw
    .replace(/\bgrants?\b/gi, 'shared folder')
    .replace(/\bpeers?\b/gi, 'device')
    .replace(/\bdaemons?\b/gi, 'engine')
    .replace(/\bdry[- ]run\b/gi, 'preview');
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

  useEffect(() => { void refresh(); }, [refresh]);
  return {grants, watches, loaded, error, refresh};
}

export function matchesPerson(item: {peer: string, fingerprint?: string}, person: Person) {
  if (item.fingerprint && person.fingerprint) return item.fingerprint === person.fingerprint;
  return item.peer === person.name;
}

export type SyncFlowProps = {
  people: Person[];
  initialPerson?: Person;
  grants: SyncGrant[];
  onDone: (message: string) => void;
  onClose: () => void;
};

type FlowStep = 'device' | 'folder' | 'mode' | 'preview';

export function SyncFlowSheet({people, initialPerson, grants, onDone, onClose}: SyncFlowProps) {
  const [step, setStep] = useState<FlowStep>(initialPerson ? 'folder' : 'device');
  const [selected, setSelected] = useState<Person | undefined>(initialPerson);
  const [direction, setDirection] = useState<'send' | 'receive'>('send');
  const [folder, setFolder] = useState('');
  const [folderName, setFolderName] = useState('');
  const [schedule, setSchedule] = useState<'once' | 'keep'>('keep');
  const [interval, setInterval] = useState(300);
  const [preview, setPreview] = useState<SyncResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const deviceName = selected ? personDisplay(selected) : '';
  const stepOrder: FlowStep[] = initialPerson
    ? (direction === 'receive' ? ['folder', 'mode'] : ['folder', 'mode', 'preview'])
    : (direction === 'receive' ? ['device', 'folder', 'mode'] : ['device', 'folder', 'mode', 'preview']);
  const stepNumber = stepOrder.indexOf(step) + 1;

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

  const validateFolderStep = () => {
    if (!selected) { setError('Choose a device first'); return false; }
    if (!validLocalFolder(folder.trim())) {
      setError('Choose a local folder');
      return false;
    }
    if (!folderNamePattern.test(folderName.trim())) {
      setError('Use letters, numbers, dots, dashes or underscores (up to 48)');
      return false;
    }
    return true;
  };

  const runPreview = async () => {
    if (!selected || !validateFolderStep()) return;
    setBusy(true); setError(''); setPreview(undefined);
    try {
      const res = await syncApi().RunSync(selected.name, folderName.trim(), folder.trim(), true);
      setPreview(res);
      setStep('preview');
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const allowReceive = async () => {
    if (!selected || !validateFolderStep()) return;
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

  const startSync = async () => {
    if (!selected || !validateFolderStep()) return;
    const src = folder.trim(), target = folderName.trim();
    const ok = window.confirm(
      `Apply sync from ${src} to ${selected.name} using shared folder ${target}? Files will be written on the other device and existing files may be replaced according to its conflict setting.`
    );
    if (!ok) return;
    setBusy(true); setError('');
    try {
      await syncApi().RunSync(selected.name, target, src, false);
      if (schedule === 'keep') {
        await syncApi().AddSyncWatch(selected.name, target, src, interval);
        onDone(`Keeping ${baseName(src)} in sync with ${deviceName}`);
      } else {
        onDone(`Synced ${baseName(src)} to ${deviceName}`);
      }
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const title = step === 'device' ? 'Choose a device'
    : step === 'folder' ? 'Choose a folder'
    : step === 'mode' ? 'Choose what happens'
    : 'Review changes';

  return <Sheet title={title} onClose={onClose} error={error}>
    <small className="settings-step">Step {stepNumber} of {stepOrder.length}</small>

    {step === 'device' && <div className="stack">
      {people.length === 0 ? <p className="settings-muted">Add a device first before syncing a folder</p>
        : <div className="settings-list">
          {people.map(p => <button key={p.fingerprint} type="button" className="settings-pick-row" onClick={() => { setSelected(p); setError(''); setStep('folder'); }}>
            <Icon name={p.device === 'phone' ? 'phone' : 'computer'}/>
            <span className="cut"><bdi>{personDisplay(p)}</bdi></span>
            <span className="settings-muted">{p.mine ? 'Mine' : 'Someone else’s'}</span>
          </button>)}
        </div>}
    </div>}

    {step === 'folder' && <div className="stack">
      <div className="segments" role="group" aria-label="Sync direction">
        <button type="button" aria-pressed={direction === 'send'} onClick={() => { setDirection('send'); setError(''); }}>Send to {deviceName}</button>
        <button type="button" aria-pressed={direction === 'receive'} onClick={() => { setDirection('receive'); setError(''); }}>Save here</button>
      </div>
      <div className="settings-field">
        <label htmlFor="sync-folder-path">{direction === 'send' ? 'Folder on this device' : 'Where to save here'}</label>
        <div className="settings-inline-input">
          <input id="sync-folder-path" value={folder} onChange={e => setFolder(e.target.value)} placeholder="/path/to/folder" spellCheck={false}/>
          <button type="button" onClick={() => void pickFolder()}>Choose</button>
        </div>
      </div>
      <div className="settings-field">
        <label htmlFor="sync-folder-name">{direction === 'send' ? 'Shared folder name on ' + deviceName : 'Shared folder name'}</label>
        <input id="sync-folder-name" value={folderName} onChange={e => setFolderName(e.target.value)} placeholder="docs" spellCheck={false}/>
        {direction === 'send' && matchingGrants.length > 0 && <div className="settings-chips">
          {matchingGrants.map(g => <button key={g.name} type="button" className="settings-chip" onClick={() => setFolderName(g.name)}>{clean(g.name)}</button>)}
        </div>}
      </div>
      <div className="settings-sheet-actions">
        {!initialPerson && <button type="button" className="quiet" onClick={() => { setError(''); setStep('device'); }}>Back</button>}
        <span className="space"/>
        <button type="button" className="primary" disabled={!folder.trim() || !folderName.trim()} onClick={() => { if (validateFolderStep()) { setError(''); setStep('mode'); } }}>Next</button>
      </div>
    </div>}

    {step === 'mode' && direction === 'receive' && <div className="stack">
      <div className="settings-summary-rows">
        <div className="row"><span>Device</span><strong><bdi>{deviceName}</bdi></strong></div>
        <div className="row"><span>Shared name</span><strong><bdi>{clean(folderName.trim())}</bdi></strong></div>
        <div className="row"><span>Saves into</span><strong className="folder" title={folder.trim()}><bdi>{clean(baseName(folder.trim()))}</bdi></strong></div>
      </div>
      <p className="settings-muted">Only <bdi>{deviceName}</bdi> can sync files into this folder</p>
      <div className="settings-sheet-actions">
        <button type="button" className="quiet" onClick={() => { setError(''); setStep('folder'); }}>Back</button>
        <span className="space"/>
        <button type="button" className="primary" disabled={busy} onClick={() => void allowReceive()}>{busy ? 'Saving…' : 'Allow folder'}</button>
      </div>
    </div>}

    {step === 'mode' && direction === 'send' && <div className="stack">
      <div className="segments" role="group" aria-label="How often">
        <button type="button" aria-pressed={schedule === 'keep'} onClick={() => setSchedule('keep')}>Keep in sync</button>
        <button type="button" aria-pressed={schedule === 'once'} onClick={() => setSchedule('once')}>Sync once</button>
      </div>
      {schedule === 'keep' && <label className="row"><span>Check</span>
        <select value={interval} onChange={e => setInterval(Number(e.target.value))}>
          {syncIntervals.map(opt => <option key={opt.seconds} value={opt.seconds}>{opt.label}</option>)}
        </select>
      </label>}
      <p className="settings-muted">Next you’ll see what will change before anything is sent</p>
      <div className="settings-sheet-actions">
        <button type="button" className="quiet" onClick={() => { setError(''); setStep('folder'); }}>Back</button>
        <span className="space"/>
        <button type="button" className="primary" disabled={busy} onClick={() => void runPreview()}>{busy ? 'Checking…' : 'Preview changes'}</button>
      </div>
    </div>}

    {step === 'preview' && preview && <div className="stack">
      <div className="settings-summary-rows">
        <div className="row"><span>Folder</span><strong className="folder" title={folder.trim()}><bdi>{clean(baseName(folder.trim()))}</bdi></strong></div>
        <div className="row"><span>To</span><strong><bdi>{deviceName}</bdi> ({clean(folderName.trim())})</strong></div>
        <div className="row"><span>Mode</span><span>{schedule === 'keep' ? intervalLabel(interval) : 'Sync once'}</span></div>
        <div className="row"><span>To transfer</span><span>{size(preview.bytes)}</span></div>
      </div>
      {preview.error && <p role="alert" className="error">{syncErrorWords(preview.error)}</p>}
      <SyncFileList files={preview.files}/>
      <div className="settings-sheet-actions">
        <button type="button" className="quiet" onClick={() => { setError(''); setStep('mode'); }}>Back</button>
        <span className="space"/>
        <button type="button" className="primary" disabled={busy} onClick={() => void startSync()}>{busy ? 'Starting…' : 'Start'}</button>
      </div>
    </div>}
  </Sheet>;
}

function SyncFileList({files}: {files: SyncFile[]}) {
  if (!files.length) return <p className="settings-muted">No files will change</p>;
  return <ul className="settings-file-list" aria-label="Files in preview">
    {files.slice(0, 40).map((f, i) => <li key={f.path + '-' + i}>
      <span className="cut"><bdi>{clean(f.path)}</bdi></span>
      <small>{clean(f.status)} · {size(f.bytes)}</small>
    </li>)}
    {files.length > 40 && <li><small>+{files.length - 40} more files</small></li>}
  </ul>;
}

export function WatchDetailSheet({watch, displayDevice, onChanged, onClose}: {
  watch: SyncWatch, displayDevice: string, onChanged: (message: string) => void, onClose: () => void,
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [result, setResult] = useState<{preview: boolean, data: SyncResult}>();

  const runPreview = async () => {
    setBusy(true); setError(''); setNotice(''); setResult(undefined);
    try {
      const data = await syncApi().RunSync(watch.peer, watch.grant, watch.source, true);
      setResult({preview: true, data});
      setNotice('Preview ready. Nothing was written');
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const applyNow = async () => {
    const ok = window.confirm(
      `Apply sync from ${watch.source} to ${watch.peer} using shared folder ${watch.grant}? Files will be written on the other device and existing files may be replaced according to its conflict setting.`
    );
    if (!ok) return;
    setBusy(true); setError(''); setNotice(''); setResult(undefined);
    try {
      const data = await syncApi().RunSync(watch.peer, watch.grant, watch.source, false);
      setResult({preview: false, data});
      setNotice('Sync complete');
      onChanged('Sync complete');
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const action = async (act: 'pause' | 'resume' | 'remove') => {
    if (act === 'remove' && !window.confirm(`Stop syncing ${baseName(watch.source)} to ${displayDevice}? Scheduled checks for this folder will stop.`)) return;
    setBusy(true); setError(''); setNotice('');
    try {
      await syncApi().SyncWatchAction(watch.id, act);
      onChanged(act === 'pause' ? 'Sync paused' : act === 'resume' ? 'Sync resumed' : 'Sync removed');
      if (act === 'remove') onClose();
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  return <Sheet title={clean(baseName(watch.source))} onClose={onClose} error={error}>
    <div className="settings-summary-rows">
      <div className="row"><span>Device</span><span><bdi>{displayDevice}</bdi></span></div>
      <div className="row"><span>Shared name</span><span><bdi>{clean(watch.grant)}</bdi></span></div>
      <div className="row"><span>Folder</span><small className="settings-path" title={watch.source}><bdi>{clean(watch.source)}</bdi></small></div>
      <div className="row"><span>Status</span><span>{syncStatusWords(watch)}</span></div>
      <div className="row"><span>Schedule</span><span>{intervalLabel(watch.interval_seconds)}</span></div>
      <div className="row"><span>Last synced</span><span>{formatSyncStamp(watch.last_ok)}</span></div>
      <div className="row"><span>Next check</span><span>{watch.paused ? 'Paused' : formatSyncStamp(watch.next)}</span></div>
      {watch.failures > 0 && <div className="row"><span>Failed tries</span><span>{watch.failures}</span></div>}
    </div>
    {watch.last_error && <p role="alert" className="error">{syncErrorWords(watch.last_error)}</p>}
    {notice && <p role="status" className="settings-muted">{notice}</p>}
    {result && <div className="stack">
      <small>{result.preview ? 'Preview' : 'Applied'} · {size(result.data.bytes)}</small>
      {result.data.error && <p role="alert" className="error">{syncErrorWords(result.data.error)}</p>}
      <SyncFileList files={result.data.files}/>
    </div>}
    <div className="stack">
      <div className="pair">
        <button type="button" disabled={busy} onClick={() => void runPreview()}>Preview changes</button>
        <button type="button" className="primary" disabled={busy} onClick={() => void applyNow()}>Sync now</button>
      </div>
      <div className="pair">
        <button type="button" disabled={busy} onClick={() => void action(watch.paused ? 'resume' : 'pause')}>{watch.paused ? 'Resume' : 'Pause'}</button>
        <button type="button" className="link danger" disabled={busy} onClick={() => void action('remove')}>Remove</button>
      </div>
    </div>
  </Sheet>;
}

export function GrantDetailSheet({grant, displayDevice, onChanged, onClose}: {
  grant: SyncGrant, displayDevice: string, onChanged: (message: string) => void, onClose: () => void,
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const revoke = async () => {
    if (!window.confirm(`Stop letting ${displayDevice} sync into ${grant.name}? That device will stop accepting syncs for this folder.`)) return;
    setBusy(true); setError('');
    try {
      await syncApi().RevokeSyncGrant(grant.name);
      onChanged(`Stopped sharing ${grant.name}`);
      onClose();
    } catch (e) {
      setError(syncErrorWords(e));
    } finally {
      setBusy(false);
    }
  };

  return <Sheet title={clean(grant.name)} onClose={onClose} error={error}>
    <div className="settings-summary-rows">
      <div className="row"><span>Direction</span><span>Saved on this device</span></div>
      <div className="row"><span>Device</span><span><bdi>{displayDevice}</bdi></span></div>
      <div className="row"><span>Folder</span><small className="settings-path" title={grant.root}><bdi>{clean(grant.root)}</bdi></small></div>
      {grant.revision && <div className="row"><span>Revision</span><small>{clean(grant.revision)}</small></div>}
    </div>
    <p className="settings-muted"><bdi>{displayDevice}</bdi> can sync files into this folder</p>
    <button type="button" className="link danger" disabled={busy} onClick={() => void revoke()}>{busy ? 'Removing…' : 'Stop sharing folder'}</button>
  </Sheet>;
}
