// Everything about getting another device onto the desk.
import {useCallback, useEffect, useEffectEvent, useState, type ReactNode} from 'react';
import {NativePairCamera} from '../native-pair-camera';
import {PairCamera} from '../pair-camera';
import {deviceForm, useDevicePicture} from '../picture';
import {Confirm} from '../sync';
import {Icon, Roll, Segments, Sheet, api, baseName, clean, count, errorText, offerToGuest, pairProblem, problem, type API, type GuestNetwork, type GuestPhone, type HomeView, type Nearby, type Pairing, type Tailnet} from '../ui';
import {Figure, type Form} from './figure';

const INSTALL_SH = 'curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh';
const INSTALL_PS1 = 'irm https://moneytosms.github.io/MeDrop/install.ps1 | iex';
const WEBSITE = 'moneytosms.github.io/MeDrop';

type InstallKind = 'phone' | 'unix' | 'windows';
const KINDS: readonly (readonly [InstallKind, string])[] = [['phone', 'Android'], ['unix', 'Mac or Linux'], ['windows', 'Windows']];
type Run = (f: () => Promise<unknown>) => void;

function installKind(t: Tailnet): InstallKind {
  if (['phone', 'tablet'].includes(deviceForm(t.device, t.os))) return 'phone';
  return (t.os || '').toLowerCase().includes('win') ? 'windows' : 'unix';
}

function CopyButton({value, onError, className}: {value: string, onError: (e: unknown) => void, className?: string}) {
  const [copied, setCopied] = useState(false);
  useEffect(() => { setCopied(false); }, [value]);
  return <button type="button" className={className} onClick={() => void api().CopyText(value).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1500); }).catch(onError)}>{copied ? 'Copied' : 'Copy'}</button>;
}

// The one thing to do on the other device to get MeDrop there.
function InstallSteps({kind, onError}: {kind: InstallKind, onError: (e: unknown) => void}) {
  const value = kind === 'phone' ? WEBSITE : kind === 'windows' ? INSTALL_PS1 : INSTALL_SH;
  return <div className="install-box">
    <p>{{phone: 'Open this in its browser', unix: 'Paste this into Terminal', windows: 'Paste this into PowerShell'}[kind]}</p>
    <p className="install-cmd">{value}</p>
    <CopyButton value={value} onError={onError} className="primary"/>
  </div>;
}

// The picture of a code, or a plain word about why there is none.
export function useCode(load: () => Promise<string>, on: boolean, key = '', every = 0): {png: string, failed: boolean, again: () => void} {
  const [png, setPng] = useState(''), [failed, setFailed] = useState(false), [turn, setTurn] = useState(0);
  const start = useEffectEvent(load);
  useEffect(() => {
    setPng(''); setFailed(false);
    if (!on) return;
    let live = true;
    start().then(v => { if (live) { setPng(v); setFailed(!v); } }).catch(() => { if (live) setFailed(true); });
    // The other device may only ask while the code is fresh, and addresses change.
    const timer = every ? setInterval(() => start().then(v => { if (live && v) setPng(v); }).catch(() => {}), every) : 0;
    return () => { live = false; clearInterval(timer); };
  }, [on, key, turn, every]);
  return {png, failed, again: () => setTurn(t => t + 1)};
}
export const usePairingCode = (on: boolean) => useCode(() => api().PairingCode().then(c => c.qr_png), on, '', 45_000);

function Code({code, label}: {code: ReturnType<typeof useCode>, label: string}) {
  return code.png ? <img className="qr" src={'data:image/png;base64,' + code.png} alt={label}/>
    : <div className="qr qr-wait">{code.failed && <><p>Couldn’t load the code</p><button type="button" onClick={code.again}>Try again</button></>}</div>;
}

export const canPair = (home: HomeView) => (home.listening.on || !!home.listening.fixed) && home.listening.reachable;

type View = 'found' | 'guest' | 'help' | {install: Tailnet};

export function AddSheet({home, start, offer, error, run, onClose}: {
  home: HomeView, start?: 'guest' | 'help', offer: string[], error?: string, run: Run, onClose: () => void,
}) {
  const [view, setView] = useState<View>(start || 'found');
  const [trouble, setTrouble] = useState('');
  const back = start ? undefined : () => { setTrouble(''); setView('found'); };
  const onError = (e: unknown) => setTrouble(problem(e));
  const shared = {onClose, onBack: view === 'found' ? undefined : back, error: trouble || error};
  if (view === 'guest') return <GuestSheet home={home} offer={offer} {...shared}/>;
  if (view === 'help') return <Sheet key="help" title="It isn’t showing up?" className="wide" {...shared}><Help home={home} run={run} onError={onError}/></Sheet>;
  if (typeof view === 'object') return <Sheet key="install" title={'Get MeDrop on ' + clean(view.install.name)} {...shared}><InstallSteps kind={installKind(view.install)} onError={onError}/></Sheet>;
  return <Sheet key="found" title="Add a device" className="wide" {...shared}><Found home={home} run={run} go={setView}/></Sheet>;
}

function Found({home, run, go}: {home: HomeView, run: Run, go: (v: View) => void}) {
  const {on, fixed} = home.listening, ready = canPair(home);
  const [scan, setScan] = useState<'' | 'web' | 'native'>('');
  const code = usePairingCode(ready);
  const found = (card: string) => { setScan(''); run(() => api().PairWith('', '', card)); };
  const near = home.nearby.filter(n => !n.app), tailnet = home.tailnet || [];
  return <>
    {near.length + tailnet.length > 0 ? <div className="found" role="group" aria-label="Found">
      {near.map(n => <FoundDevice key={n.address} device={n} line="Ready to add" plus onClick={() => run(() => api().PairWith(n.name, n.address, ''))}/>)}
      {tailnet.map(t => <FoundDevice key={'t' + t.name} device={t} line={t.online ? 'Needs MeDrop' : 'Offline'} onClick={() => go({install: t})}/>)}
    </div> : <p className="hint">Open MeDrop on your other device. It shows up here.</p>}
    <div className="scan">
      {scan ? <div className="scan-camera">{scan === 'native' ? <NativePairCamera getAPI={api} onCard={found}/> : <PairCamera onCard={found} fallback="Scan from the other device instead"/>}</div>
        : ready ? <Code code={code} label="Code to scan with the other device"/>
        : <div className="qr qr-wait"><Icon name="close" size={28}/></div>}
      <div className="scan-words">
        <strong>{scan ? 'Hold its code in front of the camera' : ready ? 'Scan this with MeDrop on the other device' : on || fixed ? 'Connect to Wi-Fi first' : 'Others can’t find this device'}</strong>
        {!ready && !on && !fixed && <button type="button" className="primary" onClick={() => run(() => api().SetReceiving(true))}>Turn on receiving</button>}
        <button type="button" onClick={() => { if (scan) setScan(''); else void api().NativePairingCameraAvailable().catch(() => false).then(yes => setScan(yes ? 'native' : 'web')); }}>{scan ? 'Show my code' : 'Scan its code'}</button>
      </div>
    </div>
    <div className="rows more-ways">
      <button type="button" className="row bare" onClick={() => go('guest')}><span className="row-label">A phone without MeDrop<small>It opens a page in its browser. iPhones too.</small></span><Icon name="next"/></button>
      <button type="button" className="row bare" onClick={() => go('help')}><span className="row-label">It isn’t showing up?</span><Icon name="next"/></button>
    </div>
  </>;
}

function FoundDevice({device, line, plus, onClick}: {device: Nearby | Tailnet, line: string, plus?: boolean, onClick: () => void}) {
  return <button type="button" className="found-device bare" aria-label={clean(device.name) + ', ' + line} data-dim={!plus || undefined} onClick={onClick}>
    <Figure form={deviceForm(device.device, device.os)} height={76} off>{plus && <span className="fig-plus"><Icon name="plus" size={18}/></span>}</Figure>
    <strong className="cut"><bdi>{clean(device.name)}</bdi></strong><small>{line}</small>
  </button>;
}

const GUEST_NETWORKS: readonly (readonly [GuestNetwork, string])[] = [['lan', 'Same Wi-Fi'], ['mesh', 'Tailscale']];

// What the phone on the page has been handed so far.
function phoneLine(p: GuestPhone) {
  const phone = p.name === 'Web browser' ? 'browser' : p.name;
  if (p.file && (p.percent || 0) < 100) return <>Sending <bdi>{clean(p.file)}</bdi> to the {phone}, {p.percent || 0}%</>;
  return p.sent ? 'Sent ' + count(p.sent, 'file') + ' to the ' + phone : 'A phone opened the page';
}

// A page any phone can open: it takes the offered files and can send some back.
function GuestSheet({home, offer, onClose, onBack, error}: {home: HomeView, offer: string[], onClose: () => void, onBack?: () => void, error?: string}) {
  const {guest} = home;
  const [state, setState] = useState<'opening' | 'open' | 'closed' | 'failed'>(guest ? 'open' : 'opening');
  const [trouble, setTrouble] = useState('');
  const network: GuestNetwork = guest?.network === 'mesh' ? 'mesh' : 'lan';
  const bothNetworks = !!guest?.networks?.includes('lan') && !!guest?.networks?.includes('mesh');
  const guestError = (e: unknown) => {
    const msg = errorText(e);
    return /not available yet/.test(msg) ? 'Not ready in this version yet' : /tailscale/i.test(msg) ? 'Connect to Tailscale first' : /network|wi-?fi/i.test(msg) ? 'Connect to Wi-Fi first' : problem(e);
  };
  const open = (paths: string[], chosen?: GuestNetwork) => {
    setTrouble('');
    setState('opening');
    const req = chosen && api().OpenGuestOn ? api().OpenGuestOn!(paths, chosen) : api().OpenGuest(paths);
    req.then(() => setState('open')).catch(e => { setTrouble(guestError(e)); setState('failed'); });
  };
  const switchNetwork = (next: GuestNetwork) => {
    if (!guest || next === network) return;
    setTrouble('');
    const req = api().SetGuestNetwork ? api().SetGuestNetwork!(next) : api().OpenGuest(offer);
    req.catch(e => setTrouble(guestError(e)));
  };
  const first = useEffectEvent(() => { if (!guest) open(offer); });
  useEffect(() => { first(); }, []);
  const url = guest?.url || '';
  const seen = useEffectEvent(() => { if (!url && state === 'open') setState('closed'); });
  useEffect(() => { const t = setTimeout(() => seen(), url ? 0 : 1500); return () => clearTimeout(t); }, [url, state]);
  const code = useCode(() => api().QRCode(url), !!url, url);
  const files = guest?.files || [], until = guest && new Date(guest.expires);
  return <Sheet title="A phone without MeDrop" pin="guest" className="wide" onClose={onClose} onBack={onBack} error={trouble || error}>
    <div className="scan">
      {url ? <Code code={code} label="Code to scan with the phone’s camera"/> : <div className="qr qr-wait">{state === 'opening' && <span className="wait-line" role="progressbar" aria-label="Opening"/>}</div>}
      <div className="scan-words">
        {url ? <>
          <strong>Scan this with the phone’s camera</strong>
          {bothNetworks && <Segments label="Network" options={GUEST_NETWORKS} value={network} onChange={switchNetwork}/>}
          <p className="hint">{files.length ? <>It gets {files.length > 1 ? count(files.length, 'file') : <bdi>{clean(baseName(files[0]!))}</bdi>} and can send files back.</> : 'It can send files to this device.'} {network === 'mesh' ? 'It has to be on Tailscale.' : 'It has to be on the same Wi-Fi.'}</p>
          <p className="guest-state" role="status">{guest!.visited ? <><span className="live-dot" aria-hidden="true"/><span>{guest!.phones?.[0] ? phoneLine(guest!.phones[0]) : 'A phone opened the page'}</span></> : 'Nobody opened it yet'}</p>
          {until && !Number.isNaN(until.getTime()) && <small>Open until {until.toLocaleTimeString([], {hour: 'numeric', minute: '2-digit'})}</small>}
        </> : <strong>{state === 'opening' ? 'Opening the page' : state === 'closed' ? 'The page is closed' : 'The page didn’t open'}</strong>}
      </div>
    </div>
    <div className="pair">
      {url ? <>
        <button type="button" onClick={() => void api().ChooseFiles().then(p => { if (p?.length) { setTrouble(''); return offerToGuest(guest, p); } }).catch(e => setTrouble(guestError(e)))}>{guest!.visited ? 'Add files' : files.length ? 'Choose other files' : 'Choose files to give'}</button>
        <button type="button" onClick={() => void api().CloseGuest().then(onClose).catch(e => setTrouble(problem(e)))}>Close the page</button>
      </> : <button type="button" className="primary" disabled={state === 'opening'} onClick={() => open(offer)}>{state === 'closed' ? 'Open it again' : 'Try again'}</button>}
    </div>
  </Sheet>;
}

type PrivateInterface = {name: string, address: string, vpn: boolean};
type ConnectionAPI = API & {
  PrivateInterfaces(): Promise<PrivateInterface[]>; TailscaleCandidates(): Promise<{available: boolean}>;
  CanStartDaemon(): Promise<boolean>; StartPrivateDaemon(address: string): Promise<boolean>;
};
const net = () => api() as ConnectionAPI;

function Help({home, run, onError}: {home: HomeView, run: Run, onError: (e: unknown) => void}) {
  const [nets, setNets] = useState<PrivateInterface[]>([]);
  const [tailscale, setTailscale] = useState<boolean>();
  const [canStart, setCanStart] = useState(false);
  const [busy, setBusy] = useState(false);
  const [kind, setKind] = useState<InstallKind>('phone');
  const [typed, setTyped] = useState('');
  const [mode, setMode] = useState<'auto' | 'one'>(home.listening.fixed ? 'one' : 'auto');
  const [chosen, setChosen] = useState(''), [tail, setTail] = useState('49821');
  const [asking, setAsking] = useState(false);
  const [notice, setNotice] = useState('');
  const check = useCallback(async () => {
    setBusy(true);
    const [list, ts, can] = await Promise.all([
      net().PrivateInterfaces().catch(() => []), net().TailscaleCandidates().then(t => !!t?.available).catch(() => undefined), net().CanStartDaemon().catch(() => false),
    ]);
    const next = Array.isArray(list) ? list : [];
    setNets(next); setTailscale(ts); setCanStart(!!can); setBusy(false);
    setChosen(cur => next.some(i => i.address === cur) ? cur : next[0]?.address || '');
  }, []);
  useEffect(() => { void check(); }, [check]);
  const wifi = nets.some(i => !i.vpn), mesh = !!tailscale || nets.some(i => i.vpn);
  const receiving = home.listening.on || !!home.listening.fixed;
  const useOne = () => {
    const n = Number(tail);
    if (!chosen || !Number.isInteger(n) || n < 1 || n > 65535) { setNotice('Use a number from 1 to 65535'); return; }
    setNotice('');
    void net().StartPrivateDaemon((chosen.includes(':') ? `[${chosen}]` : chosen) + ':' + n)
      .then(started => { if (started) { setNotice('MeDrop uses only this address now'); void check(); } })
      .catch(e => setNotice(/already running/.test(errorText(e)) ? 'This can’t change while MeDrop is running' : 'That address didn’t work'));
  };
  const code = home.self.fingerprint.match(/.{1,4}/g)?.join(' ') || '';
  const own = home.self.address || '';
  const line = (name: string, ok: boolean, children: ReactNode) => <div className="row"><span>{name}</span><span className="help-state">{ok && <span className="live-dot" aria-hidden="true"/>}{children}</span></div>;
  return <div className="help">
    <section>
      <p className="hint">Open MeDrop on both devices. Both need the same Wi-Fi, or both need Tailscale.</p>
      <div className="rows">
        {line('Wi-Fi', wifi, wifi ? 'Connected' : 'Not connected')}
        {line('Tailscale', mesh, mesh ? 'Connected' : tailscale === undefined ? 'Not installed' : 'Not connected')}
        {line('Receiving', receiving, receiving ? 'On' : <button type="button" onClick={() => run(() => api().SetReceiving(true))}>Turn on</button>)}
      </div>
      <button type="button" className="help-check" disabled={busy} onClick={() => void check()}>{busy ? 'Checking' : 'Check again'}</button>
    </section>
    <section>
      <h2>Get MeDrop on it</h2>
      <Segments label="Kind of device" options={KINDS} value={kind} onChange={setKind}/>
      <InstallSteps kind={kind} onError={onError}/>
    </section>
    <section>
      <h2>Connect by address</h2>
      <form className="help-field" onSubmit={e => { e.preventDefault(); const to = typed.trim(); if (to) run(() => api().PairWith('', to.includes(':') ? to : to + ':49821', '')); }}>
        <input type="text" aria-label="Address of the other device" placeholder="192.168.1.20" spellCheck={false} value={typed} onChange={e => setTyped(e.target.value)}/>
        <button disabled={!typed.trim()}>Connect</button>
      </form>
      <p className="hint">You find it on the other device, in this same place.</p>
      {own && !own.startsWith('127.') && <div className="row"><span className="row-label">Address of this device<small>{own}</small></span><CopyButton value={own} onError={onError}/></div>}
      <div className="row"><span className="row-label">Code of this device<small className="long-code">{code}</small></span><CopyButton value={code} onError={onError}/></div>
    </section>
    <section>
      <h2>Network</h2>
      <Segments label="Network" options={[['auto', 'Automatic'], ['one', 'One address']] as const} value={mode} onChange={m => { setNotice(''); setMode(m); }}/>
      <p className="hint">{mode === 'auto' ? 'MeDrop picks the best connection.' : 'MeDrop is reachable on this address only.'}</p>
      {mode === 'auto' ? canStart && (home.listening.fixed || !home.listening.reachable) && <button type="button" onClick={() => setAsking(true)}>Use automatic</button>
        : <div className="help-field">
          <select aria-label="Address on this computer" value={chosen} onChange={e => setChosen(e.target.value)}>
            {!nets.length && <option value="">No address found</option>}
            {nets.map(i => <option key={i.address} value={i.address}>{clean(i.name)} · {i.address}{i.vpn ? ' (Tailscale)' : ''}</option>)}
          </select>
          <input type="text" inputMode="numeric" className="help-tail" aria-label="Number after the address" value={tail} onChange={e => setTail(e.target.value)}/>
          <button type="button" disabled={!canStart || !chosen} onClick={useOne}>Use</button>
        </div>}
      {notice && <p role="status" className="hint">{notice}</p>}
    </section>
    {asking && <Confirm title="Use automatic connection?" body="MeDrop starts again and picks the best connection for you." action="Use automatic" onCancel={() => setAsking(false)}
      onConfirm={() => { setAsking(false); void api().RestartEngine().then(() => { setNotice('MeDrop picks the connection now'); void check(); }).catch(onError); }}/>}
  </div>;
}

// Two devices meet: light runs between them until both people said yes.
export function PairingSheet({pairing, home, error, run}: {pairing: Pairing, home: HomeView, error?: string, run: Run}) {
  const {id, state} = pairing, name = clean(pairing.name);
  const close = () => run(() => api().CancelPairing(id));
  const finished = useEffectEvent(close);
  useEffect(() => {
    if (state !== 'done') return;
    const timer = setTimeout(() => finished(), 1600);
    return () => clearTimeout(timer);
  }, [state]);
  const ended = state === 'failed' || state === 'declined';
  return <Sheet title={name} onClose={close} error={error}>
    <div className="center">
      <Meet form={deviceForm(pairing.device)} self={home.self} name={name} state={state}/>
      {pairing.code && (state === 'compare' || state === 'waiting') && <output><Roll className="code" value={pairing.code.slice(0, 3) + ' ' + pairing.code.slice(3)}/></output>}
      <p role="status">{{connecting: 'Connecting', compare: 'Same code on both?', waiting: 'Now say yes on the other one', done: 'Connected', declined: 'Not connected', failed: pairProblem(pairing.reason)}[state]}</p>
    </div>
    {state === 'compare' && <div className="stack">
      <button type="button" className="primary" onClick={() => run(() => api().ConfirmPairing(id, true))}>Yes, it’s mine</button>
      <button type="button" onClick={() => run(() => api().ConfirmPairing(id, false))}>Yes, it’s someone else’s</button>
      <button type="button" className="quiet" onClick={close}>No</button>
    </div>}
    {ended && <button type="button" onClick={close}>Close</button>}
  </Sheet>;
}
function Meet({form, self, name, state}: {form: Form, self: HomeView['self'], name: string, state: Pairing['state']}) {
  const picture = useDevicePicture(self.fingerprint, self.picture);
  return <div className="meet" data-state={state} aria-hidden="true">
    <Figure form="laptop" height={104} name={clean(self.name)} picture={picture}/>
    <span className="meet-way">{state === 'done' ? <Icon name="check" size={26}/> : state === 'failed' || state === 'declined' ? <Icon name="close" size={22}/> : <i/>}</span>
    <Figure form={form} height={104} name={name} off={state !== 'done'}/>
  </div>;
}
