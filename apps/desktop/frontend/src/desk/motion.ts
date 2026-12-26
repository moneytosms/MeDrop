// One small spring engine for the whole scene. A spring keeps its speed when it
// gets a new goal, so everything can be interrupted or reversed midway.
// It draws only while something moves, and jumps to the end when nobody can see it.
export type Feel = readonly [stiffness: number, damping: number];
export const feel = {
  react: [520, 40], // hover, press
  settle: [210, 21], // lands once with a small overshoot
  heavy: [120, 19], // the camera, a whole device moving
  carry: [900, 52], // a thing following the pointer
  fade: [170, 26], // light and opacity, no overshoot
} as const satisfies Record<string, Feel>;

const FADES = new Set(['o', 'light', 'screen']); // still allowed when a person asked for less motion
const reduced = matchMedia('(prefers-reduced-motion:reduce)');
export const lessMotion = () => reduced.matches;

type Later<K extends string> = {at: number, goal: Partial<Record<K, number>>, how: Feel};
const moving = new Set<{step(now: number, dt: number): boolean, finish(): void}>();
let frame = 0, last = 0;
function tick(now: number) {
  const dt = Math.min(now - last, 40) / 1000;
  last = now;
  for (const m of [...moving]) if (moving.has(m) && !m.step(now, dt)) moving.delete(m);
  frame = moving.size ? requestAnimationFrame(tick) : 0;
}
document.addEventListener('visibilitychange', () => { if (document.hidden) for (const m of [...moving]) { m.finish(); moving.delete(m); } });

export class Motion<K extends string> {
  now: Record<K, number>;
  speed: Record<K, number>;
  goal: Record<K, number>;
  private how: Record<K, Feel>;
  private later: Later<K>[] = [];
  private rest: (() => void)[] = [];
  private draw: (v: Record<K, number>, speed: Record<K, number>) => void;
  private keys: K[];
  private over = false;

  constructor(start: Record<K, number>, draw: (v: Record<K, number>, speed: Record<K, number>) => void) {
    this.keys = Object.keys(start) as K[];
    this.now = {...start};
    this.goal = {...start};
    this.speed = Object.fromEntries(this.keys.map(k => [k, 0])) as Record<K, number>;
    this.how = Object.fromEntries(this.keys.map(k => [k, feel.settle])) as unknown as Record<K, Feel>;
    this.draw = draw;
    draw(this.now, this.speed);
  }
  // Heads for new values now, or after a wait. A newer goal for the same value wins.
  to(goal: Partial<Record<K, number>>, how: Feel = feel.settle, wait = 0) {
    if (wait > 0 && !document.hidden) {
      this.later.push({at: performance.now() + wait, goal, how});
    } else {
      for (const l of this.later) for (const k in goal) delete l.goal[k as K];
      this.aim(goal, how);
    }
    this.wake();
    return this;
  }
  jump(values: Partial<Record<K, number>>) {
    for (const l of this.later) for (const k in values) delete l.goal[k as K];
    for (const k in values) { this.now[k as K] = this.goal[k as K] = values[k as K]!; this.speed[k as K] = 0; }
    if (!this.over) this.draw(this.now, this.speed);
    return this;
  }
  kick(speeds: Partial<Record<K, number>>) {
    if (lessMotion()) return this;
    for (const k in speeds) this.speed[k as K] += speeds[k as K]!;
    this.wake();
    return this;
  }
  then(done: () => void) { this.rest.push(done); this.wake(); return this; }
  stop() { moving.delete(this); this.later = []; this.rest = []; }
  end() { this.stop(); this.over = true; } // what it draws is gone

  private aim(goal: Partial<Record<K, number>>, how: Feel) {
    for (const k in goal) { this.goal[k as K] = goal[k as K]!; this.how[k as K] = how; }
  }
  private wake() {
    if (this.over) return;
    if (document.hidden) { this.finish(); return; }
    moving.add(this);
    if (!frame) { last = performance.now(); frame = requestAnimationFrame(tick); }
  }
  finish() {
    for (const l of this.later) this.aim(l.goal, l.how);
    this.later = [];
    for (const k of this.keys) { this.now[k] = this.goal[k]; this.speed[k] = 0; }
    this.draw(this.now, this.speed);
    this.settled();
  }
  private settled() { const done = this.rest; this.rest = []; for (const f of done) f(); }
  step(now: number, dt: number) {
    if (this.later.length) {
      for (const l of this.later) if (l.at <= now) this.aim(l.goal, l.how);
      this.later = this.later.filter(l => l.at > now);
    }
    let busy = this.later.length > 0;
    const calm = lessMotion();
    for (const k of this.keys) {
      const goal = this.goal[k], [stiffness, damping] = this.how[k];
      let x = this.now[k], v = this.speed[k];
      if (x === goal && v === 0) continue;
      if (calm && !FADES.has(k)) { this.now[k] = goal; this.speed[k] = 0; continue; }
      for (let left = dt; left > 0; left -= .004) {
        const h = Math.min(left, .004);
        v += (stiffness * (goal - x) - damping * v) * h;
        x += v * h;
      }
      // Close enough to stop: a twentieth of a pixel, or a two-hundredth of a scale or opacity step.
      const near = Math.abs(goal) > 4 || Math.abs(x) > 4 ? .05 : .002;
      if (Math.abs(goal - x) < near && Math.abs(v) < near * 12) { x = goal; v = 0; } else busy = true;
      this.now[k] = x; this.speed[k] = v;
    }
    this.draw(this.now, this.speed);
    if (!busy) this.settled(); // may set a new goal
    return busy || this.later.length > 0 || this.keys.some(k => this.now[k] !== this.goal[k] || this.speed[k] !== 0);
  }
}
// Give an element its own layer only while it moves, so it is drawn sharp when it stands still.
export const lift = (el: HTMLElement | null, on: boolean) => { if (el) el.style.willChange = on ? 'transform,opacity' : ''; };
