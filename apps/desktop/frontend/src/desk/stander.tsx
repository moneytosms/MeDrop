// One device on the desk: it rises over the edge, lands, wakes and lights the wall,
// and does all of that backwards when it goes.
import {useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode, type Ref} from 'react';
import {useDevicePicture} from '../picture';
import {Icon, clean, dropTarget} from '../ui';
import {Figure, type Form} from './figure';
import type {Spot} from './layout';
import {useLight} from './light';
import {Motion, feel, lessMotion, lift} from './motion';

export type Status = {text: string, tone?: 'live' | 'bad' | 'muted', progress?: number, done?: boolean};
export type Stand = {
  id: string, // stays the same while the device stays, also when it is connected
  pin?: string, version?: string, // whose picture
  kind: 'person' | 'new' | 'app' | 'guest' | 'self', // new: not connected yet; app: uses LocalSend
  name: string, form: Form, back: boolean,
  awake: number, // how bright its screen is, 0 to 1
  status: Status, label: string,
  screen?: ReactNode, // drawn on the glass instead of its picture
};
export type StanderHandle = {lean(x: number): void, straight(): void, take(): void};

export function Stander({stand, spot, lip, leaving, away, focus, hot, dim, wait, handle, onGone, onClick, children}: {
  stand: Stand, spot: Spot, lip: number, // how far the feet stand in front of the desk's edge
  leaving: boolean, away?: {x: number}, // the camera moved past it, to this side
  focus: boolean, hot: boolean, dim: boolean, wait: number,
  handle: Ref<StanderHandle>, onGone: () => void, onClick: () => void, children?: ReactNode,
}) {
  const place = useRef<HTMLDivElement>(null), lamp = useRef<HTMLDivElement>(null), body = useRef<HTMLSpanElement>(null), clip = useRef<HTMLSpanElement>(null);
  const ground = useRef<HTMLSpanElement>(null), ripple = useRef<HTMLSpanElement>(null), words = useRef<HTMLSpanElement>(null);
  const picture = useDevicePicture(stand.pin || '', stand.version);
  const light = useLight(picture);
  const [over, setOver] = useState(false);
  const size = useRef({h: spot.h, lip});
  size.current = {h: spot.h, lip};
  const gone = useRef(onGone);
  gone.current = onGone;

  // Built once, on the first layout pass.
  const parts = useRef<{where: Motion<'x' | 'y' | 's' | 'o'>, pose: Motion<'y' | 'r' | 's'>, glow: Motion<'light' | 'screen' | 'big'>, floor: Motion<'o'>, phase: string, spot: Spot}>(undefined);
  const show = () => {
    const p = parts.current!;
    if (p.phase === 'in') return;
    if (p.phase === 'stepping') { p.phase = 'in'; p.pose.to({y: 0}); p.floor.to({o: 1}, feel.fade); return; }
    clip.current!.dataset.behind = '';
    if (p.phase === 'out') p.pose.jump({y: size.current.h + 12});
    p.phase = 'rising';
    p.pose.to({y: -size.current.lip - 7}, feel.heavy, wait);
  };
  const sink = () => {
    const p = parts.current!;
    p.phase = 'sinking';
    clip.current!.dataset.behind = '';
    p.pose.to({y: size.current.h + 12}, feel.heavy).then(() => { if (p.phase === 'sinking') { p.phase = 'out'; gone.current(); } });
  };
  const hide = () => {
    const p = parts.current!;
    if (p.phase === 'in') { p.phase = 'stepping'; p.pose.to({y: -size.current.lip - 2}, feel.react, 130); p.floor.to({o: 0}, feel.react, 130); }
    else if (p.phase === 'rising') sink();
  };
  useLayoutEffect(() => {
    const p = parts.current = {} as NonNullable<typeof parts.current>;
    p.phase = 'out'; p.spot = spot;
    p.where = new Motion({x: 0, y: 0, s: 1, o: 1}, v => {
      const t = `translate3d(${v.x.toFixed(2)}px,${v.y.toFixed(2)}px,0) scale(${v.s.toFixed(4)})`;
      place.current!.style.transform = lamp.current!.style.transform = t;
      place.current!.style.opacity = lamp.current!.style.opacity = String(v.o);
    });
    p.floor = new Motion({o: 0}, v => { ground.current!.style.opacity = words.current!.style.opacity = String(v.o); });
    p.glow = new Motion({light: 0, screen: 0, big: .8}, v => {
      const l = lamp.current!.firstElementChild as HTMLElement;
      l.style.opacity = v.light.toFixed(3);
      l.style.transform = `scale(${v.big.toFixed(4)})`;
      place.current!.style.setProperty('--night', (1 - Math.max(0, Math.min(1, v.screen))).toFixed(3));
    });
    p.pose = new Motion({y: 0, r: 0, s: 1}, v => {
      const b = body.current!;
      b.style.transform = `translate3d(0,${v.y.toFixed(2)}px,0) rotate(${v.r.toFixed(3)}deg) scale(${v.s.toFixed(4)})`;
      if (p.phase === 'rising' && v.y <= -size.current.lip) {
        p.phase = 'in'; // over the edge: step onto the desk
        delete clip.current!.dataset.behind;
        p.pose.to({y: 0}, [260, 19]);
        p.floor.to({o: 1}, feel.fade, 90);
      } else if (p.phase === 'stepping' && v.y <= -size.current.lip) sink();
    });
    if (lessMotion()) { p.where.jump({o: 0}); p.where.to({o: 1}, feel.fade); }
    return () => { p.where.stop(); p.pose.stop(); p.glow.stop(); p.floor.stop(); };
  }, []);

  useLayoutEffect(() => { if (leaving) hide(); else show(); }, [leaving]);

  // A new place or size: start from where it was and spring over.
  useLayoutEffect(() => {
    const p = parts.current!, old = p.spot;
    p.spot = spot;
    if (old !== spot && (old.x !== spot.x || old.h !== spot.h || old.feet !== spot.feet)) {
      const {x, y, s, o} = p.where.now, speed = {...p.where.speed};
      p.where.jump({x: old.x + x - spot.x, y: old.feet + y - spot.feet, s: old.h * s / spot.h, o});
      Object.assign(p.where.speed, speed);
    }
    lift(place.current, true); lift(lamp.current, true);
    p.where.to(away ? {x: away.x, y: 0, s: 1.3, o: 0} : {x: 0, y: 0, s: 1, o: 1}, away || focus || old.h !== spot.h ? feel.heavy : feel.settle)
      .then(() => { lift(place.current, false); lift(lamp.current, false); });
  }, [spot, away?.x, focus]);

  // The screen wakes first, then its light spreads. Going dark is the other way round.
  const loading = picture === undefined, on = !leaving && !loading;
  const {progress, done} = stand.status;
  const bright = !on || !stand.awake ? 0 : progress !== undefined ? .5 + .5 * progress : hot ? 1 : stand.awake * (dim ? .5 : over ? .92 : .74);
  const first = useRef(true);
  useEffect(() => {
    const p = parts.current!, start = first.current && on;
    if (start) first.current = false;
    const waking = p.glow.goal.screen === 0 && on && stand.awake > 0;
    const later = start ? wait + 420 : 0;
    p.glow.to({screen: on ? stand.awake : 0}, waking ? [60, 16] : feel.fade, waking ? later : 60);
    p.glow.to({light: bright}, progress !== undefined || !waking ? feel.fade : [34, 11], waking ? later + 170 : 0);
    p.glow.to({big: bright ? 1 + (hot ? .07 : 0) : .82}, waking ? [40, 12] : feel.settle, waking ? later + 170 : 0);
  }, [bright, on, stand.awake, hot]);
  useEffect(() => {
    if (!done) return;
    const p = parts.current!; // one soft pulse
    p.glow.to({light: 1, big: 1.09}, [150, 22]).to({light: bright, big: 1}, [40, 12], 340);
  }, [done]);
  useEffect(() => {
    if (leaving || focus) return;
    parts.current!.pose.to({s: hot ? 1.025 : dim ? .972 : 1}, feel.settle);
  }, [hot, dim, leaving, focus]);

  useImperativeHandle(handle, () => ({
    lean(x) {
      const most = stand.form === 'laptop' ? 1.7 : 3.4, p = parts.current!;
      if (p.phase === 'in') p.pose.to({r: Math.max(-1, Math.min(1, (x - spot.x) / (spot.w * .55))) * most}, feel.settle);
    },
    straight() { parts.current!.pose.to({r: 0}, feel.settle); },
    take() {
      const p = parts.current!;
      if (p.phase === 'in') p.pose.kick({y: 62}).to({y: 0, r: 0}, [420, 24]); // a small dip
      p.glow.kick({big: .5});
      if (!lessMotion()) ripple.current!.animate({transform: ['scale(.1)', 'scale(1)'], opacity: [.95, .5, 0]}, {duration: 680, easing: 'cubic-bezier(.16,.7,.3,1)'});
    },
  }), [spot, stand.form]);

  const colors = {'--l': light[0], '--m': light[1], '--r': light[2]} as CSSProperties;
  const lampSize = spot.w * 1.1 + spot.h * .98, lampTall = spot.h * (stand.form === 'laptop' ? 1.66 : 1.86);
  const {status} = stand;
  return <>
    <div className="lamp" ref={lamp} style={{left: spot.x, top: spot.feet}} aria-hidden="true">
      <div className="lamp-light" style={{...colors, width: lampSize, height: lampTall, left: -lampSize / 2, top: -spot.h * (stand.form === 'laptop' ? .46 : .54) - lampTall / 2}}/>
    </div>
    <div className="dev" ref={place} data-kind={stand.kind} data-back={stand.back || undefined} data-focus={focus || undefined} data-leaving={leaving || undefined} data-asks={children ? '' : undefined} inert={leaving || !!away} style={{left: spot.x, top: spot.feet, zIndex: focus ? 4 : stand.back ? 2 : 100 + Math.round(lip)}}>
      <span className="ground" ref={ground} aria-hidden="true">
        <span className="shade-soft" style={{width: spot.w * 1.24, height: spot.h * .17, left: -spot.w * .62, top: -spot.h * .05}}/>
        <span className="shade-touch" style={{width: spot.w * 1.04, height: Math.max(7, spot.h * .035), left: -spot.w * .52, top: -Math.max(7, spot.h * .035) * .5}}/>
        <span className="mirror" style={{width: spot.w, height: spot.h * .15, left: -spot.w / 2}}><span><Figure form={stand.form} height={spot.h} picture={picture} name={stand.screen ? '' : stand.name}/></span></span>
        <span className="pool" style={{...colors, width: spot.w * 1.5, height: spot.h * .3, left: -spot.w * .75}}/>
      </span>
      <span className="stage" ref={clip} style={{width: spot.w + 120, height: spot.h + 60, left: -spot.w / 2 - 60, top: -spot.h - 60, '--lip': lip + 'px'} as CSSProperties}>
        <span className="pose" ref={body} style={{width: spot.w, height: spot.h}}>
          <Figure form={stand.form} height={spot.h} picture={picture} name={stand.name}>
            {stand.screen && <span className="fig-shows">{stand.screen}</span>}
            {(stand.kind === 'new' || stand.kind === 'app') && !stand.awake && !done && <span className="fig-plus"><Icon name="plus" size={Math.max(14, spot.h * .17)}/></span>}
            {children}
            <span className="ripple" ref={ripple}/>
            {done && <span className="done-mark"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="m5.5 12.8 4.3 4.2 8.7-9.6" pathLength={1}/></svg></span>}
          </Figure>
        </span>
      </span>
      {focus ? <span ref={words}/> : <button type="button" className="dev-hit" data-pin={stand.pin} data-stand={stand.id} data-done={done || undefined} aria-label={stand.label} style={{...dropTarget, width: spot.slot, left: -spot.slot / 2, top: -spot.h - 8, paddingTop: spot.h + 8 + spot.below}}
        onClick={onClick} onPointerEnter={() => setOver(true)} onPointerLeave={() => setOver(false)} onFocus={e => setOver(e.currentTarget.matches(':focus-visible'))} onBlur={() => setOver(false)}>
        <span className="dev-words" ref={words}>
          <strong><bdi>{clean(stand.name)}</bdi></strong>
          <span className="dev-status" data-tone={status.tone}>{status.tone === 'live' && <span className="live-dot" aria-hidden="true"/>}<span className="cut">{status.text}</span></span>
          {progress !== undefined && <span className="dev-line" aria-hidden="true"><i style={{transform: `scaleX(${progress && Math.max(.03, progress).toFixed(3)})`}}/></span>}
        </span>
      </button>}
    </div>
  </>;
}
