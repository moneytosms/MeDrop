import {useCallback, useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent} from 'react';
import './settings.css';
import {Confirm, GrantDetailSheet, SyncAskSheet, SyncFlowSheet, SyncIcon, WatchDetailSheet, personDisplay, syncStatusWords, useSyncData, type SyncGrant, type SyncWatch} from './sync';
import {COMPUTER_KINDS, Icon, Mark, MENUBAR, NOTIFY, UPDATES, Segments, Switch, THEME, api, baseName, clean, errorText, isTextField, size, store, when, type HomeView, type Person, type SharedClipboard, type SyncAsk, type Visibility} from './ui';
import {UpdateRow} from './update';

// Kept exported so existing callers (home.tsx) stay type-compatible while the Desk redesign merges.
export type SettingsSection = 'general' | 'receiving' | 'sync' | 'connection' | 'about';
export type SettingsProps = {
  home: HomeView;
  section?: SettingsSection;
  error?: string;
  run: (f: () => Promise<unknown>) => void;
  onBack: () => void;
  onNotificationsChange: (on: boolean) => void;
};

type ReceivingConfig = {
  receiving: {conflict_policy: string, default_dir: string, preserve_times: boolean};
  per_peer: Record<string, {receiving_dir: string}>;
};
type ArchivedReceipt = {
  transfer_key: string, digest: string, name: string, kind: string, sender: string, size_bytes: string, received: string,
};
type BlockedPeer = {
  name: string, fingerprint: string, revision: string, blocked_at: string,
};
type Diagnostics = {app_version: string, daemon_reachable: boolean, daemon_version?: string};

type ExtraAPI = {
  GetConfig(): Promise<ReceivingConfig>;
  UpdateConfig(partialJson: string): Promise<void>;
  ArchivedInboxReceipts(): Promise<ArchivedReceipt[]>;
  RestoreInboxReceipt(key: string, digest: string): Promise<boolean>;
  ForgetHiddenReceipts(): Promise<void>;
  BlockedPeers?(): Promise<BlockedPeer[]>;
  UnblockPeer?(fingerprint: string, revision: string): Promise<void>;
  Diagnostics(): Promise<Diagnostics>;
  OpenWebsite?(): Promise<void>;
};
const extraApi = () => api() as unknown as ExtraAPI;

const WEBSITE_LABEL = 'moneytosms.github.io/MeDrop';
const LICENCE_NAME = 'MIT';

const CONFLICT_CHOICES: {value: string, label: string}[] = [
  {value: 'rename', label: 'Keep both'},
  {value: 'replace', label: 'Replace'},
  {value: 'skip', label: 'Skip'},
];
const LEGACY_CONFLICT_LABELS: Record<string, string> = {
  reject: 'Don’t accept',
  compare: 'Compare first',
};

const VISIBILITY_OPTIONS: {value: Visibility, title: string, desc: string}[] = [
  {value: 'everyone', title: 'Everyone nearby', desc: 'People nearby see this device. You accept each time.'},
  {value: 'mine', title: 'My devices', desc: 'Only devices you added can see it.'},
  {value: 'off', title: 'Off', desc: 'Nothing can arrive.'},
];

const APPEARANCE_OPTIONS = [
  ['system', 'System'],
  ['light', 'Light'],
  ['dark', 'Dark'],
] as const;
type Appearance = (typeof APPEARANCE_OPTIONS)[number][0];

function isNotAvailableYet(e: unknown): boolean {
  const msg = errorText(e).toLowerCase();
  return msg.includes('not available yet') || msg.includes('501') || msg.includes('not implemented');
}

function friendlyError(e: unknown, fallback: string): string {
  if (isNotAvailableYet(e)) return 'This isn’t available in this version of MeDrop yet.';
  const msg = errorText(e).toLowerCase();
  if (msg.includes('could not be reached') || msg.includes('did not respond')) {
    return 'MeDrop isn’t running right now. Try again in a moment.';
  }
  return fallback;
}

function sampleGlowColor(url: string): Promise<string> {
  return new Promise(resolve => {
    if (!url) { resolve(''); return; }
    const img = new Image();
    img.onload = () => {
      try {
        const c = document.createElement('canvas');
        c.width = 16; c.height = 16;
        const ctx = c.getContext('2d');
        if (!ctx) { resolve(''); return; }
        ctx.drawImage(img, 0, 0, 16, 16);
        const data = ctx.getImageData(0, 0, 16, 16).data;
        let r = 0, g = 0, b = 0, n = 0;
        for (let i = 0; i < data.length; i += 4) {
          if ((data[i + 3] || 0) < 16) continue;
          r += data[i] || 0;
          g += data[i + 1] || 0;
          b += data[i + 2] || 0;
          n++;
        }
        if (!n) { resolve(''); return; }
        resolve(`rgb(${Math.round(r / n)}, ${Math.round(g / n)}, ${Math.round(b / n)})`);
      } catch {
        resolve('');
      }
    };
    img.onerror = () => resolve('');
    img.src = url;
  });
}

function VisibilityScene({mode}: {mode: Visibility}) {
  if (mode === 'everyone') {
    return <div className="s-mini-scene" aria-hidden="true">
      <div className="s-mini-glow" style={{left: '6%', top: '12%', width: 58, height: 64, background: '#4f8fc4'}}/>
      <div className="s-mini-glow" style={{left: '30%', top: '16%', width: 78, height: 58, background: '#d97a55'}}/>
      <div className="s-mini-glow" style={{right: '6%', top: '12%', width: 58, height: 64, background: '#7fae82'}}/>
      <div className="s-mini-ripple"/>
      <div className="s-mini-ref s-mini-ref-ev-l" style={{background: 'linear-gradient(#4e8ec2, transparent)'}}/>
      <div className="s-mini-ref s-mini-ref-ev-r" style={{background: 'linear-gradient(#73a378, transparent)'}}/>
      <div className="s-mini-dev s-mini-ph s-mini-ph-ev s-mini-dev-side">
        <div className="s-mini-scr s-mini-scr-cool"/>
      </div>
      <div className="s-mini-dev s-mini-tb s-mini-tb-ev s-mini-dev-side">
        <div className="s-mini-scr s-mini-scr-sage"/>
      </div>
      <div className="s-mini-dev s-mini-lp s-mini-dev-primary">
        <div className="s-mini-scr s-mini-scr-warm"/>
        <div className="s-mini-base"/>
      </div>
    </div>;
  }
  if (mode === 'mine') {
    return <div className="s-mini-scene" aria-hidden="true">
      <div className="s-mini-glow" style={{left: '6%', top: '14%', width: 56, height: 62, background: '#4f8fc4'}}/>
      <div className="s-mini-glow" style={{left: '28%', top: '18%', width: 76, height: 58, background: '#d97a55'}}/>
      <div className="s-mini-ref s-mini-ref-mine" style={{background: 'linear-gradient(#4e8ec2, transparent)'}}/>
      <div className="s-mini-dev s-mini-tb s-mini-tb-mine s-mini-dev-dim" data-dim>
        <div className="s-mini-scr s-mini-scr-dark"/>
      </div>
      <div className="s-mini-dev s-mini-ph s-mini-ph-mine s-mini-dev-side">
        <div className="s-mini-scr s-mini-scr-cool"/>
      </div>
      <div className="s-mini-dev s-mini-lp s-mini-lp-left s-mini-dev-primary">
        <div className="s-mini-scr s-mini-scr-warm"/>
        <div className="s-mini-base"/>
      </div>
    </div>;
  }
  return <div className="s-mini-scene" aria-hidden="true">
    <div className="s-mini-dev s-mini-lp s-mini-dev-off">
      <div className="s-mini-scr s-mini-scr-dark"/>
      <div className="s-mini-base"/>
    </div>
  </div>;
}

function SettingRow({title, hint, htmlFor, error, children}: {
  title: string;
  hint?: string;
  htmlFor?: string;
  error?: string;
  children: React.ReactNode;
}) {
  const titleEl = htmlFor
    ? <label className="s-row-title" htmlFor={htmlFor}>{title}</label>
    : <span className="s-row-title">{title}</span>;
  return <div className="row">
    <span className="row-label">
      {titleEl}
      {hint && <small>{hint}</small>}
      {error && <span role="alert" className="s-row-error">{error}</span>}
    </span>
    <span className="s-row-end">{children}</span>
  </div>;
}

function remoteStatus(remoteOn: boolean, remote?: HomeView['remote']): {label: string, state: 'off' | 'connecting' | 'ready' | 'blocked'} {
  if (!remoteOn) return {label: 'Off', state: 'off'};
  if (remote?.state === 'ready') return {label: 'Ready', state: 'ready'};
  if (remote?.state === 'blocked') return {label: 'This network does not allow it', state: 'blocked'};
  return {label: 'Connecting', state: 'connecting'};
}

function asAppearance(raw: string | undefined): Appearance {
  return raw === 'light' || raw === 'dark' ? raw : 'system';
}

export function SettingsPage({home, error, onBack, onNotificationsChange}: SettingsProps) {
  const [savedTick, setSavedTick] = useState(0);
  const [showSaved, setShowSaved] = useState(false);

  // 1. This device
  const [picture, setPicture] = useState('');
  const [glowColor, setGlowColor] = useState('');
  const [renaming, setRenaming] = useState(false);
  const [draftName, setDraftName] = useState('');
  const [selfError, setSelfError] = useState('');
  const renameInput = useRef<HTMLInputElement>(null);

  // 2. Who can send to me
  const serverVisibility: Visibility = home.visibility || (home.listening.on || home.listening.fixed ? 'everyone' : 'off');
  const [visibility, setVisibility] = useState<Visibility>(serverVisibility);
  const [visBusy, setVisBusy] = useState(false);
  const [visError, setVisError] = useState('');
  const [pickedMode, setPickedMode] = useState<Visibility | ''>('');
  const radioRefs = useRef<(HTMLButtonElement | null)[]>([]);

  // 3. When something arrives
  const [config, setConfig] = useState<ReceivingConfig>();
  const [configError, setConfigError] = useState('');
  const [datesError, setDatesError] = useState('');
  const [configBusy, setConfigBusy] = useState(false);
  const [folderError, setFolderError] = useState('');
  const [notify, setNotify] = useState(store.get(NOTIFY) !== '0');
  const [menuBar, setMenuBar] = useState(store.get(MENUBAR) !== '0'), [hasMenuBar, setHasMenuBar] = useState(false);
  useEffect(() => { void api().CanUseMenuBar?.().then(setHasMenuBar).catch(() => {}); }, []);
  const [updates, setUpdates] = useState(store.get(UPDATES) !== '0');

  // 4. My devices, together
  const [remoteOn, setRemoteOn] = useState(!!home.remote?.on);
  const [remoteBusy, setRemoteBusy] = useState(false);
  const [remoteError, setRemoteError] = useState('');
  const [clipboard, setClipboard] = useState<SharedClipboard>({on: false});
  const [clipboardLoaded, setClipboardLoaded] = useState(false);
  const [clipboardBusy, setClipboardBusy] = useState(false);
  const [clipboardError, setClipboardError] = useState('');
  const [wallpaperBusy, setWallpaperBusy] = useState(false);
  const [wallpaperError, setWallpaperError] = useState('');

  // 5. Folders kept the same
  const {grants, watches, loaded: syncLoaded, error: syncError, refresh: refreshSync} = useSyncData();
  const [syncNotice, setSyncNotice] = useState('');
  const [syncActionError, setSyncActionError] = useState('');
  const [flowOpen, setFlowOpen] = useState(false);
  const [detailWatch, setDetailWatch] = useState<SyncWatch>();
  const [detailGrant, setDetailGrant] = useState<SyncGrant>();
  const [openAsk, setOpenAsk] = useState<SyncAsk>();

  const pendingPictureRef = useRef<{picture: string, chosen: boolean, readyAt?: number} | null>(null);
  const pendingFolderRef = useRef<{folder: string, readyAt?: number} | null>(null);

  // 6. This app
  const [login, setLogin] = useState<{supported: boolean, installed: boolean}>();
  const [loginConfirm, setLoginConfirm] = useState<boolean>();
  const [loginError, setLoginError] = useState('');
  const [menu, setMenu] = useState<{supported: boolean, installed: boolean}>();
  const [menuError, setMenuError] = useState('');
  const [theme, setTheme] = useState<Appearance>(() => asAppearance(document.documentElement.dataset.theme));
  const [canQuit, setCanQuit] = useState(false);
  const [appError, setAppError] = useState('');

  // 7. Hidden and blocked
  const [hidden, setHidden] = useState<ArchivedReceipt[]>([]);
  const [hiddenError, setHiddenError] = useState('');
  const [hiddenNotice, setHiddenNotice] = useState('');
  const [hiddenBusy, setHiddenBusy] = useState(false);
  const [hiddenShown, setHiddenShown] = useState(20);
  const [confirmClear, setConfirmClear] = useState(false);
  const [blocked, setBlocked] = useState<BlockedPeer[]>([]);
  const [blockedError, setBlockedError] = useState('');
  const [blockedNotice, setBlockedNotice] = useState('');
  const [blockedBusy, setBlockedBusy] = useState(false);

  // 8. About
  const [diag, setDiag] = useState<Diagnostics>();

  const flashSaved = useCallback(() => {
    setSavedTick(t => t + 1);
    setShowSaved(true);
  }, []);

  useEffect(() => {
    if (!savedTick) return;
    const t = window.setTimeout(() => setShowSaved(false), 1800);
    return () => window.clearTimeout(t);
  }, [savedTick]);

  useEffect(() => {
    if (!pickedMode) return;
    const t = window.setTimeout(() => setPickedMode(''), 680);
    return () => window.clearTimeout(t);
  }, [pickedMode]);

  useEffect(() => { setVisibility(serverVisibility); }, [serverVisibility]);
  useEffect(() => { setRemoteOn(!!home.remote?.on); }, [home.remote?.on]);

  // Flash "Saved" only when a picture or folder chooser actually changed the saved value.
  useEffect(() => {
    const pending = pendingPictureRef.current;
    if (!pending) return;
    if (pending.readyAt && Date.now() - pending.readyAt > 10_000) {
      pendingPictureRef.current = null;
      return;
    }
    if ((home.self.picture || '') !== pending.picture || !!home.self.picture_chosen !== pending.chosen) {
      pendingPictureRef.current = null;
      flashSaved();
    }
  }, [home.self.picture, home.self.picture_chosen, flashSaved]);

  useEffect(() => {
    const pending = pendingFolderRef.current;
    if (!pending) return;
    if (pending.readyAt && Date.now() - pending.readyAt > 10_000) {
      pendingFolderRef.current = null;
      return;
    }
    if ((home.folder || '') !== pending.folder) {
      pendingFolderRef.current = null;
      flashSaved();
    }
  }, [home.folder, flashSaved]);

  useEffect(() => {
    let live = true;
    const version = home.self.picture || '';
    if (!version || typeof api().Picture !== 'function') {
      setPicture('');
      setGlowColor('');
      return;
    }
    void api().Picture(home.self.fingerprint, version)
      .then(async url => {
        if (!live) return;
        setPicture(url || '');
        const c = await sampleGlowColor(url || '');
        if (live) setGlowColor(c);
      })
      .catch(() => {
        if (live) { setPicture(''); setGlowColor(''); }
      });
    return () => { live = false; };
  }, [home.self.fingerprint, home.self.picture]);

  const loadConfig = useCallback(async () => {
    try {
      setConfig(await extraApi().GetConfig());
      setConfigError('');
    } catch (e) {
      setConfigError(friendlyError(e, 'Couldn’t load these settings right now.'));
    }
  }, []);

  const loadHidden = useCallback(async () => {
    try {
      const items = await extraApi().ArchivedInboxReceipts();
      setHidden(Array.isArray(items) ? items : []);
      setHiddenError('');
    } catch (e) {
      setHiddenError(friendlyError(e, 'Couldn’t load hidden items.'));
    }
  }, []);

  const loadBlocked = useCallback(async (preserveError = false) => {
    if (typeof extraApi().BlockedPeers !== 'function') return;
    try {
      const items = await extraApi().BlockedPeers!();
      setBlocked(Array.isArray(items) ? items : []);
      if (!preserveError) setBlockedError('');
    } catch (e) {
      if (isNotAvailableYet(e)) {
        setBlocked([]);
        if (!preserveError) setBlockedError('');
        return;
      }
      setBlockedError(friendlyError(e, 'Couldn’t load blocked devices.'));
    }
  }, []);

  const loadClipboard = useCallback(async () => {
    if (typeof api().GetSharedClipboard !== 'function') {
      setClipboardLoaded(true);
      setClipboardError('This isn’t available in this version of MeDrop yet.');
      return;
    }
    try {
      const next = await api().GetSharedClipboard();
      setClipboard(next || {on: false});
      setClipboardError('');
    } catch (e) {
      setClipboardError(friendlyError(e, 'Couldn’t load shared clipboard right now.'));
    } finally {
      setClipboardLoaded(true);
    }
  }, []);

  useEffect(() => {
    let live = true;
    void loadConfig();
    void loadHidden();
    void loadBlocked();
    void loadClipboard();
    void api().GetAutostart?.().then(v => { if (live) setLogin(v); }).catch(() => {});
    if (typeof api().GetShareMenu === 'function') {
      void api().GetShareMenu!().then(v => { if (live) setMenu(v); }).catch(() => {});
    }
    void api().CanQuit?.().then(yes => { if (live) setCanQuit(!!yes); }).catch(() => {});
    void extraApi().Diagnostics?.().then(d => { if (live) setDiag(d); }).catch(() => {});
    return () => { live = false; };
  }, [loadConfig, loadHidden, loadBlocked, loadClipboard]);

  useEffect(() => {
    if (renaming) {
      renameInput.current?.focus();
      renameInput.current?.select();
    }
  }, [renaming]);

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

  const runSyncAction = (fn: () => Promise<unknown>) => {
    setSyncActionError('');
    void fn().catch(e => {
      setSyncActionError(friendlyError(e, 'Couldn’t finish that folder request. Try again.'));
    });
  };

  // Handlers
  const submitName = async () => {
    const next = clean(draftName).trim();
    setRenaming(false);
    if (!next || next === clean(home.self.name).trim()) return;
    setSelfError('');
    try {
      await api().SetMyName(next);
      flashSaved();
    } catch (e) {
      setSelfError(friendlyError(e, 'Couldn’t save that name. Try again.'));
    }
  };

  const changePicture = async () => {
    setSelfError('');
    pendingPictureRef.current = {picture: home.self.picture || '', chosen: !!home.self.picture_chosen};
    try {
      await api().ChooseMyPicture();
      if (pendingPictureRef.current) pendingPictureRef.current.readyAt = Date.now();
    } catch (e) {
      pendingPictureRef.current = null;
      setSelfError(friendlyError(e, 'Couldn’t change the picture. Try again.'));
    }
  };

  const resetPicture = async () => {
    setSelfError('');
    try {
      await api().ResetMyPicture();
      flashSaved();
    } catch (e) {
      setSelfError(friendlyError(e, 'Couldn’t switch back to your wallpaper. Try again.'));
    }
  };

  const selectVisibility = async (mode: Visibility) => {
    if (home.listening.fixed || visBusy || mode === visibility) return;
    const prev = visibility;
    setVisibility(mode);
    setPickedMode(mode);
    setVisError('');
    setVisBusy(true);
    try {
      if (typeof api().SetVisibility === 'function') {
        await api().SetVisibility(mode);
      } else {
        await api().SetReceiving(mode !== 'off');
      }
      flashSaved();
    } catch (e) {
      setVisibility(prev);
      setPickedMode('');
      setVisError(friendlyError(e, 'Couldn’t change who can send to you. Try again.'));
    } finally {
      setVisBusy(false);
    }
  };

  const onVisibilityKeyDown = (e: ReactKeyboardEvent<HTMLButtonElement>, index: number) => {
    let next = -1;
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown') next = (index + 1) % VISIBILITY_OPTIONS.length;
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') next = (index + VISIBILITY_OPTIONS.length - 1) % VISIBILITY_OPTIONS.length;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = VISIBILITY_OPTIONS.length - 1;
    if (next < 0) return;
    e.preventDefault();
    radioRefs.current[next]?.focus();
    const opt = VISIBILITY_OPTIONS[next];
    if (opt && !home.listening.fixed) void selectVisibility(opt.value);
  };

  const chooseSaveFolder = async () => {
    setFolderError('');
    pendingFolderRef.current = {folder: home.folder || ''};
    try {
      await api().ChooseSaveFolder();
      if (pendingFolderRef.current) pendingFolderRef.current.readyAt = Date.now();
    } catch (e) {
      pendingFolderRef.current = null;
      setFolderError(friendlyError(e, 'Couldn’t change the folder. Try again.'));
    }
  };

  const updateReceiving = async (patch: Partial<ReceivingConfig['receiving']>) => {
    if (!config) return;
    const prev = config;
    setConfig({...config, receiving: {...config.receiving, ...patch}});
    setConfigBusy(true);
    const setFailed = 'preserve_times' in patch ? setDatesError : setConfigError;
    setFailed('');
    try {
      await extraApi().UpdateConfig(JSON.stringify({receiving: patch}));
      setConfig(await extraApi().GetConfig());
      flashSaved();
    } catch (e) {
      setConfig(prev);
      setFailed(friendlyError(e, 'Couldn’t save that change. Try again.'));
    } finally {
      setConfigBusy(false);
    }
  };

  const toggleNotify = (on: boolean) => {
    setNotify(on);
    store.set(NOTIFY, on ? '1' : '0');
    onNotificationsChange(on);
    flashSaved();
  };

  const toggleRemote = async (on: boolean) => {
    if (remoteBusy) return;
    const prev = remoteOn;
    setRemoteOn(on);
    setRemoteBusy(true);
    setRemoteError('');
    try {
      await api().SetRemote(on);
      flashSaved();
    } catch (e) {
      setRemoteOn(prev);
      setRemoteError(friendlyError(e, 'Couldn’t change this right now. Try again.'));
    } finally {
      setRemoteBusy(false);
    }
  };

  const toggleClipboard = async (on: boolean) => {
    if (clipboardBusy) return;
    const prev = clipboard;
    setClipboard({...clipboard, on});
    setClipboardBusy(true);
    setClipboardError('');
    try {
      await api().SetSharedClipboard(on);
      setClipboardLoaded(true);
      flashSaved();
    } catch (e) {
      setClipboard(prev);
      const why = errorText(e);
      setClipboardError(why.includes('clipboard') ? why : friendlyError(e, 'Couldn’t change shared clipboard. Try again.'));
    } finally {
      setClipboardBusy(false);
    }
  };

  const toggleWallpaper = async (on: boolean) => {
    if (wallpaperBusy) return;
    setWallpaperBusy(true);
    setWallpaperError('');
    try {
      await api().SetWallpaperSharing(on);
      flashSaved();
    } catch (e) {
      setWallpaperError(friendlyError(e, 'Couldn’t save that change. Try again.'));
    } finally {
      setWallpaperBusy(false);
    }
  };

  const applyLogin = async (on: boolean) => {
    setLoginConfirm(undefined);
    setLoginError('');
    try {
      await (on ? api().InstallAutostart() : api().RemoveAutostart());
      setLogin(await api().GetAutostart());
      flashSaved();
    } catch (e) {
      setLoginError(friendlyError(e, 'Couldn’t update login startup. Try again.'));
    }
  };

  const toggleMenu = async (on: boolean) => {
    setMenuError('');
    try {
      await api().SetShareMenu!(on);
      setMenu(await api().GetShareMenu!());
      flashSaved();
    } catch (e) {
      setMenuError(friendlyError(e, 'Couldn’t update the right-click menu. Try again.'));
    }
  };

  const setAppearance = (next: Appearance) => {
    setTheme(next);
    document.documentElement.dataset.theme = next;
    store.set(THEME, next);
    flashSaved();
  };

  const quitApp = async () => {
    setAppError('');
    try {
      await api().Quit?.();
    } catch (e) {
      setAppError(friendlyError(e, 'Couldn’t quit MeDrop right now.'));
    }
  };

  const restoreHidden = async (item: ArchivedReceipt) => {
    setHiddenBusy(true);
    setHiddenError('');
    setHiddenNotice('');
    try {
      const ok = await extraApi().RestoreInboxReceipt(item.transfer_key, item.digest);
      if (ok) {
        setHidden(old => old.filter(r => r.transfer_key !== item.transfer_key));
        setHiddenNotice('Item restored');
        flashSaved();
        void loadHidden();
      }
    } catch (e) {
      setHiddenError(friendlyError(e, 'Couldn’t restore that item. Try again.'));
    } finally {
      setHiddenBusy(false);
    }
  };

  const clearHidden = async () => {
    setConfirmClear(false);
    setHiddenBusy(true);
    setHiddenError('');
    setHiddenNotice('');
    try {
      await extraApi().ForgetHiddenReceipts();
      setHiddenNotice('Hidden items cleared');
      flashSaved();
    } catch (e) {
      setHiddenError(friendlyError(e, 'Couldn’t clear hidden items. Try again.'));
    } finally {
      setHiddenBusy(false);
      void loadHidden();
    }
  };

  const unblockDevice = async (item: BlockedPeer) => {
    if (typeof extraApi().UnblockPeer !== 'function') return;
    setBlockedBusy(true);
    setBlockedError('');
    setBlockedNotice('');
    try {
      await extraApi().UnblockPeer!(item.fingerprint, item.revision);
      setBlocked(old => old.filter(b => b.fingerprint !== item.fingerprint));
      setBlockedNotice('Device unblocked');
      flashSaved();
      void loadBlocked();
    } catch (e) {
      const msg = errorText(e).toLowerCase();
      if (msg.includes('409') || msg.includes('changed') || msg.includes('reload')) {
        setBlockedError('That list changed. Check the device again before unblocking.');
      } else {
        setBlockedError(friendlyError(e, 'Couldn’t unblock that device. Try again.'));
      }
      void loadBlocked(true);
    } finally {
      setBlockedBusy(false);
    }
  };

  const openWebsite = async () => {
    try {
      await extraApi().OpenWebsite?.();
    } catch {
      // Quiet fallback; nothing to mutate here.
    }
  };

  const onSyncChanged = (msg: string) => {
    setSyncActionError('');
    setSyncNotice(msg);
    flashSaved();
    void refreshSync();
  };

  const deviceLabel = (peer: string, pin?: string) => {
    const match = home.people.find(p => (pin && p.fingerprint === pin) || p.name === peer);
    return match ? personDisplay(match) : clean(peer);
  };

  const policy = config?.receiving.conflict_policy || 'rename';
  const legacyPolicyLabel = LEGACY_CONFLICT_LABELS[policy];
  const remoteDisplay = remoteStatus(remoteOn, home.remote);
  const asks = home.sync_asks || [];
  const totalFolders = watches.length + grants.length;
  const showHiddenAndBlocked = hidden.length > 0 || blocked.length > 0 || !!hiddenError || !!blockedError;
  const version = diag?.app_version || '';
  const pictureChosen = !!home.self.picture_chosen;

  return <div className="settings-page">
    <header className="s-topbar">
      <div className="s-topbar-inner">
        <button type="button" className="s-topbar-back" aria-label="Back" onClick={onBack}>
          <Icon name="back" size={18}/>
        </button>
        <h1>Settings</h1>
        <span className="s-topbar-space"/>
        <span className="s-saved-badge" role="status" aria-live="polite" data-show={showSaved || undefined}>
          <Icon name="check" size={13}/>
          Saved
        </span>
      </div>
    </header>

    <main className="s-main">
      <div className="s-content">
        {error && <p role="alert" className="s-row-error">{error}</p>}

        {/* 1. This device */}
        <section className="s-section" aria-labelledby="s-h-device">
          <div className="s-section-head">
            <h2 id="s-h-device">This device</h2>
          </div>
          <div className="s-self-card">
            <div className="s-self-stage" aria-hidden="true">
              {glowColor && <div className="s-self-glow" style={{background: glowColor}}/>}
              <div className="s-self-laptop">
                <div className="s-self-bezel">
                  <div className="s-self-screen">
                    {picture ? <img src={picture} alt=""/> : <Mark size={24}/>}
                  </div>
                </div>
                <div className="s-self-base"/>
              </div>
            </div>
            <div className="s-self-info">
              {renaming ? <form className="s-rename-form" onSubmit={e => { e.preventDefault(); void submitName(); }}>
                <input
                  ref={renameInput}
                  aria-label="Device name"
                  value={draftName}
                  maxLength={64}
                  onChange={e => setDraftName(e.target.value)}
                  onKeyDown={e => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      setRenaming(false);
                    }
                  }}
                />
                <button type="submit" className="primary">Save</button>
                <button type="button" className="quiet" onClick={() => setRenaming(false)}>Cancel</button>
              </form> : <>
                <div className="s-self-name-row">
                  <button
                    type="button"
                    className="bare s-self-name-btn"
                    onClick={() => { setDraftName(home.self.name); setRenaming(true); }}
                  >
                    <bdi>{clean(home.self.name)}</bdi>
                  </button>
                  <button
                    type="button"
                    className="icon s-pencil"
                    aria-label="Rename this device"
                    onClick={() => { setDraftName(home.self.name); setRenaming(true); }}
                  >
                    <Icon name="pencil" size={14}/>
                  </button>
                </div>
                <span className="hint">How others see this device</span>
              </>}
              <label className="s-kind">This is a
                <select value={COMPUTER_KINDS.some(([value]) => value === home.self.kind) ? home.self.kind : 'laptop'} onChange={e => void api().SetMyKind(e.target.value).then(flashSaved).catch(x => setSelfError(friendlyError(x, 'Couldn’t save that change. Try again.')))}>
                  {COMPUTER_KINDS.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                </select>
              </label>
              <div className="s-self-actions">
                <button type="button" onClick={() => void changePicture()}>Change picture</button>
                {pictureChosen && <button type="button" className="link quiet" onClick={() => void resetPicture()}>Use my wallpaper</button>}
              </div>
              {selfError && <p role="alert" className="s-row-error">{selfError}</p>}
            </div>
          </div>
        </section>

        {/* 2. Who can send to me */}
        <section className="s-section" aria-labelledby="s-h-who">
          <div className="s-section-head">
            <h2 id="s-h-who">Who can send to me</h2>
          </div>
          <div className="s-vis-grid" role="radiogroup" aria-labelledby="s-h-who">
            {VISIBILITY_OPTIONS.map((opt, idx) => {
              const selected = visibility === opt.value;
              const justPicked = pickedMode === opt.value;
              return <button
                key={opt.value}
                ref={el => { radioRefs.current[idx] = el; }}
                type="button"
                role="radio"
                aria-checked={selected}
                tabIndex={selected ? 0 : -1}
                disabled={!!home.listening.fixed || visBusy}
                className="s-vis-card"
                data-picked={justPicked || undefined}
                onClick={() => void selectVisibility(opt.value)}
                onKeyDown={e => onVisibilityKeyDown(e, idx)}
              >
                <VisibilityScene mode={opt.value}/>
                <span className="s-vis-check" aria-hidden="true"><Icon name="check" size={12}/></span>
                <span className="s-vis-copy">
                  <strong>{opt.title}</strong>
                  <small>{opt.desc}</small>
                </span>
              </button>;
            })}
          </div>
          {home.listening.fixed && <p className="s-note">Managed by how MeDrop was started, so this can’t be changed here.</p>}
          {visError && <p role="alert" className="s-note s-row-error">{visError}</p>}
        </section>

        {/* 3. When something arrives */}
        <section className="s-section" aria-labelledby="s-h-arrives">
          <div className="s-section-head">
            <h2 id="s-h-arrives">When something arrives</h2>
          </div>
          <div className="s-panel">
            <SettingRow title="Save to" error={folderError}>
              {home.folder && <span className="s-folder-name" title={clean(home.folder)}><bdi>{clean(baseName(home.folder))}</bdi></span>}
              <button type="button" onClick={() => void chooseSaveFolder()}>Change</button>
            </SettingRow>
            <SettingRow title="If a file with that name exists" htmlFor="conflict-policy" error={configError}>
              <select
                id="conflict-policy"
                value={policy}
                disabled={!config || configBusy}
                onChange={e => void updateReceiving({conflict_policy: e.target.value})}
              >
                {CONFLICT_CHOICES.map(opt => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
                {legacyPolicyLabel && <option value={policy}>{legacyPolicyLabel}</option>}
              </select>
            </SettingRow>
            <Switch
              label="Keep the original dates of files"
              hint={datesError ? <span role="alert" className="s-row-error">{datesError}</span> : undefined}
              on={!!config?.receiving.preserve_times}
              disabled={!config || configBusy}
              onChange={on => void updateReceiving({preserve_times: on})}
            />
            <Switch
              label="Notify me"
              on={notify}
              onChange={toggleNotify}
            />
          </div>
        </section>

        {/* 4. My devices, together */}
        <section className="s-section" aria-labelledby="s-h-together">
          <div className="s-section-head">
            <h2 id="s-h-together">My devices, together</h2>
          </div>
          <div className="s-panel">
            <Switch
              label={
                <span className="s-row-title">
                  Send over the internet
                  <span className="s-state-pill" data-state={remoteDisplay.state}>
                    {remoteDisplay.state === 'ready' && <span className="s-state-dot" aria-hidden="true"/>}
                    {remoteDisplay.label}
                  </span>
                </span>
              }
              hint={
                <>
                  Reach your devices on other networks. Files go directly and stay private.
                  {remoteError && <span role="alert" className="s-row-error">{remoteError}</span>}
                </>
              }
              on={remoteOn}
              disabled={remoteBusy}
              onChange={on => void toggleRemote(on)}
            />
            <Switch
              label="Shared clipboard"
              hint={
                <>
                  Copy on one device, paste on another.
                  {clipboardError && <span role="alert" className="s-row-error">{clipboardError}</span>}
                </>
              }
              on={clipboard.on}
              disabled={clipboardBusy || (!clipboardLoaded && !clipboardError)}
              onChange={on => void toggleClipboard(on)}
            />
            {clipboard.on && <ClipboardDevices people={home.people.filter(p => p.mine)} onError={x => setClipboardError(friendlyError(x, 'Couldn’t save that change. Try again.'))}/>}
            <Switch
              label="Show my wallpaper on my other devices"
              hint={wallpaperError ? <span role="alert" className="s-row-error">{wallpaperError}</span> : undefined}
              on={home.self.picture_shared !== false}
              disabled={wallpaperBusy}
              onChange={on => void toggleWallpaper(on)}
            />
          </div>
        </section>

        {/* 5. Folders kept the same */}
        <section className="s-section" aria-labelledby="s-h-folders">
          <div className="s-section-head">
            <h2 id="s-h-folders">Folders kept the same</h2>
            <button type="button" onClick={() => setFlowOpen(true)}>Add folder</button>
          </div>
          {syncError && <p role="alert" className="s-note s-row-error">{syncError}</p>}
          {syncActionError && <p role="alert" className="s-note s-row-error">{syncActionError}</p>}
          {syncNotice && <p role="status" className="s-note">{syncNotice}</p>}
          {asks.length > 0 && <>
            <h3 className="s-subhead">Waiting requests</h3>
            <div className="s-panel">
              {asks.map(ask => (
                <button key={ask.id} type="button" className="bare s-folder-btn" onClick={() => { setSyncActionError(''); setOpenAsk(ask); }}>
                  <span className="s-folder-icon"><SyncIcon size={17}/></span>
                  <span className="s-folder-text">
                    <strong><bdi>{clean(ask.name)}</bdi></strong>
                    <small><bdi>{clean(ask.label || ask.peer)}</bdi> wants to keep this folder the same</small>
                  </span>
                </button>
              ))}
            </div>
          </>}
          <div className="s-panel">
            {syncLoaded && totalFolders === 0 && !syncError && <p className="s-folder-empty">No folders yet</p>}
            {!syncLoaded && totalFolders === 0 && !syncError && <p className="s-folder-empty">Loading folders…</p>}
            {watches.map(w => (
              <button key={w.id} type="button" className="bare s-folder-btn" onClick={() => setDetailWatch(w)}>
                <span className="s-folder-icon"><SyncIcon size={17}/></span>
                <span className="s-folder-text">
                  <strong><bdi>{clean(baseName(w.source))}</bdi></strong>
                  <small className={w.last_error ? 'error' : undefined}><bdi>{deviceLabel(w.peer, w.fingerprint)}</bdi> · {syncStatusWords(w)}</small>
                </span>
              </button>
            ))}
            {grants.map(g => (
              <button key={'grant-' + g.name} type="button" className="bare s-folder-btn" onClick={() => setDetailGrant(g)}>
                <span className="s-folder-icon"><Icon name="folder" size={17}/></span>
                <span className="s-folder-text">
                  <strong><bdi>{clean(g.name)}</bdi></strong>
                  <small><bdi>{deviceLabel(g.peer, g.fingerprint)}</bdi> · Saving into <bdi>{clean(baseName(g.root))}</bdi></small>
                </span>
              </button>
            ))}
          </div>
        </section>

        {/* 6. This app */}
        <section className="s-section" aria-labelledby="s-h-app">
          <div className="s-section-head">
            <h2 id="s-h-app">This app</h2>
          </div>
          <div className="s-panel">
            {typeof api().NewerVersion === 'function' && <Switch
              label="Check for updates"
              hint="Once a day, asks GitHub for the latest version."
              on={updates}
              onChange={on => { setUpdates(on); store.set(UPDATES, on ? '1' : '0'); flashSaved(); }}
            />}
            {typeof api().NewerVersion === 'function' && <UpdateRow/>}
            {hasMenuBar && <Switch
              label="Keep in the menu bar"
              hint="Closing the window takes MeDrop out of the Dock and leaves it running."
              on={menuBar}
              onChange={on => { setMenuBar(on); store.set(MENUBAR, on ? '1' : '0'); void api().SetMenuBar?.(on); flashSaved(); }}
            />}
            {login?.supported && <Switch
              label="Open when I log in"
              hint={loginError ? <span role="alert" className="s-row-error">{loginError}</span> : undefined}
              on={login.installed}
              onChange={on => setLoginConfirm(on)}
            />}
            {menu?.supported && typeof api().SetShareMenu === 'function' && <Switch
              label="Right-click menu"
              hint={
                <>
                  Send files straight from their right-click menu.
                  {menuError && <span role="alert" className="s-row-error">{menuError}</span>}
                </>
              }
              on={menu.installed}
              onChange={on => void toggleMenu(on)}
            />}
            <SettingRow title="Appearance">
              <Segments
                label="Appearance"
                inline
                value={theme}
                options={APPEARANCE_OPTIONS}
                onChange={setAppearance}
              />
            </SettingRow>
            {canQuit && <SettingRow title="Quit MeDrop" hint="Closing the window keeps MeDrop running." error={appError}>
              <button type="button" className="link danger" onClick={() => void quitApp()}>Quit</button>
            </SettingRow>}
          </div>
        </section>

        {/* 7. Hidden and blocked (only shown when there are any) */}
        {showHiddenAndBlocked && <section className="s-section" aria-labelledby="s-h-hidden">
          <div className="s-section-head">
            <h2 id="s-h-hidden">Hidden and blocked</h2>
          </div>

          {(hidden.length > 0 || hiddenError) && <>
            <h3 className="s-subhead">Hidden items</h3>
            <p className="s-note">Forgotten after 30 days. Saved files stay where they are.</p>
            {hiddenError && <p role="alert" className="s-note s-row-error">{hiddenError}</p>}
            {hiddenNotice && <p role="status" className="s-note">{hiddenNotice}</p>}
            {hidden.length > 0 && <div className="s-panel">
              {[...hidden].reverse().slice(0, hiddenShown).map(item => {
                const bytes = Number(item.size_bytes);
                return <div className="row" key={item.transfer_key}>
                  <span className="row-label">
                    <span className="s-row-title"><bdi>{clean(item.name)}</bdi></span>
                    <small>
                      <bdi>{clean(item.sender)}</bdi>
                      {Number.isFinite(bytes) && bytes >= 0 ? ' · ' + size(bytes) : ''}
                      {' · '}{when(item.received)}
                    </small>
                  </span>
                  <span className="s-row-end">
                    <button type="button" className="link" disabled={hiddenBusy} onClick={() => void restoreHidden(item)}>Restore</button>
                  </span>
                </div>;
              })}
            </div>}
            {hidden.length > 0 && <div className="s-list-actions">
              {hidden.length > hiddenShown && <button type="button" className="link" onClick={() => setHiddenShown(n => n + 20)}>Show more ({hidden.length - hiddenShown})</button>}
              {confirmClear
                ? <>
                  <button type="button" className="link danger" disabled={hiddenBusy} onClick={() => void clearHidden()}>Clear {hidden.length} for good</button>
                  <button type="button" className="link" onClick={() => setConfirmClear(false)}>Cancel</button>
                </>
                : <button type="button" className="link danger" disabled={hiddenBusy} onClick={() => setConfirmClear(true)}>Clear all</button>}
            </div>}
          </>}

          {(blocked.length > 0 || blockedError) && <>
            <h3 className="s-subhead">Blocked devices</h3>
            <p className="s-note">Unblocking lets you add a device again. It won’t reconnect on its own.</p>
            {blockedError && <p role="alert" className="s-note s-row-error">{blockedError}</p>}
            {blockedNotice && <p role="status" className="s-note">{blockedNotice}</p>}
            {blocked.length > 0 && <div className="s-panel">
              {blocked.map(item => (
                <div className="row" key={item.fingerprint}>
                  <span className="row-label">
                    <span className="s-row-title"><bdi>{clean(item.name)}</bdi></span>
                    <small>Blocked {when(item.blocked_at)}</small>
                  </span>
                  <span className="s-row-end">
                    <button type="button" className="link" disabled={blockedBusy} onClick={() => void unblockDevice(item)}>Unblock</button>
                  </span>
                </div>
              ))}
            </div>}
          </>}
        </section>}

        {/* 8. About */}
        <section className="s-section" aria-labelledby="s-h-about">
          <div className="s-section-head">
            <h2 id="s-h-about">About</h2>
          </div>
          <div className="s-panel">
            <div className="s-about-head">
              <Mark size={30}/>
              <strong>MeDrop</strong>
            </div>
            <SettingRow title="Version">
              <span className="s-val">{version}</span>
            </SettingRow>
            <SettingRow title="Website">
              <button type="button" className="link" onClick={() => void openWebsite()}>{WEBSITE_LABEL}</button>
            </SettingRow>
            <SettingRow title="Licence">
              <span className="s-val">{LICENCE_NAME}</span>
            </SettingRow>
          </div>
        </section>
      </div>
    </main>

    {loginConfirm !== undefined && <Confirm
      title={loginConfirm ? 'Open when you log in?' : 'Stop opening when you log in?'}
      body={loginConfirm ? 'MeDrop will open when you sign in.' : 'MeDrop will no longer open when you sign in.'}
      action={loginConfirm ? 'Turn on' : 'Turn off'}
      onConfirm={() => void applyLogin(loginConfirm)}
      onCancel={() => setLoginConfirm(undefined)}
    />}
    {openAsk && <SyncAskSheet ask={openAsk} run={runSyncAction} onClose={() => { setOpenAsk(undefined); void refreshSync(); }}/>}
    {flowOpen && <SyncFlowSheet people={home.people} grants={grants} onDone={msg => { setFlowOpen(false); onSyncChanged(msg); }} onClose={() => setFlowOpen(false)}/>}
    {detailWatch && <WatchDetailSheet watch={detailWatch} displayDevice={deviceLabel(detailWatch.peer, detailWatch.fingerprint)} onChanged={onSyncChanged} onClose={() => setDetailWatch(undefined)}/>}
    {detailGrant && <GrantDetailSheet grant={detailGrant} displayDevice={deviceLabel(detailGrant.peer, detailGrant.fingerprint)} onChanged={onSyncChanged} onClose={() => setDetailGrant(undefined)}/>}
  </div>;
}

// Which of the person's devices take part in the shared clipboard. It is the
// same switch as Clipboard under a device's "It can send".
function ClipboardDevices({people, onError}: {people: Person[], onError: (e: unknown) => void}) {
  type Perms = {files: boolean, text: boolean, clipboard: boolean};
  const [perms, setPerms] = useState<Record<string, Perms>>({});
  const tools = () => (window as unknown as {go: {main: {App: {
    Snapshot(): Promise<{peers?: {fingerprint: string, permissions?: Perms}[]}>,
    SetPeerPermissions(name: string, pin: string, p: Perms): Promise<void>,
  }}}}).go.main.App;
  const load = () => tools().Snapshot().then(s => setPerms(Object.fromEntries((s.peers || []).map(p => [p.fingerprint, p.permissions || {files: true, text: true, clipboard: true}])))).catch(() => {});
  const pins = people.map(p => p.fingerprint).join();
  useEffect(() => { void load(); }, [pins]);
  return <>{people.map(p => {
    const now = perms[p.fingerprint];
    return <Switch key={p.fingerprint} label={<>Share it with <bdi>{clean(p.label || p.name)}</bdi></>} disabled={!now} on={!!now?.clipboard}
      onChange={on => void tools().SetPeerPermissions(p.name, p.fingerprint, {...now!, clipboard: on}).then(load).catch(onError)}/>;
  })}</>;
}
