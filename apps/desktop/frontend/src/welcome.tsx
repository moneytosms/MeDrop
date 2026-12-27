// First run: what to call this computer, what it is and who can send to it.
import {useState} from 'react';
import {Figure} from './desk/figure';
import {deviceForm} from './picture';
import {COMPUTER_KINDS, Segments, Sheet, Switch, api, problem, type HomeView, type Visibility} from './ui';

export function Welcome({home, onDone}: {home: HomeView, onDone: (addDevice: boolean) => void}) {
  const [name, setName] = useState(home.self.name);
  const [kind, setKind] = useState('laptop');
  const [who, setWho] = useState<Visibility>('everyone');
  const [login, setLogin] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const save = async () => {
    setBusy(true);
    setError('');
    try {
      if (name.trim() && name.trim() !== home.self.name) await api().SetMyName(name.trim());
      await api().SetVisibility(who);
      if (login) await api().InstallAutostart();
      // Last: saving the kind is what ends first run.
      await api().SetMyKind(kind);
      onDone(true);
    } catch (e) {
      setError(problem(e));
      setBusy(false);
    }
  };
  const skip = () => {
    // Saved, so the questions do not come back at the next start.
    void api().SetMyKind('').catch(() => {});
    onDone(false);
  };
  return <Sheet title="Set up MeDrop" onClose={skip} error={error}>
    <form className="stack welcome" onSubmit={e => { e.preventDefault(); void save(); }}>
      <Figure form={deviceForm(kind)} height={96} name={name}/>
      <label>Name<input type="text" value={name} maxLength={63} onChange={e => setName(e.target.value)}/></label>
      <label>This is a
        <select value={kind} onChange={e => setKind(e.target.value)}>
          {COMPUTER_KINDS.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select>
      </label>
      <span>Who can send to me</span>
      <Segments label="Who can send to me" options={[['everyone', 'Everyone nearby'], ['mine', 'My devices'], ['off', 'Off']] as const} value={who} onChange={setWho}/>
      <Switch label="Open when I log in" on={login} onChange={setLogin}/>
      <button className="primary" disabled={busy}>Add my first device</button>
    </form>
  </Sheet>;
}
