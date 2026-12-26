// The front of the desk: what arrived lately, what waits to be given to someone, and what came back.
import {useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type ReactNode} from 'react';
import {Motion, feel, lessMotion, lift} from './motion';
import {ThingFigure, lookTitle, tilt, type Look} from './thing';

export type FrontThing = {
  id: string, look: Look, from?: string, // the device it came out of
  note: ReactNode, // one short line under its name
  hint: string, // what a click does, for people who cannot see it
  only?: string, // may go back to this device only
  open?: () => void, giveOn?: () => void, buttons?: ReactNode,
};
export type Place = {x: number, y: number, size: number};
export type Carry = {over(x: number, y: number): void, drop(x: number, y: number, thing: FrontThing): {x: number, y: number} | undefined, cancel(): void};

export function DeskThing({thing, place, start, wait, leaving, big, carry, onGone}: {
  thing: FrontThing, place: Place, start?: {x: number, y: number}, // where it comes out of
  wait: number, leaving: boolean, big?: boolean, carry: Carry, onGone: () => void,
}) {
  const box = useRef<HTMLDivElement>(null), motion = useRef<Motion<'x' | 'y' | 's' | 'r' | 'o'>>(undefined), spot = useRef(place);
  const held = useRef<{id: number, x: number, y: number, moving: boolean} | undefined>(undefined);
  const [lifted, setLifted] = useState(false), dragged = useRef(false); // the click that ends a drag means nothing
  const [busy, setBusy] = useState(false); // flying: nothing else may start
  const rest = tilt(thing.id);
  const done = useRef(onGone);
  done.current = onGone;
  useLayoutEffect(() => {
    const m = motion.current = new Motion({x: 0, y: 0, s: 1, r: rest, o: 1}, (v, speed) => {
      const el = box.current!;
      const sway = held.current?.moving ? Math.max(-16, Math.min(16, speed.x * .011)) : 0; // leans with the speed of the hand
      el.style.transform = `translate3d(${v.x.toFixed(2)}px,${v.y.toFixed(2)}px,0) rotate(${(v.r + sway).toFixed(2)}deg) scale(${v.s.toFixed(4)})`;
      el.style.opacity = v.o.toFixed(3);
    });
    lift(box.current, true);
    if (start) m.jump({x: start.x - place.x, y: start.y - place.y, s: .16, o: 0, r: 0}).to({o: 1}, feel.react, wait).to({x: 0, y: 0, s: 1, r: rest}, [120, 16], wait);
    else m.jump({y: 26, o: 0, s: .94}).to({y: 0, o: 1, s: 1}, feel.settle, wait);
    m.then(() => lift(box.current, false));
    return () => m.end();
  }, []);
  useLayoutEffect(() => {
    const old = spot.current, m = motion.current!;
    spot.current = place;
    if (old.x === place.x && old.y === place.y) return;
    if (held.current?.moving) return;
    m.jump({x: old.x + m.now.x - place.x, y: old.y + m.now.y - place.y}).to({x: 0, y: 0}, feel.settle); // the others make room
  }, [place.x, place.y]);
  useEffect(() => {
    if (leaving) { lift(box.current, true); motion.current!.to({o: 0, s: .9, y: 18}, feel.react).then(() => done.current()); }
    else if (motion.current!.goal.o === 0) motion.current!.to({o: 1, s: 1, y: 0});
  }, [leaving]);

  const home = () => { motion.current!.to({x: 0, y: 0, s: 1, r: rest, o: 1}, [170, 20]).then(() => lift(box.current, false)); };
  const cancel = () => {
    if (!held.current) return;
    const was = held.current.moving;
    held.current = undefined;
    setLifted(false);
    if (was) { carry.cancel(); home(); }
  };
  const onKey = useEffectEvent((e: KeyboardEvent) => { if (e.key === 'Escape' && held.current?.moving) { e.preventDefault(); e.stopPropagation(); cancel(); } });
  useEffect(() => {
    if (!lifted) return;
    addEventListener('keydown', onKey, true);
    addEventListener('blur', cancel);
    return () => { removeEventListener('keydown', onKey, true); removeEventListener('blur', cancel); };
  }, [lifted]);

  const name = lookTitle(thing.look);
  return <div className="thing" ref={box} data-lifted={lifted || undefined} data-big={big || undefined} style={{left: place.x, top: place.y, width: place.size, height: place.size}} inert={leaving}>
    <button type="button" className="thing-hit" aria-label={thing.hint + ' ' + name} disabled={busy}
      onPointerDown={e => { if (e.button === 0 && !busy) { dragged.current = false; held.current = {id: e.pointerId, x: e.clientX, y: e.clientY, moving: false}; e.currentTarget.setPointerCapture(e.pointerId); } }}
      onPointerMove={e => {
        const h = held.current;
        if (!h || h.id !== e.pointerId) return;
        const dx = e.clientX - h.x, dy = e.clientY - h.y;
        if (!h.moving) {
          if (Math.hypot(dx, dy) < 5) return;
          h.moving = dragged.current = true;
          setLifted(true);
          lift(box.current, true);
          motion.current!.to({s: 1.09, r: 0, o: 1}, feel.settle);
        }
        motion.current!.to({x: dx, y: dy}, feel.carry);
        carry.over(e.clientX, e.clientY);
      }}
      onPointerCancel={cancel}
      onPointerUp={e => {
        const h = held.current;
        if (!h?.moving) { held.current = undefined; return; }
        held.current = undefined;
        setLifted(false);
        const target = carry.drop(e.clientX, e.clientY, thing);
        if (!target) { home(); return; }
        // Into the screen, then a fresh copy lies down where it was.
        setBusy(true);
        const m = motion.current!;
        m.to({x: target.x - place.x, y: target.y - place.y, s: .12, r: 0}, lessMotion() ? feel.react : [190, 24]).to({o: 0}, [420, 40], 170);
        setTimeout(() => { m.jump({x: 0, y: 0, s: .9, r: rest, o: 0}); setBusy(false); m.to({s: 1, o: 1}, feel.settle).then(() => lift(box.current, false)); }, 460);
      }}
      onClick={e => { if (e.detail === 0 || !dragged.current) thing.open?.(); }}>
      <ThingFigure look={thing.look} height={place.size}/>
    </button>
    {!big && !thing.buttons && !lifted && !busy && <span className="thing-tip"><span className="thing-tip-text"><strong><bdi>{name}</bdi></strong><small>{thing.note}</small></span>
      {thing.giveOn && <button type="button" onClick={thing.giveOn} aria-label={'Send on ' + name}>Send on</button>}</span>}
  </div>;
}

// A thing on its way into a screen: dropped from another window, picked in a dialog, or copied.
export function Flyer({look, from, to, size, onLand}: {look: Look, from: {x: number, y: number}, to: {x: number, y: number}, size: number, onLand: () => void}) {
  const box = useRef<HTMLDivElement>(null), land = useRef(onLand);
  land.current = onLand;
  useLayoutEffect(() => {
    lift(box.current, true);
    const m = new Motion({x: from.x, y: from.y, s: .7, r: tilt(look.name), o: 0}, v => {
      box.current!.style.transform = `translate3d(${v.x.toFixed(2)}px,${v.y.toFixed(2)}px,0) rotate(${v.r.toFixed(2)}deg) scale(${v.s.toFixed(4)})`;
      box.current!.style.opacity = v.o.toFixed(3);
    });
    m.to({o: 1, s: 1, r: 0}, feel.react).to({x: to.x, y: to.y}, [150, 22], 90).to({s: .12}, [150, 22], 150).to({o: 0}, [420, 40], 400);
    const timer = setTimeout(() => land.current(), 460);
    return () => { clearTimeout(timer); m.end(); };
  }, []);
  return <div className="thing flyer" ref={box} style={{width: size, height: size}} data-lifted aria-hidden="true"><ThingFigure look={look} height={size}/></div>;
}
