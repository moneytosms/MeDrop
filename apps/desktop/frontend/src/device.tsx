// One device from close by. The scene has already moved the device itself; this is what stands next to it.
import {useEffect, useEffectEvent, useRef, useState} from 'react';
import './device.css';
import {closeUp} from './desk/layout';
import type {Status} from './desk/stander';
import {DeviceAccess, DeviceSync} from './device-tools';
import {deviceForm} from './picture';
import {Icon, Segments, Sheet, active, api, clean, count, isTextField, personLabel, sendProblem, sendReason, stopped, type Person, type Sending} from './ui';

const CHOSEN_PREFIX = 'medrop-chosen-pic:';

function readChosen(pin: string, version?: string): boolean {
  if (!version) return false;
  try { return localStorage.getItem(CHOSEN_PREFIX + pin) === version; } catch { return false; }
}
function writeChosen(pin: string, version?: string) {
  try {
    if (version) localStorage.setItem(CHOSEN_PREFIX + pin, version);
    else localStorage.removeItem(CHOSEN_PREFIX + pin);
  } catch { /* unavailable in this WebView */ }
}
const jobName = (s: Sending) => s.kind !== 'file' ? 'Text' : s.files > 1 ? count(s.files, 'file') : clean(s.name);

export function DevicePage({person, sending, rates, status, error, onClearError, run, send, onBack}: {
  person: Person,
  sending: Sending[],
  rates: Record<string, string>,
  status: Status,
  error?: string,
  onClearError: () => void,
  run: (f: () => Promise<unknown>) => void,
  send: (paths: string[], text?: string) => void,
  onBack: () => void,
}) {
  const label = personLabel(person);
  const [editing, setEditing] = useState(false);
  const [draftName, setDraftName] = useState(label);
  const [text, setText] = useState<string>();
  const [showCode, setShowCode] = useState(false);
  const [copiedCode, setCopiedCode] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [notice, setNotice] = useState('');
  const [chosenPic, setChosenPic] = useState(() => readChosen(person.fingerprint, person.picture));
  const [win, setWin] = useState(() => ({w: innerWidth, h: innerHeight}));
  const pendingChoose = useRef<{from: string, at: number} | null>(null);
  const inputRef = useRef<HTMLInputElement>(null), page = useRef<HTMLElement>(null);

  useEffect(() => {
    const seen = () => setWin({w: innerWidth, h: innerHeight});
    addEventListener('resize', seen);
    page.current?.focus({preventScroll: true});
    return () => removeEventListener('resize', seen);
  }, []);
  useEffect(() => { if (!editing) setDraftName(label); }, [label, editing]);
  useEffect(() => { if (editing) { inputRef.current?.focus(); inputRef.current?.select(); } }, [editing]);

  // If ChoosePicture finished and the engine reported a new picture version, mark it as chosen.
  useEffect(() => {
    const pending = pendingChoose.current;
    if (pending && Date.now() - pending.at < 10_000 && person.picture && person.picture !== pending.from) {
      pendingChoose.current = null;
      writeChosen(person.fingerprint, person.picture);
      setChosenPic(true);
    } else if (!person.picture) {
      pendingChoose.current = null;
      writeChosen(person.fingerprint, undefined);
      setChosenPic(false);
    } else {
      if (pending && Date.now() - pending.at >= 10_000) pendingChoose.current = null;
      setChosenPic(readChosen(person.fingerprint, person.picture));
    }
  }, [person.fingerprint, person.picture]);

  useEffect(() => {
    if (!notice) return;
    const t = setTimeout(() => setNotice(''), 2500);
    return () => clearTimeout(t);
  }, [notice]);

  const onKey = useEffectEvent((e: KeyboardEvent) => {
    if (e.key !== 'Escape' || e.defaultPrevented || editing || text !== undefined || showCode) return;
    if (document.querySelector('dialog[open]')) return;
    if (isTextField(e.target) || isTextField(document.activeElement)) return;
    e.preventDefault();
    onBack();
  });
  useEffect(() => {
    addEventListener('keydown', onKey);
    return () => removeEventListener('keydown', onKey);
  }, []);

  const saveName = () => {
    if (!editing) return;
    const next = draftName.trim();
    setEditing(false);
    if (next === label) return;
    run(() => api().SetLabel(person.name, person.fingerprint, next));
  };
  const cancelName = () => { setDraftName(label); setEditing(false); };

  const jobs = sending.filter(s => s.fingerprint === person.fingerprint);
  const setMine = (mine: boolean) => { if (mine !== person.mine) run(() => api().SetMine(person.name, person.fingerprint, mine)); };
  const sendClipboard = () => run(async () => {
    setNotice('');
    const raw = await api().PasteClipboard?.() || '';
    if (!raw.trim()) { setNotice('Nothing to send'); return; }
    send([], raw);
  });
  const choosePicture = () => run(async () => {
    pendingChoose.current = {from: person.picture || '', at: Date.now()};
    try { await api().ChoosePicture(person.name, person.fingerprint); }
    catch (e) { pendingChoose.current = null; throw e; }
  });
  const resetPicture = () => run(async () => {
    pendingChoose.current = null;
    await api().ResetPicture(person.name, person.fingerprint);
    writeChosen(person.fingerprint, undefined);
    setChosenPic(false);
  });
  const formattedCode = person.fingerprint.match(/.{1,4}/g)?.join(' ') || person.fingerprint;
  const showResetPic = person.picture_chosen !== undefined ? person.picture_chosen : (chosenPic && !!person.picture);
  const spot = closeUp(win.w, win.h, deviceForm(person.device, person.os));

  return <section className="page device-page" ref={page} tabIndex={-1} data-pin={person.fingerprint} aria-label={label}>
    <button type="button" className="page-back" onClick={onBack} aria-label="Back"><Icon name="back" size={18}/>Back</button>
    <div className="page-picture" style={{left: spot.x, top: spot.feet + 26}}>
      <button type="button" onClick={choosePicture}>Change picture</button>
      {showResetPic && <button type="button" className="quiet" onClick={resetPicture}>Use its own</button>}
    </div>
    <div className="page-panel" style={{left: spot.panel}}><div className="page-inner">
      <div className="device-heading">
        <div className="device-title-row">
          {editing ? <input
            ref={inputRef}
            type="text"
            className="inline-rename device-rename"
            aria-label="Device name"
            value={draftName}
            onChange={e => setDraftName(e.target.value)}
            onBlur={saveName}
            onKeyDown={e => {
              if (e.key === 'Enter') { e.preventDefault(); saveName(); }
              else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); cancelName(); }
            }}
          /> : <>
            <h1 onClick={() => setEditing(true)}><bdi>{label}</bdi></h1>
            <button type="button" className="icon" aria-label="Rename device" onClick={() => setEditing(true)}><Icon name="pencil" size={16}/></button>
          </>}
        </div>
        {status.text && <p className={'status-line' + (status.tone === 'bad' ? ' error' : '')}>{status.tone === 'live' && <span className="live-dot" aria-hidden="true"/>}{status.text}</p>}
      </div>

      <div className="device-actions">
        <button type="button" className="primary" onClick={() => run(async () => { const picked = await api().ChooseFiles(); if (picked?.length) send(picked); })}><Icon name="file" size={16}/>Send files</button>
        <button type="button" onClick={() => run(async () => { const picked = await api().ChooseFolder(); if (picked) send([picked]); })}><Icon name="folder" size={16}/>Folder</button>
        <button type="button" onClick={() => setText('')}><Icon name="text" size={16}/>Text</button>
        <button type="button" onClick={sendClipboard}><Icon name="clipboard" size={16}/>Clipboard</button>
      </div>
      {notice && <p role="status" className="hint">{notice}</p>}
      {error && text === undefined && !showCode && <div className="error-bar" role="alert"><p className="error">{error}</p><button type="button" className="quiet" onClick={onClearError}>Dismiss</button></div>}

      {jobs.some(s => active(s) || stopped(s)) && <div className="jobs">
        {jobs.filter(active).map(s => <div className="job" key={s.id}>
          <span className="job-words">
            <strong className="cut"><bdi>{jobName(s)}</bdi></strong>
            <small>{s.state === 'paused' ? 'Paused' : rates[s.id] || {asking: 'Waiting for a yes', waiting: person.presence === 'away' ? 'Sends when it’s back' : sendReason(s.error) || 'Waiting'}[s.state] || 'Sending'}</small>
            <span className="dev-line" aria-hidden="true"><i style={{transform: `scaleX(${s.bytes ? Math.max(.02, Math.min(.97, s.sent / s.bytes)) : .02})`}}/></span>
          </span>
          {s.state === 'paused' ? <button type="button" onClick={() => run(() => api().QueueAction(s.id, 'resume'))}>Resume</button>
            : <button type="button" onClick={() => run(() => api().QueueAction(s.id, 'pause'))}>Pause</button>}
          <button type="button" className="quiet" onClick={() => run(() => api().QueueAction(s.id, 'cancel'))}>Cancel</button>
        </div>)}
        {jobs.filter(stopped).map(s => <div className="job" key={s.id}>
          <span className="job-words"><strong className="cut error">{sendProblem(s)}</strong><small className="cut"><bdi>{jobName(s)}</bdi></small></span>
          <button type="button" onClick={() => run(() => api().QueueAction(s.id, 'retry'))}>Try again</button>
          <button type="button" className="quiet" onClick={() => run(() => api().QueueAction(s.id, 'discard'))}>Clear</button>
        </div>)}
      </div>}

      <DeviceSync person={person} run={run}/>

      <div className="device-section">
        <h2>This device</h2>
        <div className="row">
          <span>Whose is it</span>
          <Segments inline label="Whose is it" options={[['mine', 'Mine'], ['theirs', 'Someone else’s']] as const} value={person.mine ? 'mine' : 'theirs'} onChange={v => setMine(v === 'mine')}/>
        </div>
        <DeviceAccess person={person} run={run}/>
        <div className="row">
          <span>Security code</span>
          <button type="button" className="link" onClick={() => { setCopiedCode(false); setShowCode(true); }}>Show</button>
        </div>
        <div className="row">
          <button type="button" className={`link remove-btn${removing ? ' danger' : ''}`} onClick={() => {
            if (removing) run(async () => { await api().Revoke(person.name, person.fingerprint); onBack(); });
            else setRemoving(true);
          }}>{removing ? 'Really remove?' : <span>Remove <bdi>{label}</bdi></span>}</button>
          {removing && <button type="button" className="quiet" onClick={() => setRemoving(false)}>Cancel</button>}
        </div>
      </div>
    </div></div>

    {text !== undefined && <TextSheet title={label} pin={person.fingerprint} text={text} error={error} onChange={setText} onClose={() => setText(undefined)} onSend={() => { send([], text); setText(undefined); }}/>}

    {showCode && <Sheet title="Security code" pin={person.fingerprint} onClose={() => setShowCode(false)}>
      <p className="security-code"><code>{formattedCode}</code></p>
      <button type="button" onClick={() => run(async () => {
        await api().CopyText(formattedCode);
        setCopiedCode(true);
        setTimeout(() => setCopiedCode(false), 1500);
      })}>{copiedCode ? 'Copied' : 'Copy'}</button>
    </Sheet>}
  </section>;
}

export function TextSheet({title, pin, text, error, onChange, onClose, onSend}: {
  title: string, pin?: string, text: string, error?: string, onChange: (text: string) => void, onClose: () => void, onSend: () => void,
}) {
  return <Sheet title={title} pin={pin} onClose={onClose} error={error}>
    <form className="stack" onSubmit={e => { e.preventDefault(); if (text) onSend(); }}>
      <textarea aria-label="Text" rows={5} value={text} onChange={e => onChange(e.target.value)} onKeyDown={e => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) e.currentTarget.form!.requestSubmit(); }}/>
      <button className="primary" disabled={!text}>Send</button>
    </form>
  </Sheet>;
}
