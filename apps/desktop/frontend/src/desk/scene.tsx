// The whole room. It knows where everything stands and what the pointer is over; what a
// device or a thing means is decided in home.tsx.
import {useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type Ref} from 'react';
import './desk.css';
import {DeskThing, Flyer, type Carry, type FrontThing, type Place} from './front';
import {arrange, closeUp, type Spot} from './layout';
import {Motion, feel, lift} from './motion';
import {Stander, type Stand, type StanderHandle} from './stander';
import {ThingFigure, type Look} from './thing';
import {isTextField} from '../ui';

export type SceneHandle = {
  at(x: number, y: number): Stand | undefined; // the device at a point of the window
  over(x: number, y: number): void; // something is being carried there
  leave(): void;
  fly(look: Look, to: string, from?: {x: number, y: number}): void;
};
export type Asking = {stand: string, look: Look, card: ReactNode, out: boolean};

// Keeps what was removed until it has left the picture.
function useLinger<T extends {id: string}>(items: T[]): [{item: T, leaving: boolean}[], (id: string) => void] {
  const kept = useRef<T[]>([]);
  const [, again] = useState(0);
  const ids = new Set(items.map(i => i.id));
  const list = [...items];
  // Something that leaves keeps its place between its old neighbours.
  kept.current.forEach((old, i) => { if (!ids.has(old.id)) list.splice(Math.min(i, list.length), 0, old); });
  useLayoutEffect(() => { kept.current = list; });
  return [list.map(item => ({item, leaving: !ids.has(item.id)})), id => { kept.current = kept.current.filter(i => i.id !== id); again(n => n + 1); }];
}

export function Scene({stands, focus, front, held, hint, after, searching, gloom, asking, onStand, onGive, ref}: {
  stands: Stand[], focus?: string,
  front: FrontThing[], held?: {look: Look, words: ReactNode, give: FrontThing}, // held: waiting for a device to be chosen
  hint?: ReactNode, after?: ReactNode, // a line when the front is empty, and what stands at its end
  searching: boolean, gloom: boolean, asking?: Asking,
  onStand: (stand: Stand) => void, onGive: (thing: FrontThing, stand: Stand) => void, ref: Ref<SceneHandle>,
}) {
  const root = useRef<HTMLDivElement>(null), scroller = useRef<HTMLDivElement>(null), plane = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState(() => ({w: innerWidth, h: innerHeight}));
  useEffect(() => {
    const seen = new ResizeObserver(([e]) => { const {width, height} = e!.contentRect; if (width && height) setSize({w: Math.round(width), h: Math.round(height)}); });
    seen.observe(root.current!);
    return () => seen.disconnect();
  }, []);

  const [list, forget] = useLinger(stands);
  const shape = stands.map(s => s.id + s.form + s.back).join('|');
  const plan = useMemo(() => arrange(size.w, size.h, stands), [size.w, size.h, shape]);
  const spots = useRef(new Map<string, Spot>());
  const left = scroller.current?.scrollLeft || 0;
  const focused = stands.find(s => s.id === focus);
  const zoom = useMemo(() => {
    if (!focused) return undefined;
    const c = closeUp(size.w, size.h, focused.form);
    return {...c, x: c.x + left};
  }, [focused?.id, focused?.form, size.w, size.h]);
  const byId = new Map<string, Spot>();
  stands.forEach((s, i) => byId.set(s.id, s.id === focus && zoom ? zoom : plan.spots[i]!));
  for (const {item, leaving} of list) if (leaving) byId.set(item.id, spots.current.get(item.id) || plan.spots[0] || {x: 0, h: 1, w: 1, feet: 0, slot: 0, below: 0});
  useLayoutEffect(() => { spots.current = byId; });

  // The camera: from close by, the edge of the desk is lower.
  const camera = useRef<Motion<'y'>>(undefined);
  useLayoutEffect(() => {
    const m = camera.current = new Motion({y: 0}, v => { plane.current!.style.transform = `translate3d(0,${v.y.toFixed(2)}px,0)`; });
    return () => m.end();
  }, []);
  const lower = zoom ? zoom.feet - 26 - plan.horizon : 0;
  useLayoutEffect(() => {
    lift(plane.current, true);
    camera.current!.to({y: lower}, feel.heavy).then(() => lift(plane.current, false));
  }, [lower]);

  // Sideways, when there are more devices than fit.
  const pan = useRef<Motion<'x'>>(undefined);
  useLayoutEffect(() => {
    const m = pan.current = new Motion({x: 0}, v => { const s = scroller.current; if (s) s.scrollLeft = v.x; });
    return () => m.end();
  }, []);
  const most = plan.wide - size.w;
  const glide = (x: number) => { const p = pan.current!; if (p.now.x === p.goal.x) p.jump({x: scroller.current!.scrollLeft}); p.to({x: Math.max(0, Math.min(most, x))}, feel.heavy); };
  useEffect(() => {
    const el = scroller.current!;
    const wheel = (e: WheelEvent) => {
      if (most <= 0 || focus || Math.abs(e.deltaX) >= Math.abs(e.deltaY)) return;
      e.preventDefault();
      if (Math.abs(e.deltaY) < 40) { pan.current!.stop(); el.scrollLeft += e.deltaY; pan.current!.jump({x: el.scrollLeft}); } else glide((pan.current!.goal.x === pan.current!.now.x ? el.scrollLeft : pan.current!.goal.x) + e.deltaY * 1.6);
    };
    el.addEventListener('wheel', wheel, {passive: false});
    return () => el.removeEventListener('wheel', wheel);
  }, [most, focus]);
  const throwing = useRef<{x: number, from: number, at: number, speed: number, last: number} | undefined>(undefined);

  // What the pointer carries, and over which device.
  const [carrying, setCarrying] = useState(false);
  const [hot, setHot] = useState('');
  const handles = useRef(new Map<string, StanderHandle>());
  const hotNow = useRef('');
  const at = (x: number, y: number): Stand | undefined => {
    if (focused) return focused;
    const inRoom = x + (scroller.current?.scrollLeft || 0);
    let best: Stand | undefined, near = Infinity;
    for (const s of stands) {
      if (s.kind === 'self') continue;
      const p = byId.get(s.id)!, d = Math.abs(inRoom - p.x);
      if (d < p.slot / 2 + 6 && y > p.feet - p.h - 34 && y < p.feet + 76 && d < near) { best = s; near = d; }
    }
    return best;
  };
  const over = (x: number, y: number) => {
    const id = at(x, y)?.id || '';
    if (id !== hotNow.current) { handles.current.get(hotNow.current)?.straight(); hotNow.current = id; setHot(id); }
    if (id) handles.current.get(id)?.lean(x + (scroller.current?.scrollLeft || 0));
    // Near the edge of a full desk, the desk comes along.
    if (most > 0 && !focused) { if (x < 56) glide(scroller.current!.scrollLeft - 160); else if (x > size.w - 56) glide(scroller.current!.scrollLeft + 160); }
    setCarrying(true);
  };
  const leave = () => { handles.current.get(hotNow.current)?.straight(); hotNow.current = ''; setHot(''); setCarrying(false); };
  const glass = (id: string) => { const p = byId.get(id); return p && {x: p.x - (scroller.current?.scrollLeft || 0), y: p.feet - p.h * .53}; };

  const [flights, setFlights] = useState<{id: number, look: Look, from: {x: number, y: number}, to: string}[]>([]);
  const flightId = useRef(0);
  useImperativeHandle(ref, () => ({
    at, over, leave,
    fly(look, to, from = {x: size.w / 2, y: size.h - 40}) { if (!document.hidden) setFlights(old => [...old, {id: ++flightId.current, look, to, from}].slice(-6)); },
  }));
  const carry: Carry = {
    over,
    cancel: leave,
    drop(x, y, thing) {
      const target = at(x, y);
      leave();
      if (!target || thing.only && thing.only !== target.id) return undefined;
      setTimeout(() => handles.current.get(target.id)?.take(), 300);
      onGive(thing, target);
      return glass(target.id);
    },
  };

  // The asking device comes into view by itself.
  const askSpot = asking && byId.get(asking.stand);
  const inView = (from: number) => !askSpot || askSpot.x - askSpot.slot / 2 >= from && askSpot.x + askSpot.slot / 2 <= from + size.w;
  const askLeft = inView(left) ? left : Math.max(0, Math.min(most, askSpot!.x - size.w / 2));
  useEffect(() => { if (most > 0 && !inView(scroller.current!.scrollLeft)) glide(askSpot!.x - size.w / 2); }, [asking?.stand]);

  // The front: things lie next to each other, in the middle.
  const things = held ? [] : front;
  const wide = (t: FrontThing) => t.buttons ? plan.thing + 168 : plan.thing;
  const space = plan.thing * .3, afterWide = after ? 142 : 0;
  const lineY = Math.round(size.h - Math.max(plan.thing * .5 + 16, (size.h - plan.feet - 66) * .48));
  const fitting: FrontThing[] = [];
  let used = afterWide;
  for (const t of things) { const w = wide(t) + space; if (used + w > size.w - 48) break; used += w; fitting.push(t); }
  let x = (size.w - used + space) / 2;
  const places = new Map<string, Place>(fitting.map(t => { const p = {x: Math.round(x + plan.thing / 2), y: lineY, size: plan.thing}; x += wide(t) + space; return [t.id, p]; }));
  const [shown, drop] = useLinger(fitting);
  const placed = useRef(new Map<string, Place>());
  for (const {item, leaving} of shown) if (leaving) places.set(item.id, placed.current.get(item.id) || {x: size.w / 2, y: lineY, size: plan.thing});
  useLayoutEffect(() => { placed.current = places; });
  const born = useRef(performance.now()); // what is there from the start does not fly in

  const making = list.some(l => l.leaving && l.item.kind === 'self'); // the lone laptop goes first
  const opening = performance.now() - born.current < 700;
  return <div className="desk" ref={root} data-gloom={gloom || undefined} data-focus={focused ? '' : undefined} data-carrying={carrying || undefined} data-asking={asking ? '' : undefined}>
    <div className="wall" aria-hidden="true"/>
    {searching && <div className="band" aria-hidden="true" style={{height: plan.horizon}}/>}
    <div className="scroller" ref={scroller} data-more={most > 0 && !focused || undefined}
      onPointerDown={e => { if (e.button || most <= 0 || focused || (e.target as Element).closest('button,.ask-card')) return; e.currentTarget.setPointerCapture(e.pointerId); pan.current!.stop(); throwing.current = {x: e.clientX, from: e.currentTarget.scrollLeft, at: e.timeStamp, speed: 0, last: e.clientX}; }}
      onPointerMove={e => { const t = throwing.current; if (!t) return; e.currentTarget.scrollLeft = t.from + t.x - e.clientX; const dt = e.timeStamp - t.at; if (dt > 0) { t.speed = t.speed * .6 + (t.last - e.clientX) / dt * .4; t.last = e.clientX; t.at = e.timeStamp; } }}
      onPointerUp={e => { const t = throwing.current; throwing.current = undefined; if (t && Math.abs(t.speed) > .05) { pan.current!.jump({x: e.currentTarget.scrollLeft}); glide(e.currentTarget.scrollLeft + t.speed * 260); } }}
      onPointerCancel={() => { throwing.current = undefined; }}
      onKeyDown={e => {
        if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight' || !(e.target instanceof HTMLElement) || !e.target.matches('.dev-hit')) return;
        const all = Array.from(root.current!.querySelectorAll<HTMLElement>('.dev:not([inert]) .dev-hit')), next = all[all.indexOf(e.target) + (e.key === 'ArrowLeft' ? -1 : 1)];
        if (!next) return;
        e.preventDefault();
        next.focus({preventScroll: true});
        const p = byId.get(next.dataset.stand!);
        if (p && most > 0) glide(p.x - size.w / 2);
      }}>
      <div className="room" style={{width: plan.wide}}>
        <div className="plane" ref={plane} style={{top: plan.horizon}} aria-hidden="true"/>
        {list.map(({item: s, leaving}, i) => {
          const spot = byId.get(s.id)!, asks = asking?.stand === s.id && !leaving ? asking : undefined;
          const past = zoom && s.id !== focus ? {x: Math.sign(spot.x - zoom.x || 1) * (120 + Math.abs(spot.x - zoom.x) * .5)} : undefined;
          return <Stander key={s.id} stand={s} spot={spot} lip={spot.feet - plan.horizon} leaving={leaving} away={past} focus={s.id === focus} hot={hot === s.id || !!asks} dim={carrying && hot !== '' && hot !== s.id || !!asking && !asks}
            wait={opening ? 80 + i * 70 : making ? 340 : 0} handle={h => { if (h) handles.current.set(s.id, h); else handles.current.delete(s.id); }} onGone={() => { spots.current.delete(s.id); forget(s.id); }} onClick={() => onStand(s)}>
            {asks && <AskThing asking={asks} spot={spot}/>}
          </Stander>;
        })}
        {asking && askSpot && <AskBox key={asking.stand} x={Math.max(askLeft + 150, Math.min(askLeft + size.w - 150, askSpot.x))} y={plan.feet + 10}>{asking.card}</AskBox>}
      </div>
    </div>
    <div className="front" data-hidden={focused || asking || undefined} inert={!!focused || !!asking}>
      {!held && !front.length && !after && hint && <p className="front-hint" style={{top: lineY - 10}}>{hint}</p>}
      {shown.map(({item, leaving}, i) => <DeskThing key={item.id} thing={item} place={places.get(item.id)!} start={!opening && item.from ? glass(item.from) : undefined} wait={opening ? 260 + i * 50 : 60} leaving={leaving} carry={carry} onGone={() => drop(item.id)}/>)}
      {shown.map(({item, leaving}) => item.buttons && !leaving && <div className="came-back" key={item.id} style={{left: places.get(item.id)!.x + plan.thing / 2 + 10, top: lineY}}>
        <span>{item.note}</span><span className="came-back-do">{item.buttons}</span></div>)}
      {held && <>
        <DeskThing key={'held' + held.give.id} thing={held.give} place={{x: Math.round(size.w / 2 - 104), y: lineY, size: plan.thing}} wait={0} leaving={false} big carry={carry} onGone={() => {}}/>
        <div className="held-words" style={{left: size.w / 2 - 104 + plan.thing / 2 + 18, top: lineY}}>{held.words}</div>
      </>}
      {!held && after && <div className="front-after" style={{transform: `translateX(${Math.round(fitting.length ? x - space + 30 : size.w / 2 - 54)}px)`, top: lineY}}>{after}</div>}
    </div>
    <div className="flights" aria-hidden="true">{flights.map(f => {
      const to = glass(f.to);
      return to && <Flyer key={f.id} look={f.look} from={f.from} to={to} size={plan.thing} onLand={() => { handles.current.get(f.to)?.take(); setTimeout(() => setFlights(old => old.filter(o => o.id !== f.id)), 160); }}/>;
    })}</div>
  </div>;
}

// Takes the keyboard like a sheet does, unless somebody is typing, and gives it back afterwards.
function AskBox({x, y, children}: {x: number, y: number, children: ReactNode}) {
  const box = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const before = document.activeElement;
    if (isTextField(before)) return;
    box.current!.focus({preventScroll: true});
    return () => { if (before instanceof HTMLElement && before.isConnected) before.focus({preventScroll: true}); };
  }, []);
  return <div className="ask-card" ref={box} tabIndex={-1} role="group" aria-label="Request" style={{left: x, top: y}}>{children}</div>;
}

// Someone else wants to send: their thing waits halfway out of their screen.
function AskThing({asking, spot}: {asking: Asking, spot: Spot}) {
  const box = useRef<HTMLSpanElement>(null), motion = useRef<Motion<'y' | 'o'>>(undefined);
  const size = Math.round(Math.min(spot.h * .4, spot.w * .78));
  useLayoutEffect(() => {
    lift(box.current, true);
    const m = motion.current = new Motion({y: 1.1, o: 1}, v => {
      box.current!.style.transform = `translate3d(0,${(v.y * size).toFixed(2)}px,0) rotate(-3deg)`;
      box.current!.style.opacity = String(v.o);
    });
    m.to({y: .42}, [120, 13], 160);
    return () => m.end();
  }, []);
  useEffect(() => { if (asking.out) motion.current!.to({y: -.5, o: 0}, [120, 20]); }, [asking.out]);
  return <span className="ask-slot"><span className="ask-window" style={{height: size * 1.05}}><span ref={box} style={{width: size, height: size}}><ThingFigure look={asking.look} height={size}/></span></span><span className="ask-lip"/></span>;
}
