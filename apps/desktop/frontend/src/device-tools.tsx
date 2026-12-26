import {useCallback, useEffect, useState} from 'react';
import './settings.css';
import {Confirm, GrantDetailSheet, SyncFlowSheet, SyncIcon, WatchDetailSheet, matchesPerson, personDisplay, syncStatusWords, useSyncData, type SyncGrant, type SyncWatch} from './sync';
import {Icon, Sheet, Switch, api, baseName, clean, type Person} from './ui';

export type DeviceToolsProps = {person: Person, run: (f: () => Promise<unknown>) => void};

type Permissions = {files: boolean, text: boolean, clipboard: boolean};
type PeerInfo = {name: string, fingerprint: string, permissions?: Permissions};
type Snapshot = {peers: PeerInfo[] | null};
type ReceivingConfig = {per_peer: Record<string, {receiving_dir: string}>};
type TailscaleGrant = {peer: string, fingerprint: string, enabled: boolean};
type TailscaleInventory = {available: boolean};

type DeviceToolsAPI = {
  Snapshot(): Promise<Snapshot>;
  SetPeerPermissions(name: string, fingerprint: string, p: Permissions): Promise<void>;
  GetConfig(): Promise<ReceivingConfig>;
  UpdateConfig(partialJson: string): Promise<void>;
  ChooseFolder(): Promise<string>;
  TailscaleCandidates(): Promise<TailscaleInventory>;
  TailscaleGrants(): Promise<TailscaleGrant[]>;
  SetTailscaleGrant(peer: string, pin: string, enabled: boolean): Promise<TailscaleGrant>;
};
const toolsApi = () => api() as unknown as DeviceToolsAPI;

function permissionsSummary(p: Permissions) {
  const parts: string[] = [];
  if (p.files) parts.push('Files');
  if (p.text) parts.push('text');
  if (p.clipboard) parts.push('clipboard');
  if (!parts.length) return 'Nothing';
  const joined = parts.join(', ');
  return joined[0]!.toUpperCase() + joined.slice(1);
}

// Folders kept in sync with this one device.
export function DeviceSync({person}: DeviceToolsProps) {
  const {grants, watches, refresh} = useSyncData();
  const [adding, setAdding] = useState(false);
  const [detailWatch, setDetailWatch] = useState<SyncWatch>();
  const [detailGrant, setDetailGrant] = useState<SyncGrant>();

  const deviceWatches = watches.filter(w => matchesPerson(w, person));
  const deviceGrants = grants.filter(g => matchesPerson(g, person));
  const label = personDisplay(person);

  return <div className="device-sync">
    <h2>Kept in sync</h2>
    {deviceWatches.map(w => (
      <button key={w.id} type="button" className="folder-row" onClick={() => setDetailWatch(w)}>
        <span className="folder-icon"><SyncIcon size={16}/></span>
        <span className="folder-text">
          <strong><bdi>{clean(baseName(w.source))}</bdi></strong>
          <small className={w.last_error ? 'error' : undefined}>{syncStatusWords(w)}</small>
        </span>
      </button>
    ))}
    {deviceGrants.map(g => (
      <button key={'grant-' + g.name} type="button" className="folder-row" onClick={() => setDetailGrant(g)}>
        <span className="folder-icon"><Icon name="folder" size={16}/></span>
        <span className="folder-text">
          <strong><bdi>{clean(g.name)}</bdi></strong>
          <small>Saving into <bdi>{clean(baseName(g.root))}</bdi></small>
        </span>
      </button>
    ))}
    <button type="button" className="sync-add" onClick={() => setAdding(true)}>Add folder</button>

    {adding && <SyncFlowSheet
      people={[person]}
      initialPerson={person}
      grants={grants}
      onDone={() => { setAdding(false); void refresh(); }}
      onClose={() => setAdding(false)}
    />}
    {detailWatch && <WatchDetailSheet
      watch={detailWatch}
      displayDevice={label}
      onChanged={() => { void refresh(); }}
      onClose={() => setDetailWatch(undefined)}
    />}
    {detailGrant && <GrantDetailSheet
      grant={detailGrant}
      displayDevice={label}
      onChanged={() => { void refresh(); }}
      onClose={() => setDetailGrant(undefined)}
    />}
  </div>;
}

// Per-device receiving folder, content permissions, and optional Tailscale suggestions.
export function DeviceAccess({person, run}: DeviceToolsProps) {
  const [peerDir, setPeerDir] = useState('');
  const [perms, setPerms] = useState<Permissions>({files: true, text: true, clipboard: true});
  const [tailscaleAvailable, setTailscaleAvailable] = useState(false);
  const [tailscaleGrant, setTailscaleGrant] = useState<TailscaleGrant>();
  const [sheet, setSheet] = useState<'' | 'folder' | 'perms' | 'tailscale'>('');
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    const b = toolsApi();
    try {
      const cfg = await b.GetConfig();
      setPeerDir(cfg.per_peer?.[person.name]?.receiving_dir || '');
    } catch { /* unavailable */ }
    try {
      const snap = await b.Snapshot();
      const found = snap.peers?.find(p => p.fingerprint === person.fingerprint || p.name === person.name);
      if (found?.permissions) setPerms(found.permissions);
    } catch { /* unavailable */ }
    try {
      const [inv, grants] = await Promise.all([b.TailscaleCandidates(), b.TailscaleGrants()]);
      setTailscaleAvailable(!!inv?.available);
      setTailscaleGrant((grants || []).find(g => g.peer === person.name && g.fingerprint === person.fingerprint));
    } catch {
      setTailscaleAvailable(false);
      setTailscaleGrant(undefined);
    }
  }, [person.name, person.fingerprint]);

  useEffect(() => { void load(); }, [load]);

  const setDir = (dir: string) => run(async () => {
    setError('');
    await toolsApi().UpdateConfig(JSON.stringify({per_peer: {[person.name]: {receiving_dir: dir}}}));
    setPeerDir(dir);
    setSheet('');
  });

  const chooseDir = () => {
    void (async () => {
      try {
        const picked = await toolsApi().ChooseFolder();
        if (picked) setDir(picked);
      } catch {
        setError('Could not choose a folder');
      }
    })();
  };

  const togglePerm = (key: keyof Permissions, value: boolean) => {
    const next = {...perms, [key]: value};
    setPerms(next);
    run(async () => {
      try {
        await toolsApi().SetPeerPermissions(person.name, person.fingerprint, next);
      } catch (e) {
        setPerms(perms);
        setError('Couldn’t save that change. Try again.');
        throw e;
      }
    });
  };

  const setTailscale = (enabled: boolean) => run(async () => {
    const receipt = await toolsApi().SetTailscaleGrant(person.name, person.fingerprint, enabled);
    setTailscaleGrant(receipt);
    setSheet('');
  });

  const showTailscale = !!tailscaleGrant && (tailscaleAvailable || tailscaleGrant.enabled);

  return <div className="device-access">
    <button type="button" className="access-row" onClick={() => { setError(''); setSheet('folder'); }}>
      <span>Save its files to</span>
      <span className="val" title={clean(peerDir)}>{peerDir ? <bdi>{clean(baseName(peerDir))}</bdi> : 'Default'}</span>
    </button>
    <button type="button" className="access-row" onClick={() => { setError(''); setSheet('perms'); }}>
      <span>It can send</span>
      <span className="val">{permissionsSummary(perms)}</span>
    </button>
    {showTailscale && <Switch label="Let it see my Tailscale devices" on={tailscaleGrant.enabled} onChange={on => on ? setSheet('tailscale') : setTailscale(false)}/>}

    {sheet === 'folder' && <Sheet title="Save its files to" onClose={() => setSheet('')} error={error}>
      <p className="hint">{peerDir ? <bdi>{clean(peerDir)}</bdi> : 'Using your default folder'}</p>
      <div className="stack">
        <button type="button" className="primary" onClick={chooseDir}>Choose folder</button>
        {peerDir && <button type="button" className="quiet" onClick={() => setDir('')}>Use default</button>}
      </div>
    </Sheet>}

    {sheet === 'perms' && <Sheet title="It can send" onClose={() => setSheet('')} error={error}>
      <div className="rows">
        <Switch label="Files and folders" on={perms.files} onChange={on => togglePerm('files', on)}/>
        <Switch label="Text and links" on={perms.text} onChange={on => togglePerm('text', on)}/>
        <Switch label="Clipboard" on={perms.clipboard} onChange={on => togglePerm('clipboard', on)}/>
      </div>
    </Sheet>}

    {sheet === 'tailscale' && <Confirm
      title="Share your Tailscale devices?"
      body={`${personDisplay(person)} will see their names and addresses until MeDrop restarts.`}
      action="Share"
      onConfirm={() => setTailscale(true)}
      onCancel={() => setSheet('')}
    />}
  </div>;
}
