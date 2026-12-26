import {useEffect, useEffectEvent, useRef, useState} from 'react';
import './device.css';
import {DeviceSync, DeviceAccess} from './device-tools';
import {DeviceFigure} from './picture';
import {Icon, Sheet, active, api, clean, count, dropTarget, isTextField, personLabel, sendProblem, stopped, type Person, type Sending} from './ui';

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

export function DevicePage({person, sending, rates, statusText, statusTone, error, onClearError, run, send, onBack}: {
  person: Person,
  sending: Sending[],
  rates: Record<string, string>,
  statusText: string,
  statusTone?: 'live' | 'bad' | 'muted',
  error?: string,
  onClearError: () => void,
  run: (f: () => Promise<unknown>) => void,
  send: (p: Person, paths: string[], text?: string) => void,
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
  const pendingChoose = useRef<{from: string, at: number} | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!editing) setDraftName(label);
  }, [label, editing]);

  useEffect(() => {
    if (editing) {
      inputRef.current?.focus();
      inputRef.current?.select();
    }
  }, [editing]);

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
  const cancelName = () => {
    setDraftName(label);
    setEditing(false);
  };

  const jobs = sending.filter(s => s.fingerprint === person.fingerprint);
  const runningJobs = jobs.filter(active);
  const failedJobs = jobs.filter(stopped);
  const setMine = (mine: boolean) => {
    if (mine !== person.mine) run(() => api().SetMine(person.name, person.fingerprint, mine));
  };
  const sendClipboard = () => run(async () => {
    setNotice('');
    const paste = api().PasteClipboard;
    const raw = paste ? await paste() : '';
    if (!raw || !raw.trim()) {
      setNotice('Nothing to send');
      return;
    }
    send(person, [], raw);
  });
  const choosePicture = () => run(async () => {
    pendingChoose.current = {from: person.picture || '', at: Date.now()};
    try {
      await api().ChoosePicture(person.name, person.fingerprint);
    } catch (e) {
      pendingChoose.current = null;
      throw e;
    }
  });
  const resetPicture = () => run(async () => {
    pendingChoose.current = null;
    await api().ResetPicture(person.name, person.fingerprint);
    writeChosen(person.fingerprint, undefined);
    setChosenPic(false);
  });
  const formattedCode = person.fingerprint.match(/.{1,4}/g)?.join(' ') || person.fingerprint;
  const showResetPic = person.picture_chosen !== undefined ? person.picture_chosen : (chosenPic && !!person.picture);

  return <section className="device-page" data-pin={person.fingerprint} style={dropTarget} aria-label={label}>
    <div className="device-top">
      <button className="quiet back-btn" onClick={onBack} aria-label="Back"><Icon name="back" size={18}/>Back</button>
    </div>
    <div className="device-layout">
      <div className="device-stage">
        <div className="device-hero-wrap">
          <DeviceFigure name={label} device={person.device} os={person.os} pin={person.fingerprint} version={person.picture} size="hero"/>
        </div>
        <div className="device-pic-actions">
          <button onClick={choosePicture}>Change picture</button>
          {showResetPic && <button className="quiet" onClick={resetPicture}>Use its own</button>}
        </div>
      </div>

      <div className="device-info">
        <div className="device-heading">
          <div className="device-title-row">
            {editing ? <input
              ref={inputRef}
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
              <button className="icon rename-btn" aria-label="Rename device" onClick={() => setEditing(true)}><Icon name="pencil" size={15}/></button>
            </>}
          </div>
          {statusText && <p className={`status-line ${statusTone === 'bad' ? 'error' : statusTone === 'live' ? 'is-live' : 'is-muted'}`}>
            {statusTone === 'live' && <span className="live-dot" aria-hidden="true"/>}
            {statusText}
          </p>}
        </div>

        <div className="device-actions">
          <button className="primary" onClick={() => run(async () => { const picked = await api().ChooseFiles(); if (picked?.length) send(person, picked); })}><Icon name="file" size={16}/>Send files</button>
          <button onClick={() => run(async () => { const picked = await api().ChooseFolder(); if (picked) send(person, [picked]); })}><Icon name="folder" size={16}/>Folder</button>
          <button onClick={() => setText('')}><Icon name="text" size={16}/>Text</button>
          <button onClick={sendClipboard}><Icon name="clipboard" size={16}/>Clipboard</button>
        </div>
        {notice && <p role="status" className="hint">{notice}</p>}
        {error && text === undefined && !showCode && <div className="error-bar" role="alert"><p className="error">{error}</p><button className="quiet" onClick={onClearError}>Dismiss</button></div>}

        {(runningJobs.length > 0 || failedJobs.length > 0) && <div className="device-section">
          <div className="rows">
            {runningJobs.map(s => {
              const rate = rates[s.id];
              const canPause = s.state === 'waiting' || s.state === 'asking' || s.state === 'sending';
              const canResume = s.state === 'paused';
              return <div className="row" key={s.id}>
                <span className="send-info">
                  <span className="cut"><bdi>{s.kind !== 'file' ? 'Text' : s.files > 1 ? count(s.files, 'file') : clean(s.name)}</bdi></span>
                  <small>{canResume ? 'Paused' : rate || (s.state === 'asking' ? 'Waiting for a yes' : s.state === 'waiting' ? 'Waiting' : 'Sending')}</small>
                </span>
                <span className="row-actions">
                  {canPause && <button className="link" onClick={() => run(() => api().QueueAction(s.id, 'pause'))}>Pause</button>}
                  {canResume && <button className="link" onClick={() => run(() => api().QueueAction(s.id, 'resume'))}>Resume</button>}
                  <button className="link" onClick={() => run(() => api().QueueAction(s.id, 'cancel'))}>Cancel</button>
                </span>
              </div>;
            })}
            {failedJobs.map(s => <div className="row" key={s.id}>
              <span className="send-info">
                <span className="cut error">{sendProblem(s)}</span>
                <small><bdi>{s.kind !== 'file' ? 'Text' : s.files > 1 ? count(s.files, 'file') : clean(s.name)}</bdi></small>
              </span>
              <span className="row-actions">
                <button className="link" onClick={() => run(() => api().QueueAction(s.id, 'discard'))}>Clear</button>
                <button className="link" onClick={() => run(() => api().QueueAction(s.id, 'retry'))}>Try again</button>
              </span>
            </div>)}
          </div>
        </div>}

        <DeviceSync person={person} run={run}/>

        <div className="device-section">
          <h2>This device</h2>
          <div className="rows device-rows">
            <div className="row">
              <span>Whose is it</span>
              <div className="segments inline-segments" role="group" aria-label="Whose is it">
                <button aria-pressed={person.mine} onClick={() => setMine(true)}>Mine</button>
                <button aria-pressed={!person.mine} onClick={() => setMine(false)}>Someone else’s</button>
              </div>
            </div>
            <DeviceAccess person={person} run={run}/>
            <div className="row">
              <span>Security code</span>
              <button className="link" onClick={() => { setCopiedCode(false); setShowCode(true); }}>Show</button>
            </div>
            <div className="row remove-row">
              <button className={`link ${removing ? 'danger' : 'remove-btn'}`} onClick={() => {
                if (removing) run(async () => { await api().Revoke(person.name, person.fingerprint); onBack(); });
                else setRemoving(true);
              }}>{removing ? 'Really remove?' : <span>Remove <bdi>{label}</bdi></span>}</button>
              {removing && <button className="quiet" onClick={() => setRemoving(false)}>Cancel</button>}
            </div>
          </div>
        </div>
      </div>
    </div>

    {text !== undefined && <Sheet title={label} pin={person.fingerprint} onClose={() => setText(undefined)} error={error}>
      <form className="stack" onSubmit={e => { e.preventDefault(); if (text) { send(person, [], text); setText(undefined); } }}>
        <textarea aria-label="Text" autoFocus rows={5} value={text} onChange={e => setText(e.target.value)} onKeyDown={e => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) e.currentTarget.form!.requestSubmit(); }}/>
        <button className="primary" disabled={!text}>Send</button>
      </form>
    </Sheet>}

    {showCode && <Sheet title="Security code" pin={person.fingerprint} onClose={() => setShowCode(false)}>
      <p className="security-code"><code>{formattedCode}</code></p>
      <button onClick={() => run(async () => {
        await api().CopyText(formattedCode);
        setCopiedCode(true);
        setTimeout(() => setCopiedCode(false), 1500);
      })}>{copiedCode ? 'Copied' : 'Copy'}</button>
    </Sheet>}
  </section>;
}
