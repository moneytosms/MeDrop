import {useEffect, useRef, useState} from 'react';
import {api, errorText} from './ui';

type Step = '' | 'downloading' | 'ready' | 'failed' | 'installing' | 'browser';

// One version's way onto this computer: the words for where it is, and the next button.
export function useUpdate(version: string) {
  const [step, setStep] = useState<Step>(''), [percent, setPercent] = useState(0), [error, setError] = useState('');
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const look = async () => {
    const at = await api().UpdateProgress!();
    if (!alive.current) return;
    setPercent(at.percent);
    setStep(at.version === version ? at.state : '');
  };
  useEffect(() => {
    if (!version) return;
    setStep(''); setError('');
    void (async () => {
      if (!await api().CanInstallUpdate?.()) { if (alive.current) setStep('browser'); return; }
      await look();
    })().catch(() => {});
  }, [version]);
  useEffect(() => {
    if (step !== 'downloading') return;
    const timer = setInterval(() => void look().catch(() => { if (alive.current) setStep('failed'); }), 500);
    return () => clearInterval(timer);
  }, [step, version]);
  const start = async () => {
    setError('');
    try { await api().StartUpdate!(version); setPercent(0); setStep('downloading'); } catch { setStep('failed'); }
  };
  const install = async () => {
    setError(''); setStep('installing');
    try { await api().InstallUpdate!(); } catch (e) {
      const text = errorText(e);
      setError(text.charAt(0).toUpperCase() + text.slice(1)); setStep('ready');
    }
  };
  const words = error || (step === 'downloading' ? `Downloading ${version}, ${percent}%`
    : step === 'ready' ? `MeDrop ${version} is ready` : step === 'installing' ? `Installing ${version}`
    : step === 'failed' ? 'The download didn’t work' : `MeDrop ${version} is out`);
  const button = step === 'downloading' || step === 'installing' ? undefined
    : step === 'browser' ? <button type="button" className="primary" onClick={() => void api().DownloadUpdate?.()}>Download</button>
    : step === 'ready' ? <button type="button" className="primary" onClick={() => void install()}>Restart to update</button>
    : <button type="button" className="primary" onClick={() => void start()}>{step === 'failed' ? 'Try again' : 'Update'}</button>;
  return {words, button, busy: step === 'downloading' || step === 'installing'};
}

export function UpdateToast({version, onLater}: {version: string, onLater: () => void}) {
  const {words, button, busy} = useUpdate(version);
  return <div className="toast error-bar" role="status"><p>{words}</p>{button}{!busy && <button type="button" className="quiet" onClick={onLater}>Later</button>}</div>;
}

// Asks once, whether or not the daily check is on.
export function UpdateRow() {
  const [found, setFound] = useState(''), [answer, setAnswer] = useState('');
  const {words, button} = useUpdate(found);
  const check = async () => {
    setAnswer('Checking');
    try { const version = await api().NewerVersion!(); setFound(version); setAnswer('Up to date'); } catch { setAnswer('Couldn’t check'); }
  };
  return <div className="row">
    <span className="row-label" role="status">{found ? words : answer || 'New version'}</span>
    <span className="s-row-end">{found ? button : <button type="button" disabled={answer === 'Checking'} onClick={() => void check()}>Check now</button>}</span>
  </div>;
}
