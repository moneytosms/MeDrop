import {useCallback, useEffect, useRef, useState} from 'react';
import './settings.css';
import {ClipboardSection} from './clipboard';
import {GrantDetailSheet, SyncFlowSheet, SyncIcon, WatchDetailSheet, personDisplay, syncStatusWords, useSyncData, type SyncGrant, type SyncWatch} from './sync';
import {Icon, Mark, NOTIFY, Switch, THEME, api, baseName, clean, errorText, isTextField, size, store, when, type HomeView} from './ui';

export type SettingsSection = 'general' | 'receiving' | 'sync' | 'clipboard' | 'connection' | 'about';
export type SettingsProps = {
  home: HomeView;
  section?: SettingsSection;
  error?: string;
  run: (f: () => Promise<unknown>) => void;
  onBack: () => void;
  onNotificationsChange: (on: boolean) => void;
};

type ReceivingConfig = {
  receiving: {conflict_policy: string, default_dir: string, preserve_times: boolean, preserve_permissions: boolean};
  per_peer: Record<string, {receiving_dir: string}>;
};
type ArchivedReceipt = {
  transfer_key: string, digest: string, name: string, kind: string, sender: string, size_bytes: string, received: string,
};
type PrivateInterface = {name: string, address: string, vpn: boolean};
type TailscaleInventory = {available: boolean, candidates: unknown[], message: string};
type Diagnostics = {
  app_version: string, daemon_reachable: boolean, daemon_error?: string, daemon_version?: string,
  state_dir: string, os: string, arch: string,
  status: {name?: string, address?: string, fingerprint?: string, version?: string},
  peers: {name: string, address: string, endpoints?: string[], fingerprint: string}[],
  optional_tools: Record<string, boolean>,
};

type ExtraAPI = {
  GetConfig(): Promise<ReceivingConfig>;
  UpdateConfig(partialJson: string): Promise<void>;
  ArchivedInboxReceipts(): Promise<ArchivedReceipt[]>;
  RestoreInboxReceipt(key: string, digest: string): Promise<boolean>;
  PrivateInterfaces(): Promise<PrivateInterface[]>;
  TailscaleCandidates(): Promise<TailscaleInventory>;
  CanStartDaemon(): Promise<boolean>;
  StartLocalDaemon(): Promise<void>;
  StartPrivateDaemon(address: string): Promise<boolean>;
  Diagnostics(): Promise<Diagnostics>;
};
const extraApi = () => api() as unknown as ExtraAPI;

const SECTIONS: {id: SettingsSection, label: string}[] = [
  {id: 'general', label: 'General'},
  {id: 'receiving', label: 'Receiving'},
  {id: 'sync', label: 'Sync folders'},
  {id: 'clipboard', label: 'Clipboard'},
  {id: 'connection', label: 'Connection'},
  {id: 'about', label: 'About'},
];

const CONFLICT_LABELS: {value: string, label: string}[] = [
  {value: 'rename', label: 'Keep both'},
  {value: 'skip', label: 'Skip'},
  {value: 'replace', label: 'Replace'},
  {value: 'reject', label: 'Don’t accept'},
  {value: 'compare', label: 'Compare first'},
];

const WEBSITE_URL = 'https://moneytosms.github.io/MeDrop/';
const LICENCE_NAME = 'MIT';

function PencilIcon() {
  return <svg width={15} height={15} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/>
  </svg>;
}

function BackIcon() {
  return <svg width={18} height={18} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="m15 18-6-6 6-6"/>
  </svg>;
}

function GeneralSection({home, run, onNotificationsChange}: {
  home: HomeView, run: (f: () => Promise<unknown>) => void, onNotificationsChange: (on: boolean) => void,
}) {
  const [picture, setPicture] = useState('');
  const [renaming, setRenaming] = useState(false);
  const [draftName, setDraftName] = useState('');
  const [login, setLogin] = useState<{supported: boolean, installed: boolean, path?: string}>();
  const [menu, setMenu] = useState<{supported: boolean, installed: boolean}>();
  const [notify, setNotify] = useState(store.get(NOTIFY) !== '0');
  const [theme, setTheme] = useState(() => document.documentElement.dataset.theme || 'system');
  const renameInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    let live = true;
    const version = home.self.picture || '';
    if (!version || typeof api().Picture !== 'function') { setPicture(''); return; }
    void api().Picture(home.self.fingerprint, version)
      .then(url => { if (live) setPicture(url || ''); })
      .catch(() => { if (live) setPicture(''); });
    return () => { live = false; };
  }, [home.self.fingerprint, home.self.picture]);

  useEffect(() => {
    let live = true;
    void api().GetAutostart().then(v => { if (live) setLogin(v); }).catch(() => {});
    if (typeof api().GetShareMenu === 'function') {
      void api().GetShareMenu!().then(v => { if (live) setMenu(v); }).catch(() => {});
    }
    return () => { live = false; };
  }, []);

  useEffect(() => {
    if (renaming) { renameInput.current?.focus(); renameInput.current?.select(); }
  }, [renaming]);

  const submitName = () => {
    const next = clean(draftName).trim();
    setRenaming(false);
    run(() => api().SetMyName(next));
  };

  const toggleLogin = (on: boolean) => {
    const msg = on
      ? 'Open MeDrop automatically when you sign in? This only opens the window.'
      : 'Stop opening MeDrop when you sign in?';
    if (!window.confirm(msg)) return;
    run(async () => {
      await (on ? api().InstallAutostart() : api().RemoveAutostart());
      setLogin(await api().GetAutostart());
    });
  };

  const setAppearance = (next: string) => {
    setTheme(next);
    document.documentElement.dataset.theme = next;
    store.set(THEME, next);
  };

  return <div className="settings-section-body">
    <div className="settings-self">
      <div className="settings-self-frame" aria-hidden="true">
        <div className="settings-self-screen">
          {picture ? <img src={picture} alt=""/> : <Mark size={28}/>}
        </div>
      </div>
      <div className="settings-self-info">
        {renaming ? <form className="settings-rename-form" onSubmit={e => { e.preventDefault(); submitName(); }}>
          <input ref={renameInput} aria-label="Device name" value={draftName} maxLength={64} onChange={e => setDraftName(e.target.value)}
            onKeyDown={e => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setRenaming(false); } }}/>
          <button type="submit" className="primary">Save</button>
          <button type="button" className="quiet" onClick={() => setRenaming(false)}>Cancel</button>
        </form> : <>
          <div className="settings-self-name">
            <h2><bdi>{clean(home.self.name)}</bdi></h2>
            <button type="button" className="icon" aria-label="Rename this device" onClick={() => { setDraftName(home.self.name); setRenaming(true); }}>
              <PencilIcon/>
            </button>
          </div>
          <p className="settings-muted">How others see this device</p>
        </>}
        <div className="settings-self-actions">
          <button type="button" onClick={() => run(() => api().ChooseMyPicture())}>Change picture</button>
          {home.self.picture && <button type="button" className="link" onClick={() => run(() => api().ResetMyPicture())}>Reset picture</button>}
        </div>
      </div>
    </div>

    <div className="rows">
      <Switch label="Receiving" on={home.listening.on || !!home.listening.fixed} disabled={home.listening.fixed} onChange={on => run(() => api().SetReceiving(on))}/>
      <div className="row">
        <span>Save to</span>
        <button type="button" className="link folder-link" title={clean(home.folder)} onClick={() => run(() => api().ChooseSaveFolder())}>
          {home.folder ? <bdi>{clean(baseName(home.folder))}</bdi> : 'Choose'}
        </button>
      </div>
      <Switch label="Show my wallpaper to my devices" on={home.self.picture_shared !== false} onChange={on => run(() => api().SetWallpaperSharing(on))}/>
      <Switch label="Notifications" on={notify} onChange={on => { setNotify(on); store.set(NOTIFY, on ? '1' : '0'); onNotificationsChange(on); }}/>
      {login?.supported && <Switch label="Open at login" on={login.installed} onChange={toggleLogin}/>}
      {menu?.supported && typeof api().SetShareMenu === 'function' && <Switch label="Right-click menu" on={menu.installed} onChange={on => run(async () => { await api().SetShareMenu!(on); setMenu(await api().GetShareMenu!()); })}/>}
      <div className="row">
        <span>Appearance</span>
        <div className="segments" role="group" aria-label="Appearance">
          {(['system', 'light', 'dark'] as const).map(opt => (
            <button key={opt} type="button" aria-pressed={theme === opt} onClick={() => setAppearance(opt)}>
              {opt === 'system' ? 'System' : opt === 'light' ? 'Light' : 'Dark'}
            </button>
          ))}
        </div>
      </div>
    </div>
  </div>;
}

function ReceivingSection() {
  const [config, setConfig] = useState<ReceivingConfig>();
  const [configError, setConfigError] = useState('');
  const [busy, setBusy] = useState(false);
  const [hidden, setHidden] = useState<ArchivedReceipt[]>();
  const [hiddenError, setHiddenError] = useState('');
  const [hiddenNotice, setHiddenNotice] = useState('');
  const [hiddenBusy, setHiddenBusy] = useState(false);

  const loadConfig = useCallback(async () => {
    try {
      setConfig(await extraApi().GetConfig());
      setConfigError('');
    } catch {
      setConfigError('Receiving settings are unavailable');
    }
  }, []);

  const loadHidden = useCallback(async () => {
    setHiddenBusy(true); setHiddenError('');
    try {
      const items = await extraApi().ArchivedInboxReceipts();
      setHidden(Array.isArray(items) ? items : []);
    } catch {
      setHiddenError('Hidden items are unavailable');
    } finally {
      setHiddenBusy(false);
    }
  }, []);

  useEffect(() => {
    void loadConfig();
    void loadHidden();
  }, [loadConfig, loadHidden]);

  const updateReceiving = async (patch: Partial<ReceivingConfig['receiving']>) => {
    if (!config) return;
    setBusy(true); setConfigError('');
    try {
      await extraApi().UpdateConfig(JSON.stringify({receiving: patch}));
      setConfig(await extraApi().GetConfig());
    } catch {
      setConfigError('Could not save that change');
    } finally {
      setBusy(false);
    }
  };

  const restore = async (item: ArchivedReceipt) => {
    setHiddenBusy(true); setHiddenError(''); setHiddenNotice('');
    try {
      const ok = await extraApi().RestoreInboxReceipt(item.transfer_key, item.digest);
      if (ok) {
        setHidden(old => old?.filter(r => r.transfer_key !== item.transfer_key));
        setHiddenNotice('Item restored');
      } else {
        setHiddenNotice('Restore cancelled');
      }
    } catch {
      setHiddenError('Could not restore that item. Refresh to check');
    } finally {
      setHiddenBusy(false);
    }
  };

  const policy = config?.receiving.conflict_policy || 'rename';
  const knownPolicy = CONFLICT_LABELS.some(c => c.value === policy);

  return <div className="settings-section-body">
    <div className="settings-block">
      {configError && <p role="alert" className="error">{configError}</p>}
      <div className="rows">
        <div className="row">
          <label htmlFor="conflict-policy">If a file already exists</label>
          <select id="conflict-policy" value={policy} disabled={!config || busy} onChange={e => void updateReceiving({conflict_policy: e.target.value})}>
            {CONFLICT_LABELS.map(opt => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
            {!knownPolicy && <option value={policy}>{policy}</option>}
          </select>
        </div>
        {config && <>
          <Switch label="Keep file dates" on={!!config.receiving.preserve_times} disabled={busy} onChange={on => void updateReceiving({preserve_times: on})}/>
          <Switch label="Keep file permissions" on={!!config.receiving.preserve_permissions} disabled={busy} onChange={on => void updateReceiving({preserve_permissions: on})}/>
        </>}
      </div>
    </div>

    <div className="settings-block">
      <div className="settings-block-head">
        <h2>Hidden items</h2>
        <button type="button" className="link" disabled={hiddenBusy} onClick={() => void loadHidden()}>Refresh</button>
      </div>
      {hiddenError && <p role="alert" className="error">{hiddenError}</p>}
      {hiddenNotice && <p role="status" className="settings-muted">{hiddenNotice}</p>}
      {hidden && hidden.length === 0 && <p className="settings-muted settings-empty">No hidden items</p>}
      {hidden && hidden.length > 0 && <div className="rows">
        {hidden.map(item => {
          const bytes = Number(item.size_bytes);
          return <div className="row" key={item.transfer_key}>
            <span className="cut">
              <strong><bdi>{clean(item.name)}</bdi></strong>
              <small><bdi>{clean(item.sender)}</bdi>{Number.isFinite(bytes) && bytes >= 0 ? ' · ' + size(bytes) : ''} · {when(item.received)}</small>
            </span>
            <button type="button" className="link" disabled={hiddenBusy} onClick={() => void restore(item)}>Restore</button>
          </div>;
        })}
      </div>}
    </div>
  </div>;
}

function SyncSection({home}: {home: HomeView}) {
  const {grants, watches, loaded, error, refresh} = useSyncData();
  const [notice, setNotice] = useState('');
  const [flowOpen, setFlowOpen] = useState(false);
  const [detailWatch, setDetailWatch] = useState<SyncWatch>();
  const [detailGrant, setDetailGrant] = useState<SyncGrant>();

  const deviceLabel = (peer: string, pin?: string) => {
    const match = home.people.find(p => (pin && p.fingerprint === pin) || p.name === peer);
    return match ? personDisplay(match) : clean(peer);
  };

  const onChanged = (msg: string) => {
    setNotice(msg);
    void refresh();
  };

  const total = watches.length + grants.length;

  return <div className="settings-section-body">
    <div className="settings-block">
      <div className="settings-block-head">
        <h2>Synced folders</h2>
        <button type="button" className="primary" onClick={() => setFlowOpen(true)}>Sync a folder</button>
      </div>
      {error && <div className="settings-inline-actions"><p role="alert" className="error">{error}</p><button type="button" className="link" onClick={() => void refresh()}>Try again</button></div>}
      {notice && <p role="status" className="settings-muted">{notice}</p>}
      {loaded && total === 0 && !error && <p className="settings-muted settings-empty">No folders synced yet</p>}
      {total > 0 && <div className="rows">
        {watches.map(w => (
          <button key={w.id} type="button" className="settings-folder-row" onClick={() => setDetailWatch(w)}>
            <span className="settings-folder-icon"><SyncIcon size={18}/></span>
            <span className="settings-folder-text">
              <strong><bdi>{clean(baseName(w.source))}</bdi></strong>
              <small className={w.last_error ? 'error' : undefined}><bdi>{deviceLabel(w.peer, w.fingerprint)}</bdi> · {syncStatusWords(w)}</small>
            </span>
            <span className="settings-muted">Details</span>
          </button>
        ))}
        {grants.map(g => (
          <button key={'grant-' + g.name} type="button" className="settings-folder-row" onClick={() => setDetailGrant(g)}>
            <span className="settings-folder-icon"><Icon name="folder" size={18}/></span>
            <span className="settings-folder-text">
              <strong><bdi>{clean(g.name)}</bdi></strong>
              <small><bdi>{deviceLabel(g.peer, g.fingerprint)}</bdi> · Saves into <bdi>{clean(baseName(g.root))}</bdi></small>
            </span>
            <span className="settings-muted">Details</span>
          </button>
        ))}
      </div>}
    </div>

    {flowOpen && <SyncFlowSheet
      people={home.people}
      grants={grants}
      onDone={msg => { setFlowOpen(false); onChanged(msg); }}
      onClose={() => setFlowOpen(false)}
    />}
    {detailWatch && <WatchDetailSheet
      watch={detailWatch}
      displayDevice={deviceLabel(detailWatch.peer, detailWatch.fingerprint)}
      onChanged={onChanged}
      onClose={() => setDetailWatch(undefined)}
    />}
    {detailGrant && <GrantDetailSheet
      grant={detailGrant}
      displayDevice={deviceLabel(detailGrant.peer, detailGrant.fingerprint)}
      onChanged={onChanged}
      onClose={() => setDetailGrant(undefined)}
    />}
  </div>;
}

type CheckItem = {label: string, ok: boolean, detail: string};

function ConnectionSection({home, run}: {home: HomeView, run: (f: () => Promise<unknown>) => void}) {
  const [ifaces, setIfaces] = useState<PrivateInterface[]>([]);
  const [tailscale, setTailscale] = useState<TailscaleInventory>();
  const [canStart, setCanStart] = useState(false);
  const [mode, setMode] = useState<'auto' | 'custom'>('auto');
  const [selectedIP, setSelectedIP] = useState('');
  const [port, setPort] = useState('49821');
  const [diag, setDiag] = useState<Diagnostics>();
  const [diagBusy, setDiagBusy] = useState(false);
  const [connError, setConnError] = useState('');
  const [connNotice, setConnNotice] = useState('');
  const [copied, setCopied] = useState(false);

  const loadNetwork = useCallback(async () => {
    try {
      const list = await extraApi().PrivateInterfaces();
      const next = Array.isArray(list) ? list : [];
      setIfaces(next);
      setSelectedIP(cur => next.some(i => i.address === cur) ? cur : (next[0]?.address || ''));
    } catch {
      setIfaces([]);
    }
    try {
      setTailscale(await extraApi().TailscaleCandidates());
    } catch {
      setTailscale(undefined);
    }
    try {
      setCanStart(await extraApi().CanStartDaemon());
    } catch {
      setCanStart(false);
    }
  }, []);

  useEffect(() => { void loadNetwork(); }, [loadNetwork]);

  const checkConnection = async () => {
    setDiagBusy(true); setConnError('');
    try {
      setDiag(await extraApi().Diagnostics());
    } catch {
      setConnError('Could not run the connection check');
    } finally {
      setDiagBusy(false);
    }
  };

  const applyAddress = async () => {
    setConnError(''); setConnNotice('');
    if (mode === 'auto') {
      if (!window.confirm('Switch MeDrop to automatic connection?')) return;
      try {
        await extraApi().StartLocalDaemon();
        setConnNotice('Using automatic connection');
      } catch (e) {
        setConnError(errorText(e));
      }
      return;
    }
    const p = Number(port);
    if (!selectedIP || !Number.isInteger(p) || p < 1 || p > 65535) {
      setConnError('Choose an address and a port between 1 and 65535');
      return;
    }
    const addr = selectedIP.includes(':') ? `[${selectedIP}]:${p}` : `${selectedIP}:${p}`;
    try {
      const started = await extraApi().StartPrivateDaemon(addr);
      setConnNotice(started ? `Listening on ${addr}` : 'Not changed');
    } catch (e) {
      setConnError(errorText(e));
    }
  };

  const copyCode = () => run(async () => {
    await api().CopyText(home.self.fingerprint);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  });

  const wifiReady = ifaces.some(i => !i.vpn);
  const tailscaleReady = !!tailscale?.available || ifaces.some(i => i.vpn);
  const checks: CheckItem[] = diag ? [
    {
      label: 'MeDrop engine',
      ok: diag.daemon_reachable,
      detail: diag.daemon_reachable ? (diag.status.address ? `Running on ${diag.status.address}` : 'Running') : 'Not running. Try Restart MeDrop',
    },
    {
      label: 'Receiving',
      ok: home.listening.on || !!home.listening.fixed,
      detail: home.listening.on || home.listening.fixed ? 'On' : 'Turn on Receiving in General',
    },
    {
      label: 'Network',
      ok: home.listening.reachable || wifiReady || tailscaleReady,
      detail: home.listening.reachable ? 'Reachable' : (wifiReady || tailscaleReady ? 'Connected, check firewall' : 'Connect to Wi-Fi or Tailscale'),
    },
    {
      label: 'Saved devices',
      ok: true,
      detail: diag.peers.length === 0 ? 'None yet' : `${diag.peers.length} saved`,
    },
  ] : [];

  const formattedCode = home.self.fingerprint.match(/.{1,4}/g)?.join(' ') || home.self.fingerprint;

  return <div className="settings-section-body">
    <div className="settings-block">
      <h2>Address</h2>
      <div className="rows">
        <label className="settings-choice-row">
          <input className="settings-radio" type="radio" name="conn-mode" checked={mode === 'auto'} onChange={() => setMode('auto')}/>
          <span>Automatic<small>MeDrop picks the best connection</small></span>
        </label>
        <label className="settings-choice-row">
          <input className="settings-radio" type="radio" name="conn-mode" checked={mode === 'custom'} onChange={() => setMode('custom')}/>
          <span>Chosen address<small>Listen only on one network address</small></span>
        </label>
      </div>
      {mode === 'custom' && <div className="settings-conn-custom">
        <select aria-label="Network address" value={selectedIP} onChange={e => setSelectedIP(e.target.value)}>
          {ifaces.length === 0 && <option value="">No private addresses found</option>}
          {ifaces.map(i => <option key={i.address} value={i.address}>{i.name} · {i.address}{i.vpn ? ' (Tailscale)' : ''}</option>)}
        </select>
        <input aria-label="Port" type="number" min={1} max={65535} value={port} onChange={e => setPort(e.target.value)}/>
        <button type="button" disabled={!canStart || !selectedIP} onClick={() => void applyAddress()}>Use address</button>
      </div>}
      {mode === 'auto' && !home.listening.reachable && canStart && <div className="settings-inline-actions">
        <button type="button" onClick={() => void applyAddress()}>Start automatic</button>
      </div>}
      {connError && <p role="alert" className="error">{connError}</p>}
      {connNotice && <p role="status" className="settings-muted">{connNotice}</p>}
    </div>

    <div className="settings-block">
      <h2>Status</h2>
      <div className="rows">
        <div className="row">
          <span>Wi-Fi</span>
          <span className="settings-status" data-ready={wifiReady || undefined}><span className="settings-dot" aria-hidden="true"/>{wifiReady ? 'Connected' : 'Not connected'}</span>
        </div>
        <div className="row">
          <span>Tailscale</span>
          <span className="settings-status" data-ready={tailscaleReady || undefined}><span className="settings-dot" aria-hidden="true"/>{tailscaleReady ? 'Connected' : tailscale ? 'Not connected' : 'Unavailable'}</span>
        </div>
      </div>
    </div>

    <div className="settings-block">
      <div className="settings-block-head">
        <h2>Diagnostics</h2>
        <button type="button" disabled={diagBusy} onClick={() => void checkConnection()}>{diagBusy ? 'Checking…' : 'Check connection'}</button>
      </div>
      {diag && <div className="settings-diag-list" role="status">
        {checks.map(item => (
          <div className="settings-diag-row" key={item.label} data-bad={!item.ok || undefined}>
            <span className="settings-diag-icon"><Icon name={item.ok ? 'check' : 'close'} size={16}/></span>
            <div className="settings-diag-text">
              <strong>{item.label}</strong>
              <small>{item.detail}</small>
            </div>
          </div>
        ))}
      </div>}
    </div>

    <div className="settings-block">
      <div className="settings-block-head">
        <h2>This device’s security code</h2>
        <button type="button" className="link" onClick={copyCode}>{copied ? 'Copied' : 'Copy'}</button>
      </div>
      <code className="settings-code">{formattedCode}</code>
    </div>

    <div className="settings-block">
      <div className="rows">
        <div className="row">
          <span>Restart MeDrop<small>Restarts the background sharing engine</small></span>
          <button type="button" onClick={() => run(() => api().RestartEngine())}>Restart MeDrop</button>
        </div>
      </div>
    </div>
  </div>;
}

function AboutSection() {
  const [diag, setDiag] = useState<Diagnostics>();
  const [showQuit, setShowQuit] = useState(false);

  useEffect(() => {
    let live = true;
    void extraApi().Diagnostics().then(d => { if (live) setDiag(d); }).catch(() => {});
    void api().CanQuit?.().then(yes => { if (live) setShowQuit(yes); }).catch(() => {});
    return () => { live = false; };
  }, []);

  const version = diag?.app_version || '1.0.0';

  return <div className="settings-section-body">
    <div className="settings-about-head">
      <Mark size={40}/>
      <div>
        <h2>MeDrop</h2>
        <small>Share files between your devices</small>
      </div>
    </div>
    <div className="rows">
      <div className="row">
        <span>Version</span>
        <span className="settings-value">{version}{diag?.daemon_version && diag.daemon_version !== version ? ` (${diag.daemon_version})` : ''}</span>
      </div>
      <div className="row">
        <span>Website</span>
        <a className="settings-ext-link" href={WEBSITE_URL} target="_blank" rel="noreferrer">{WEBSITE_URL.replace(/^https:\/\//, '').replace(/\/$/, '')}</a>
      </div>
      <div className="row">
        <span>Licence</span>
        <span className="settings-value">{LICENCE_NAME}</span>
      </div>
    </div>
    {showQuit && <div className="settings-quit-row">
      <button type="button" className="link danger" onClick={() => { void api().Quit?.(); }}>Quit MeDrop</button>
    </div>}
  </div>;
}

export function SettingsPage({home, section: initialSection = 'general', error, run, onBack, onNotificationsChange}: SettingsProps) {
  const [active, setActive] = useState<SettingsSection>(initialSection);

  useEffect(() => {
    setActive(initialSection);
  }, [initialSection]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      if (e.key !== 'Escape') return;
      if (document.querySelector('dialog[open]')) return;
      if (isTextField(e.target) || isTextField(document.activeElement)) return;
      e.preventDefault();
      onBack();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onBack]);

  const title = SECTIONS.find(s => s.id === active)?.label || 'Settings';

  return <div className="settings-page">
    <div className="settings-shell">
      <nav className="settings-nav" aria-label="Settings sections">
        <div className="settings-nav-head">
          <button type="button" className="settings-back" aria-label="Back" onClick={onBack}><BackIcon/></button>
          <h1>Settings</h1>
        </div>
        <div className="settings-nav-list">
          {SECTIONS.map(item => (
            <button
              key={item.id}
              type="button"
              className="settings-nav-item"
              aria-current={active === item.id ? 'page' : undefined}
              onClick={() => setActive(item.id)}
            >
              {item.label}
            </button>
          ))}
        </div>
      </nav>
      <main className="settings-main">
        <div className="settings-content">
          {active !== 'general' && active !== 'about' && <h1 className="settings-section-title">{title}</h1>}
          {error && <p role="alert" className="error">{error}</p>}
          {active === 'general' && <GeneralSection home={home} run={run} onNotificationsChange={onNotificationsChange}/>}
          {active === 'receiving' && <ReceivingSection/>}
          {active === 'sync' && <SyncSection home={home}/>}
          {active === 'clipboard' && <ClipboardSection people={home.people}/>}
          {active === 'connection' && <ConnectionSection home={home} run={run}/>}
          {active === 'about' && <AboutSection/>}
        </div>
      </main>
    </div>
  </div>;
}
