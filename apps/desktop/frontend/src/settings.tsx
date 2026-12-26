import {useCallback, useEffect, useRef, useState} from 'react';
import './settings.css';
import {Confirm, GrantDetailSheet, SyncAskSheet, SyncFlowSheet, SyncIcon, WatchDetailSheet, personDisplay, syncStatusWords, useSyncData, type SyncAsk, type SyncGrant, type SyncWatch} from './sync';
import {Icon, Mark, NOTIFY, Switch, THEME, api, baseName, clean, errorText, isTextField, size, store, when, type HomeView} from './ui';

export type SettingsSection = 'general' | 'receiving' | 'sync' | 'connection' | 'about';
export type SettingsProps = {
  home: HomeView;
  section?: SettingsSection;
  error?: string;
  run: (f: () => Promise<unknown>) => void;
  onBack: () => void;
  onNotificationsChange: (on: boolean) => void;
};

type SelfWithChosen = HomeView['self'] & {picture_chosen?: boolean};
type HomeWithSyncAsks = HomeView & {sync_asks?: SyncAsk[]};

type ReceivingConfig = {
  receiving: {conflict_policy: string, default_dir: string, preserve_times: boolean};
  per_peer: Record<string, {receiving_dir: string}>;
};
type ArchivedReceipt = {
  transfer_key: string, digest: string, name: string, kind: string, sender: string, size_bytes: string, received: string,
};
type PrivateInterface = {name: string, address: string, vpn: boolean};
type TailscaleInventory = {available: boolean, candidates: unknown[], message: string};
type Diagnostics = {app_version: string, daemon_reachable: boolean, daemon_version?: string};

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
  OpenWebsite?(): Promise<void>;
};
const extraApi = () => api() as unknown as ExtraAPI;

const SECTIONS: {id: SettingsSection, label: string}[] = [
  {id: 'general', label: 'General'},
  {id: 'receiving', label: 'Receiving'},
  {id: 'sync', label: 'Sync folders'},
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

const WEBSITE_LABEL = 'moneytosms.github.io/MeDrop';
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
  const [login, setLogin] = useState<{supported: boolean, installed: boolean}>();
  const [loginConfirm, setLoginConfirm] = useState<boolean>();
  const [menu, setMenu] = useState<{supported: boolean, installed: boolean}>();
  const [notify, setNotify] = useState(store.get(NOTIFY) !== '0');
  const [theme, setTheme] = useState(() => document.documentElement.dataset.theme || 'system');
  const renameInput = useRef<HTMLInputElement>(null);
  const pictureChosen = !!(home.self as SelfWithChosen).picture_chosen;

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

  const applyLogin = (on: boolean) => {
    setLoginConfirm(undefined);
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

  return <div className="s-body">
    <div className="s-self">
      <div className="s-frame" aria-hidden="true">
        <div className="s-screen">
          {picture ? <img src={picture} alt=""/> : <Mark size={28}/>}
        </div>
      </div>
      <div className="s-self-info">
        {renaming ? <form className="s-rename" onSubmit={e => { e.preventDefault(); submitName(); }}>
          <input ref={renameInput} aria-label="Device name" value={draftName} maxLength={64} onChange={e => setDraftName(e.target.value)}
            onKeyDown={e => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setRenaming(false); } }}/>
          <button type="submit" className="primary">Save</button>
          <button type="button" className="quiet" onClick={() => setRenaming(false)}>Cancel</button>
        </form> : <>
          <div className="s-self-name">
            <h2><bdi>{clean(home.self.name)}</bdi></h2>
            <button type="button" className="icon" aria-label="Rename this device" onClick={() => { setDraftName(home.self.name); setRenaming(true); }}>
              <PencilIcon/>
            </button>
          </div>
          <p className="hint">How others see this device</p>
        </>}
        <div className="s-inline">
          <button type="button" onClick={() => run(() => api().ChooseMyPicture())}>Change picture</button>
          {pictureChosen && <button type="button" className="link" onClick={() => run(() => api().ResetMyPicture())}>Use my wallpaper</button>}
        </div>
      </div>
    </div>

    <div className="rows s-rows">
      <Switch label="Receiving" on={home.listening.on || !!home.listening.fixed} disabled={home.listening.fixed} onChange={on => run(() => api().SetReceiving(on))}/>
      <div className="row">
        <span>Save to</span>
        <button type="button" className="link folder" title={clean(home.folder)} onClick={() => run(() => api().ChooseSaveFolder())}>
          {home.folder ? <bdi>{clean(baseName(home.folder))}</bdi> : 'Choose'}
        </button>
      </div>
      <Switch label="Show my wallpaper to my devices" on={home.self.picture_shared !== false} onChange={on => run(() => api().SetWallpaperSharing(on))}/>
      <Switch label="Notifications" on={notify} onChange={on => { setNotify(on); store.set(NOTIFY, on ? '1' : '0'); onNotificationsChange(on); }}/>
      {login?.supported && <Switch label="Open at login" on={login.installed} onChange={on => setLoginConfirm(on)}/>}
      {menu?.supported && typeof api().SetShareMenu === 'function' && <Switch label="Right-click menu" on={menu.installed} onChange={on => run(async () => { await api().SetShareMenu!(on); setMenu(await api().GetShareMenu!()); })}/>}
      <div className="row">
        <span>Appearance</span>
        <div className="segments s-segs" role="group" aria-label="Appearance">
          {(['system', 'light', 'dark'] as const).map(opt => (
            <button key={opt} type="button" aria-pressed={theme === opt} onClick={() => setAppearance(opt)}>
              {opt === 'system' ? 'System' : opt === 'light' ? 'Light' : 'Dark'}
            </button>
          ))}
        </div>
      </div>
    </div>

    {loginConfirm !== undefined && <Confirm
      title={loginConfirm ? 'Open at login?' : 'Stop opening at login?'}
      body={loginConfirm ? 'MeDrop will open when you sign in.' : 'MeDrop will no longer open when you sign in.'}
      action={loginConfirm ? 'Turn on' : 'Turn off'}
      onConfirm={() => applyLogin(loginConfirm)}
      onCancel={() => setLoginConfirm(undefined)}
    />}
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
        void loadHidden();
      }
    } catch {
      setHiddenError('Could not restore that item');
    } finally {
      setHiddenBusy(false);
    }
  };

  const policy = config?.receiving.conflict_policy || 'rename';
  const knownPolicy = CONFLICT_LABELS.some(c => c.value === policy);

  return <div className="s-body">
    <div className="s-block">
      {configError && <p role="alert" className="error">{configError}</p>}
      <div className="rows s-rows">
        <div className="row">
          <label htmlFor="conflict-policy">If a file already exists</label>
          <select id="conflict-policy" value={policy} disabled={!config || busy} onChange={e => void updateReceiving({conflict_policy: e.target.value})}>
            {CONFLICT_LABELS.map(opt => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
            {!knownPolicy && <option value={policy}>{policy}</option>}
          </select>
        </div>
        {config && <Switch label="Keep file dates" on={!!config.receiving.preserve_times} disabled={busy} onChange={on => void updateReceiving({preserve_times: on})}/>}
      </div>
    </div>

    <div className="s-block">
      <h2>Hidden items</h2>
      {hiddenError && <p role="alert" className="error">{hiddenError}</p>}
      {hiddenNotice && <p role="status" className="hint">{hiddenNotice}</p>}
      {hidden && hidden.length === 0 && <p className="hint s-empty">No hidden items</p>}
      {hidden && hidden.length > 0 && <div className="rows s-rows">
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

function SyncSection({home, run}: {home: HomeView, run: (f: () => Promise<unknown>) => void}) {
  const {grants, watches, loaded, error, refresh} = useSyncData();
  const [notice, setNotice] = useState('');
  const [flowOpen, setFlowOpen] = useState(false);
  const [detailWatch, setDetailWatch] = useState<SyncWatch>();
  const [detailGrant, setDetailGrant] = useState<SyncGrant>();
  const [openAsk, setOpenAsk] = useState<SyncAsk>();
  const asks = (home as HomeWithSyncAsks).sync_asks || [];

  const deviceLabel = (peer: string, pin?: string) => {
    const match = home.people.find(p => (pin && p.fingerprint === pin) || p.name === peer);
    return match ? personDisplay(match) : clean(peer);
  };

  const onChanged = (msg: string) => { setNotice(msg); void refresh(); };
  const total = watches.length + grants.length;

  return <div className="s-body">
    {asks.length > 0 && <div className="s-block">
      <h2>Waiting requests</h2>
      <div className="rows s-rows">
        {asks.map(ask => (
          <button key={ask.id} type="button" className="folder-row" onClick={() => setOpenAsk(ask)}>
            <span className="folder-icon"><SyncIcon size={18}/></span>
            <span className="folder-text">
              <strong><bdi>{clean(ask.name)}</bdi></strong>
              <small><bdi>{clean(ask.label || ask.peer)}</bdi> wants to sync here</small>
            </span>
          </button>
        ))}
      </div>
    </div>}

    <div className="s-block">
      <div className="s-head">
        <h2>Synced folders</h2>
        <button type="button" className="primary" onClick={() => setFlowOpen(true)}>Sync a folder</button>
      </div>
      {error && <p role="alert" className="error">{error}</p>}
      {notice && <p role="status" className="hint">{notice}</p>}
      {loaded && total === 0 && !error && <p className="hint s-empty">No folders synced yet</p>}
      {total > 0 && <div className="rows s-rows">
        {watches.map(w => (
          <button key={w.id} type="button" className="folder-row" onClick={() => setDetailWatch(w)}>
            <span className="folder-icon"><SyncIcon size={18}/></span>
            <span className="folder-text">
              <strong><bdi>{clean(baseName(w.source))}</bdi></strong>
              <small className={w.last_error ? 'error' : undefined}><bdi>{deviceLabel(w.peer, w.fingerprint)}</bdi> · {syncStatusWords(w)}</small>
            </span>
          </button>
        ))}
        {grants.map(g => (
          <button key={'grant-' + g.name} type="button" className="folder-row" onClick={() => setDetailGrant(g)}>
            <span className="folder-icon"><Icon name="folder" size={18}/></span>
            <span className="folder-text">
              <strong><bdi>{clean(g.name)}</bdi></strong>
              <small><bdi>{deviceLabel(g.peer, g.fingerprint)}</bdi> · Saving into <bdi>{clean(baseName(g.root))}</bdi></small>
            </span>
          </button>
        ))}
      </div>}
    </div>

    {openAsk && <SyncAskSheet ask={openAsk} run={run} onClose={() => { setOpenAsk(undefined); void refresh(); }}/>}
    {flowOpen && <SyncFlowSheet people={home.people} grants={grants} onDone={msg => { setFlowOpen(false); onChanged(msg); }} onClose={() => setFlowOpen(false)}/>}
    {detailWatch && <WatchDetailSheet watch={detailWatch} displayDevice={deviceLabel(detailWatch.peer, detailWatch.fingerprint)} onChanged={onChanged} onClose={() => setDetailWatch(undefined)}/>}
    {detailGrant && <GrantDetailSheet grant={detailGrant} displayDevice={deviceLabel(detailGrant.peer, detailGrant.fingerprint)} onChanged={onChanged} onClose={() => setDetailGrant(undefined)}/>}
  </div>;
}

function ConnectionSection({home, run}: {home: HomeView, run: (f: () => Promise<unknown>) => void}) {
  const [ifaces, setIfaces] = useState<PrivateInterface[]>([]);
  const [tailscale, setTailscale] = useState<TailscaleInventory>();
  const [diag, setDiag] = useState<Diagnostics>();
  const [canStart, setCanStart] = useState(false);
  const [mode, setMode] = useState<'auto' | 'custom'>('auto');
  const [selectedIP, setSelectedIP] = useState('');
  const [port, setPort] = useState('49821');
  const [busy, setBusy] = useState(false);
  const [confirmAuto, setConfirmAuto] = useState(false);
  const [connError, setConnError] = useState('');
  const [connNotice, setConnNotice] = useState('');
  const [copied, setCopied] = useState(false);

  const checkAll = useCallback(async () => {
    setBusy(true); setConnError('');
    try {
      const [list, ts, d, cs] = await Promise.all([
        extraApi().PrivateInterfaces().catch(() => []),
        extraApi().TailscaleCandidates().catch(() => undefined),
        extraApi().Diagnostics().catch(() => undefined),
        extraApi().CanStartDaemon().catch(() => false),
      ]);
      const next = Array.isArray(list) ? list : [];
      setIfaces(next);
      setSelectedIP(cur => next.some(i => i.address === cur) ? cur : (next[0]?.address || ''));
      setTailscale(ts);
      setDiag(d);
      setCanStart(!!cs);
    } finally {
      setBusy(false);
    }
  }, []);

  useEffect(() => { void checkAll(); }, [checkAll]);

  const applyCustom = async () => {
    const p = Number(port);
    if (!selectedIP || !Number.isInteger(p) || p < 1 || p > 65535) {
      setConnError('Choose an address and a port between 1 and 65535');
      return;
    }
    const addr = selectedIP.includes(':') ? `[${selectedIP}]:${p}` : `${selectedIP}:${p}`;
    setConnError(''); setConnNotice('');
    try {
      const started = await extraApi().StartPrivateDaemon(addr);
      if (started) { setConnNotice('Address updated'); void checkAll(); }
    } catch (e) {
      setConnError(errorText(e));
    }
  };

  const applyAuto = async () => {
    setConfirmAuto(false);
    setConnError(''); setConnNotice('');
    try {
      await extraApi().StartLocalDaemon();
      setConnNotice('Using automatic connection');
      void checkAll();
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
  const receivingOn = home.listening.on || !!home.listening.fixed;
  const engineDown = diag && !diag.daemon_reachable;
  const formattedCode = home.self.fingerprint.match(/.{1,4}/g)?.join(' ') || home.self.fingerprint;

  return <div className="s-body">
    <div className="s-block">
      <div className="rows s-rows">
        {engineDown && <div className="row">
          <span>MeDrop engine</span>
          <button type="button" className="link" onClick={() => run(() => api().RestartEngine())}>Restart</button>
        </div>}
        <div className="row">
          <span>Wi-Fi</span>
          <span className="s-status" data-ready={wifiReady || undefined}><span className="s-dot" aria-hidden="true"/>{wifiReady ? 'Connected' : 'Not connected'}</span>
        </div>
        <div className="row">
          <span>Tailscale</span>
          <span className="s-status" data-ready={tailscaleReady || undefined}><span className="s-dot" aria-hidden="true"/>{tailscaleReady ? 'Connected' : tailscale ? 'Not connected' : 'Not installed'}</span>
        </div>
        <div className="row">
          <span>Receiving</span>
          {receivingOn
            ? <span className="s-status" data-ready><span className="s-dot" aria-hidden="true"/>On</span>
            : <button type="button" className="link" onClick={() => run(() => api().SetReceiving(true))}>Turn on</button>}
        </div>
      </div>
      <div className="s-inline">
        <button type="button" className="quiet" disabled={busy} onClick={() => void checkAll()}>{busy ? 'Checking…' : 'Check again'}</button>
      </div>
    </div>

    <div className="s-block">
      <h2>Address</h2>
      <div className="rows s-rows">
        <label className="s-choice">
          <input className="s-radio" type="radio" name="conn-mode" checked={mode === 'auto'} onChange={() => setMode('auto')}/>
          <span>Automatic<small>MeDrop picks the best connection</small></span>
        </label>
        <label className="s-choice">
          <input className="s-radio" type="radio" name="conn-mode" checked={mode === 'custom'} onChange={() => setMode('custom')}/>
          <span>Chosen address<small>Listen only on one network address</small></span>
        </label>
      </div>
      {mode === 'custom' && <div className="s-inline">
        <select aria-label="Network address" value={selectedIP} onChange={e => setSelectedIP(e.target.value)}>
          {ifaces.length === 0 && <option value="">No addresses found</option>}
          {ifaces.map(i => <option key={i.address} value={i.address}>{i.name} · {i.address}{i.vpn ? ' (Tailscale)' : ''}</option>)}
        </select>
        <input aria-label="Port" className="s-port" type="number" min={1} max={65535} value={port} onChange={e => setPort(e.target.value)}/>
        <button type="button" disabled={!canStart || !selectedIP} onClick={() => void applyCustom()}>Use address</button>
      </div>}
      {mode === 'auto' && !home.listening.reachable && canStart && <div className="s-inline">
        <button type="button" onClick={() => setConfirmAuto(true)}>Use automatic</button>
      </div>}
      {connError && <p role="alert" className="error">{connError}</p>}
      {connNotice && <p role="status" className="hint">{connNotice}</p>}
    </div>

    <div className="s-block">
      <div className="s-head">
        <h2>Security code</h2>
        <button type="button" className="link" onClick={copyCode}>{copied ? 'Copied' : 'Copy'}</button>
      </div>
      <code className="s-code">{formattedCode}</code>
    </div>

    <div className="rows s-rows">
      <div className="row">
        <span>Restart MeDrop</span>
        <button type="button" onClick={() => run(() => api().RestartEngine())}>Restart</button>
      </div>
    </div>

    {confirmAuto && <Confirm
      title="Use automatic connection?"
      body="MeDrop will pick the best network connection for you."
      action="Use automatic"
      onConfirm={() => void applyAuto()}
      onCancel={() => setConfirmAuto(false)}
    />}
  </div>;
}

function AboutSection({run}: {run: (f: () => Promise<unknown>) => void}) {
  const [diag, setDiag] = useState<Diagnostics>();
  const [showQuit, setShowQuit] = useState(false);

  useEffect(() => {
    let live = true;
    void extraApi().Diagnostics().then(d => { if (live) setDiag(d); }).catch(() => {});
    void api().CanQuit?.().then(yes => { if (live) setShowQuit(yes); }).catch(() => {});
    return () => { live = false; };
  }, []);

  const version = diag?.app_version || '1.0.0';

  return <div className="s-body">
    <div className="s-about">
      <Mark size={40}/>
      <div>
        <h2>MeDrop</h2>
        <small>Share files between your devices</small>
      </div>
    </div>
    <div className="rows s-rows">
      <div className="row">
        <span>Version</span>
        <span className="val">{version}{diag?.daemon_version && diag.daemon_version !== version ? ` (${diag.daemon_version})` : ''}</span>
      </div>
      <div className="row">
        <span>Website</span>
        <button type="button" className="link" onClick={() => run(async () => { await extraApi().OpenWebsite?.(); })}>{WEBSITE_LABEL}</button>
      </div>
      <div className="row">
        <span>Licence</span>
        <span className="val">{LICENCE_NAME}</span>
      </div>
    </div>
    {showQuit && <div>
      <button type="button" className="link danger" onClick={() => { void api().Quit?.(); }}>Quit MeDrop</button>
    </div>}
  </div>;
}

export function SettingsPage({home, section: initialSection = 'general', error, run, onBack, onNotificationsChange}: SettingsProps) {
  const [active, setActive] = useState<SettingsSection>(initialSection);

  useEffect(() => { setActive(initialSection); }, [initialSection]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey || e.key !== 'Escape') return;
      if (document.querySelector('dialog[open]') || isTextField(e.target) || isTextField(document.activeElement)) return;
      e.preventDefault();
      onBack();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onBack]);

  const title = SECTIONS.find(s => s.id === active)?.label || 'Settings';

  return <div className="settings-page">
    <div className="s-shell">
      <nav className="s-nav" aria-label="Settings sections">
        <div className="s-nav-head">
          <button type="button" className="s-back" aria-label="Back" onClick={onBack}><BackIcon/></button>
          <h1>Settings</h1>
        </div>
        <div className="s-nav-list">
          {SECTIONS.map(item => (
            <button key={item.id} type="button" className="s-nav-item" aria-current={active === item.id ? 'page' : undefined} onClick={() => setActive(item.id)}>
              {item.label}
            </button>
          ))}
        </div>
      </nav>
      <main className="s-main">
        <div className="s-content">
          {active !== 'general' && active !== 'about' && <h1 className="s-title">{title}</h1>}
          {error && <p role="alert" className="error">{error}</p>}
          {active === 'general' && <GeneralSection home={home} run={run} onNotificationsChange={onNotificationsChange}/>}
          {active === 'receiving' && <ReceivingSection/>}
          {active === 'sync' && <SyncSection home={home} run={run}/>}
          {active === 'connection' && <ConnectionSection home={home} run={run}/>}
          {active === 'about' && <AboutSection run={run}/>}
        </div>
      </main>
    </div>
  </div>;
}
