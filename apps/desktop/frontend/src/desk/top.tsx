// The top line: whose desk this is, who can see it, and the two ways on.
import {useEffect, useEffectEvent, useRef, useState} from 'react';
import {Icon, Mark, api, clean, type HomeView, type Visibility} from '../ui';

const CHOICES: readonly (readonly [Visibility, string, string])[] = [
  ['everyone', 'Everyone nearby', 'People nearby see this device. You accept each time.'],
  ['mine', 'My devices', 'Only devices you added can see it.'],
  ['off', 'Off', 'Nothing can arrive.'],
];
export const seenBy = (home: HomeView): Visibility => home.visibility || (home.listening.on || home.listening.fixed ? 'everyone' : 'off');

function Seen({home, run}: {home: HomeView, run: (f: () => Promise<unknown>) => void}) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null), pill = useRef<HTMLButtonElement>(null);
  const now = seenBy(home);
  const close = (back: boolean) => { setOpen(false); if (back) pill.current?.focus(); };
  const outside = useEffectEvent((e: PointerEvent) => { if (!box.current?.contains(e.target as Node)) close(false); });
  useEffect(() => {
    if (!open) return;
    box.current?.querySelector<HTMLElement>('[aria-checked=true]')?.focus();
    addEventListener('pointerdown', outside, true);
    return () => removeEventListener('pointerdown', outside, true);
  }, [open]);
  return <div className="seen" ref={box} onKeyDown={e => {
    if (!open) return;
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(true); return; }
    if (e.key === 'Tab') { close(false); return; }
    const step = {ArrowDown: 1, ArrowUp: -1}[e.key];
    if (!step) return;
    e.preventDefault();
    const all = Array.from(box.current!.querySelectorAll<HTMLElement>('[role=menuitemradio]'));
    all[(all.indexOf(document.activeElement as HTMLElement) + step + all.length) % all.length]?.focus();
  }}>
    <button ref={pill} type="button" className="seen-pill" aria-haspopup="menu" aria-expanded={open} aria-label={'Who can send to me: ' + CHOICES.find(c => c[0] === now)![1]} onClick={() => setOpen(!open)}>
      <span className="seen-dot" data-off={now === 'off' || undefined}/>{now === 'off' ? 'Receiving is off' : CHOICES.find(c => c[0] === now)![1]}
    </button>
    {open && <div className="seen-menu" role="menu" aria-label="Who can send to me">
      {CHOICES.filter(c => !(home.listening.fixed && c[0] === 'off')).map(([mode, title, line]) => <button key={mode} type="button" role="menuitemradio" aria-checked={now === mode} className="bare" onClick={() => { close(true); if (mode !== now) run(() => api().SetVisibility(mode)); }}>
        <strong>{title}</strong>{now === mode && <Icon name="check"/>}<small>{line}</small>
      </button>)}
      {home.listening.fixed && <p className="hint">Always on, because you chose one network address under Add device</p>}
    </div>}
  </div>;
}

export function Top({home, hidden, run, onAdd, onSettings, onEditing}: {
  home: HomeView, hidden: boolean, run: (f: () => Promise<unknown>) => void, onAdd: () => void, onSettings: () => void, onEditing: (on: boolean) => void,
}) {
  const [draft, setDraft] = useState<string>();
  const input = useRef<HTMLInputElement>(null), name = clean(home.self.name), editing = draft !== undefined;
  useEffect(() => { onEditing(editing); if (editing) input.current?.select(); }, [editing]);
  const save = () => {
    const next = (draft ?? name).trim();
    setDraft(undefined);
    if (editing && next !== name) run(() => api().SetMyName(next));
  };
  return <header className="top" data-hidden={hidden || undefined} inert={hidden}>
    <Mark size={32}/>
    {editing ? <input ref={input} type="text" autoFocus className="inline-rename" aria-label="This device name" value={draft} onChange={e => setDraft(e.target.value)} onBlur={save} onKeyDown={e => {
      if (e.key === 'Enter') { e.preventDefault(); save(); }
      else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setDraft(undefined); }
    }}/> : <button type="button" className="self-name bare" aria-label="Rename this device" title="Rename this device" onClick={() => setDraft(name)}><bdi>{name}</bdi><Icon name="pencil" size={14}/></button>}
    <span className="space"/>
    <Seen home={home} run={run}/>
    <button type="button" className="add-btn" aria-label="Add device" onClick={onAdd}><Icon name="plus" size={16}/><span className="add-word">Add device</span></button>
    <button type="button" className="icon-box" aria-label="Settings" onClick={onSettings}><Icon name="settings" size={18}/></button>
  </header>;
}
