// Types, calls and small parts shared by every screen.
import {useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode} from 'react';
import type {NativePairingCameraAPI} from './native-pair-camera';

export type Person = {name: string, device?: string, fingerprint: string, mine: boolean, presence: 'ready' | 'away' | 'unknown', via?: 'lan' | 'mesh' | 'internet', label?: string, os?: string, picture?: string, picture_chosen?: boolean};
export type Nearby = {name: string, address: string, device?: string, os?: string, app?: string, id?: string};
export type Tailnet = {name: string, device?: string, os?: string, online: boolean}; // on the tailnet, but MeDrop does not answer there
export type Pairing = {id: string, name: string, device?: string, code?: string, state: 'connecting' | 'compare' | 'waiting' | 'done' | 'declined' | 'failed', reason?: string, incoming: boolean};
export type Ask = {id: string, peer: string, fingerprint: string, name: string, kind: string, size: number, files?: number, bytes?: number};
export type SyncAsk = {id: string, peer: string, label: string, fingerprint: string, name: string};
export type Sending = {id: string, peer: string, fingerprint: string, kind: string, name: string, files: number, bytes: number, sent: number, state: string, error?: string, skipped?: number};
export type Received = {transfer_key: string, digest: string, name: string, path: string, kind: string, size: number, sender: string, received: string};
export type HomeView = {
  revision: string, self: {name: string, fingerprint: string, address?: string, picture?: string, picture_shared?: boolean, picture_chosen?: boolean, kind?: string, setup?: boolean}, listening: {asked: boolean, on: boolean, reachable: boolean, fixed?: boolean},
  people: Person[], nearby: Nearby[], pairing?: Pairing, incoming: Ask[], sync_asks?: SyncAsk[], sending: Sending[], received: Received[], folder: string, tailnet?: Tailnet[],
  visibility?: Visibility, remote?: {on: boolean, state: 'off' | 'connecting' | 'ready' | 'blocked'}, guest?: Guest, stale?: boolean,
};
export type Visibility = 'everyone' | 'mine' | 'off';
export type GuestNetwork = 'lan' | 'mesh';
export type GuestPhone = {name: string, file?: string, percent?: number, sent?: number}; // percent: handed to its browser, not known to be saved
export type Guest = {url: string, expires: string, files: string[], visited: boolean, network?: GuestNetwork, networks?: GuestNetwork[], phones?: GuestPhone[]};
export type SharedClipboard = {on: boolean, last?: {from: string, at: string, kind: string}};
export type API = NativePairingCameraAPI & {
  Home(since: string, hidden: boolean): Promise<HomeView>; SetWindowHidden?(hidden: boolean): Promise<boolean>; WindowIsHidden?(): Promise<boolean>; SetRequestNotifications?(enabled: boolean): Promise<void>; RememberRequestNotification?(id: string): Promise<void>; CanUseMenuBar?(): Promise<boolean>; SetMenuBar?(on: boolean): Promise<void>; NewerVersion?(): Promise<string>; DownloadUpdate?(): Promise<void>; CanInstallUpdate?(): Promise<boolean>; StartUpdate?(version: string): Promise<void>; UpdateProgress?(): Promise<{state: '' | 'downloading' | 'ready' | 'failed', version: string, percent: number}>; InstallUpdate?(): Promise<void>; CanQuit?(): Promise<boolean>; Quit?(): Promise<void>; StartEngine(): Promise<void>; RestartEngine(): Promise<void>;
  SetReceiving(on: boolean): Promise<void>; ChooseSaveFolder(): Promise<void>;
  PairWith(name: string, address: string, card: string): Promise<void>; ConfirmPairing(id: string, mine: boolean): Promise<void>;
  CancelPairing(id: string): Promise<void>; PairingCode(): Promise<{card: string, qr_png: string}>;
  AnswerIncoming(id: string, accept: boolean): Promise<void>; SetMine(peer: string, pin: string, mine: boolean): Promise<void>;
  PasteClipboard?(): Promise<string>;
  ShowReceived(path: string): Promise<void>; InboxText(path: string): Promise<string>; CopyText(text: string): Promise<void>;
  Send(peer: string, pin: string, paths: string[], text: string): Promise<void>; ChooseFiles(): Promise<string[] | null>; ChooseFolder(): Promise<string>;
  QueueAction(id: string, action: string): Promise<void>; Revoke(name: string, pin: string): Promise<void>;
  InitialShareSelection(): Promise<string[] | null>; Notify(title: string, body: string): Promise<void>;
  GetAutostart(): Promise<{supported: boolean, installed: boolean}>; InstallAutostart(): Promise<void>; RemoveAutostart(): Promise<void>;
  SetMyName(name: string): Promise<void>; SetMyKind(kind: string): Promise<void>; ChooseMyPicture(): Promise<void>; ResetMyPicture(): Promise<void>; SetWallpaperSharing(on: boolean): Promise<void>;
  SetLabel(peer: string, pin: string, label: string): Promise<void>; ChoosePicture(peer: string, pin: string): Promise<void>; ResetPicture(peer: string, pin: string): Promise<void>;
  Picture(pin: string, version: string): Promise<string>; Thumbnail(path: string): Promise<string>;
  DismissReceived(keys: {transfer_key: string, digest: string}[]): Promise<void>; ClearReceived(): Promise<void>;
  RestoreReceived?(keys: {transfer_key: string, digest: string}[]): Promise<void>;
  SetVisibility(mode: Visibility): Promise<void>; SetRemote(on: boolean): Promise<void>; GetSharedClipboard(): Promise<SharedClipboard>; SetSharedClipboard(on: boolean): Promise<void>;
  OpenGuest(paths: string[]): Promise<Guest>; OpenGuestOn?(paths: string[], network: GuestNetwork | ''): Promise<Guest>; AddGuestFiles?(paths: string[]): Promise<void>; SetGuestNetwork?(network: GuestNetwork): Promise<Guest>; CloseGuest(): Promise<void>; SendNearby(id: string, paths: string[], text: string): Promise<void>;
  QRCode(text: string): Promise<string>;
  GetShareMenu?(): Promise<{supported: boolean, installed: boolean}>; SetShareMenu?(on: boolean): Promise<void>;
};
export type Runtime = {OnFileDrop?(fn: (x: number, y: number, paths: string[]) => void, targetOnly: boolean): void, OnFileDropOff?(): void, EventsOn?(name: string, fn: (files: string[]) => void): () => void};

export const api = () => (window as unknown as {go: {main: {App: API}}}).go.main.App;
export const wails = () => (window as unknown as {runtime?: Runtime}).runtime;
export const dropTarget = {'--wails-drop-target': 'drop'} as CSSProperties;
export const errorText = (e: unknown) => e instanceof Error ? e.message : String(e);
export const count = (n: number, one: string) => n === 1 ? '1 ' + one : n + ' ' + one + 's';
export const baseName = (path: string) => path.split(/[\\/]/).filter(Boolean).at(-1) || path;
// Names come from other devices. Drop anything that could disguise them.
export const clean = (s: string) => s.replace(/[\p{Cc}\p{Cf}]/gu, '');
export const firstLine = (s: string) => {
  for (const line of s.split(/\r\n|\r|\n|\u2028|\u2029/)) {
    const t = clean(line).trim();
    if (t) return t.slice(0, 512);
  }
  return '';
};
export const isTextField = (el: EventTarget | null) => el instanceof Element && (el.matches('input, textarea, select') || (el as HTMLElement).isContentEditable);
export const active = (s: Sending) => ['waiting', 'asking', 'sending', 'paused'].includes(s.state);
export const stopped = (s: Sending) => ['failed', 'declined', 'expired'].includes(s.state);

export const store = {
  get: (key: string) => { try { return localStorage.getItem(key); } catch { return null; } },
  set: (key: string, value: string) => { try { localStorage.setItem(key, value); } catch { /* unavailable in this WebView */ } },
};
export const THEME = 'device-share-theme', NOTIFY = 'device-share-notifications', UPDATES = 'device-share-update-check', MENUBAR = 'device-share-menu-bar';

export function size(n: number) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const step = n < 1 ? 0 : Math.min(units.length - 1, Math.floor(Math.log10(n) / 3));
  return new Intl.NumberFormat(undefined, {maximumSignificantDigits: 3}).format(n / 1000 ** step) + ' ' + units[step];
}
export function eta(seconds: number) {
  const s = Math.max(1, Math.ceil(seconds));
  if (s < 60) return s + ' s';
  if (s < 3600) {
    const m = Math.floor(s / 60), r = s % 60;
    return r ? m + ' min ' + r + ' s' : m + ' min';
  }
  const h = Math.floor(s / 3600), m = Math.round((s % 3600) / 60);
  return m ? h + ' h ' + m + ' min' : h + ' h';
}
export type RateSample = {firstAt: number, firstSent: number, at: number, sent: number, progressAt: number, bps: number};
export function updateRates(samples: Map<string, RateSample>, sending: Sending[], now: number): Record<string, string> {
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
export const sameRates = (a: Record<string, string>, b: Record<string, string>) => {
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every(k => a[k] === b[k]);
};
export function when(stamp: string) {
  const at = new Date(stamp), minutes = Math.floor((Date.now() - at.getTime()) / 60_000);
  if (minutes < 1) return 'now';
  if (minutes < 60) return minutes + ' min ago';
  if (at.toDateString() === new Date().toDateString()) return at.toLocaleTimeString([], {hour: 'numeric', minute: '2-digit'});
  return at.toLocaleDateString([], {day: 'numeric', month: 'short'});
}
// What keeps a send from going on, in words, or nothing when it only waits for its device.
export function sendReason(e = '') {
  if (/permission denied|access is denied|operation not permitted/i.test(e)) return 'Can’t read the file';
  if (/^source|snapshotted|no such file|cannot find/.test(e)) return 'The file changed or is gone';
  if (/receiver status 507/.test(e)) return 'Can’t save there. Is it full?';
  return '';
}
export function sendProblem(s: Sending) {
  if (s.state === 'declined') return 'Declined';
  if (s.state === 'expired') return 'Took too long';
  const e = s.error || '';
  if (e === 'no answer') return 'No answer';
  if (sendReason(e)) return sendReason(e);
  if (/dial|connect|timeout|unreachable|deadline/i.test(e)) return 'Can’t reach it';
  return 'Didn’t send';
}
export const pairProblem = (reason = '') => ({
  'not reachable': 'Can’t reach it. Use the same Wi-Fi, or Tailscale on both',
  'a different device answered': 'A different device answered',
  'busy, try again': 'It’s busy. Try again in a moment',
  'not open to new devices': 'Open Add a device on it, then try again',
  'needs a newer version': 'Update MeDrop on that device first',
}[reason] || 'Didn’t connect');
// Files for the page a phone has open. Once a phone is on it they are added, so its link stays good.
export function offerToGuest(guest: Guest | undefined, paths: string[]): Promise<unknown> {
  if (guest?.visited && api().AddGuestFiles) return api().AddGuestFiles!(paths);
  return (guest?.network === 'lan' || guest?.network === 'mesh') && api().OpenGuestOn ? api().OpenGuestOn!(paths, guest.network) : api().OpenGuest(paths);
}
export function problem(e: unknown) {
  const text = errorText(e);
  if (/is a folder/.test(text)) return 'A phone page takes files, not folders';
  if (/unsupported source|not a regular file|invalid filename|no regular files/.test(text)) return 'Some of that can’t be sent';
  if (/not a pairing code|invalid address/.test(text)) return 'That code isn’t from MeDrop';
  if (/receiving is off/.test(text)) return 'Turn on receiving first';
  if (/finish the current request/.test(text)) return 'Finish the other request first';
  if (/stale or already decided/.test(text)) return 'That request has ended';
  if (/invalid sources/.test(text)) return 'Too much at once. Send less, or a folder';
  if (/permission denied|access is denied/i.test(text)) return 'MeDrop can’t read that';
  if (/moved or deleted|missing source/.test(text)) return 'That file was moved or deleted';
  if (/did not confirm this send/.test(text)) return 'Check before sending that again';
  return 'That didn’t work. Try again';
}

export const paths: Record<string, ReactNode> = {
  computer: <><rect x="4" y="5" width="16" height="11" rx="1.5"/><path d="M2 19h20"/></>,
  phone: <><rect x="7" y="3" width="10" height="18" rx="2"/><path d="M11 18h2"/></>,
  tablet: <><rect x="4.5" y="3" width="15" height="18" rx="2"/><path d="M11 18h2"/></>,
  file: <><path d="M7 3h7l4 4v14H7z"/><path d="M14 3v4h4"/></>,
  folder: <path d="M3 7.5A1.5 1.5 0 0 1 4.5 6H9l2 2.5h8.5A1.5 1.5 0 0 1 21 10v7.5a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z"/>,
  text: <path d="M5 6h14M12 6v13M9 19h6"/>,
  clipboard: <><rect x="6" y="4" width="12" height="17" rx="2"/><path d="M9 4.5a1.5 1.5 0 0 1 1.5-1.5h3A1.5 1.5 0 0 1 15 4.5v1H9z"/></>,
  link: <path d="M10 14a4 4 0 0 0 6 .5l3-3a4 4 0 0 0-5.7-5.7L12 7M14 10a4 4 0 0 0-6-.5l-3 3a4 4 0 0 0 5.7 5.7L12 17"/>,
  settings: <><path d="M4 8h9M17 8h3M4 16h3M11 16h9"/><circle cx="15" cy="8" r="2"/><circle cx="9" cy="16" r="2"/></>,
  pencil: <><path d="M16.5 4.5a2.1 2.1 0 0 1 3 3L8 19l-4 1 1-4Z"/></>,
  back: <path d="M15 6l-6 6 6 6"/>,
  next: <path d="m9 6 6 6-6 6"/>,
  plus: <path d="M12 5v14M5 12h14"/>,
  close: <path d="m7 7 10 10M17 7 7 17"/>,
  check: <path d="m6 12.5 4 4 8-9"/>,
};
// Two devices with something dropping between them.
export function Mark({size = 28}: {size?: number}) {
  return <svg className="mark" width={size} height={size} viewBox="0 0 64 64" aria-hidden="true"><rect width="64" height="64" rx="15" fill="var(--mark,#1a1a19)"/><g fill="var(--mark-ink,#fff)"><rect x="11" y="15" width="10" height="34" rx="4"/><rect x="43" y="15" width="10" height="34" rx="4"/><path d="M27.6 15h8.8a3.6 3.6 0 0 1 3.4 4.8l-4.4 13a3.6 3.6 0 0 1-6.8 0l-4.4-13a3.6 3.6 0 0 1 3.4-4.8z"/></g></svg>;
}
export function Icon({name, size = 18}: {name: string, size?: number}) {
  return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">{paths[name]}</svg>;
}
export const personLabel = (p: {name: string, label?: string}) => clean(p.label?.trim() || p.name);
// What a computer can be. Phones and tablets are chosen on the phone.
export const COMPUTER_KINDS = [['laptop', 'Laptop'], ['desktop', 'Desktop'], ['server', 'Server'], ['nas', 'NAS'], ['pi', 'Raspberry Pi']] as const;
export const deviceIcon = (device?: string) => device === 'phone' || device === 'tablet' ? device : 'computer';

// A closed sheet leaves faster than it came: a dead copy of it fades while the page is already free.
function farewell(dialog: HTMLDialogElement) {
  const box = dialog.getBoundingClientRect();
  if (!box.width || matchMedia('(prefers-reduced-motion:reduce)').matches) return;
  const shade = document.createElement('div'), ghost = document.createElement('div');
  shade.className = 'sheet-shade';
  ghost.className = 'sheet-ghost ' + dialog.className;
  ghost.inert = true;
  ghost.setAttribute('aria-hidden', 'true');
  Object.assign(ghost.style, {left: box.left + 'px', top: box.top + 'px', width: box.width + 'px', height: box.height + 'px'});
  ghost.append(dialog.firstElementChild!.cloneNode(true));
  document.body.append(shade, ghost);
  shade.animate({opacity: [1, 0]}, {duration: 150, fill: 'forwards'});
  ghost.animate({opacity: [1, 0], transform: ['none', 'translateY(8px) scale(.98)']}, {duration: 140, easing: 'ease-in', fill: 'forwards'}).finished.finally(() => { shade.remove(); ghost.remove(); });
}
export function Sheet({title, onClose, onBack, error, pin, className, children}: {title: string, onClose?: () => void, onBack?: () => void, error?: string, pin?: string, className?: string, children: ReactNode}) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const dialog = ref.current!;
    dialog.showModal();
    (dialog.querySelector('textarea') || dialog).focus(); // ready to type, or no button is one stray Enter away
    return () => { farewell(dialog); dialog.close(); if (opener?.isConnected) opener.focus(); };
  }, []);
  return <dialog ref={ref} className={className} tabIndex={-1} aria-label={title} data-pin={pin} onCancel={e => { e.preventDefault(); (onBack || onClose)?.(); }} onClick={e => { if (e.target === e.currentTarget) onClose?.(); }}>
    <div className="sheet">
      <div className="sheet-head">{onBack && <button className="icon" aria-label="Back" onClick={onBack}><Icon name="back"/></button>}<h1><bdi>{title}</bdi></h1>{onClose && <button className="icon" aria-label="Close" onClick={onClose}><Icon name="close"/></button>}</div>
      {children}
      {error && <p role="alert" className="error">{error}</p>}
    </div>
  </dialog>;
}
export function Switch({label, hint, on, disabled, onChange}: {label: ReactNode, hint?: ReactNode, on: boolean, disabled?: boolean, onChange: (on: boolean) => void}) {
  return <label className="row"><span className="row-label">{label}{hint && <small>{hint}</small>}</span><input type="checkbox" role="switch" checked={on} disabled={disabled} onChange={e => onChange(e.target.checked)}/></label>;
}
// One of a few short choices, side by side. The raised thumb slides to the chosen one.
export function Segments<T extends string>({label, options, value, inline, onChange}: {label: string, options: readonly (readonly [T, ReactNode])[], value: T, inline?: boolean, onChange: (value: T) => void}) {
  const at = options.findIndex(([id]) => id === value);
  return <div className={inline ? 'inline-segments' : 'segments'} role="group" aria-label={label}>
    {at >= 0 && <span className="thumb" aria-hidden="true" style={{'--of': options.length, '--at': at} as CSSProperties}/>}
    {options.map(([id, text]) => <button key={id} type="button" aria-pressed={id === value} onClick={() => onChange(id)}>{text}</button>)}
  </div>;
}
// Digits roll into place one after another; everything else just stands there.
export function Roll({value, className = ''}: {value: string, className?: string}) {
  const [shown, setShown] = useState(() => value.replace(/\d/g, '0'));
  useEffect(() => { const id = setTimeout(() => setShown(value), 20); return () => clearTimeout(id); }, [value]);
  return <span className={className}><span className="sr">{value}</span><span className="roll" aria-hidden="true">
    {[...shown].map((c, i) => <span key={i}>{/\d/.test(c) ? <i style={{'--d': c, '--wait': i * 45 + 'ms'} as CSSProperties}>{[...'0123456789'].map(n => <b key={n}>{n}</b>)}</i> : c}</span>)}
  </span></span>;
}
