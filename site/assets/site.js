'use strict';
// The desk in the page: things you can pick up, scenes that follow the scroll, and the install command.
// Everything here is drawn. Nothing is read from this computer, nothing is requested or sent anywhere,
// and the clipboard is only written after a click on Copy.
const root = document.documentElement;
const all = (selector, within = document) => [...within.querySelectorAll(selector)];
const still = matchMedia('(prefers-reduced-motion: reduce)');
const clamp = (value, low = 0, high = 1) => Math.min(high, Math.max(low, value));

/* Springs. A body has a value, a goal and a speed per key, so any movement can be interrupted
   or reversed midway. One loop moves them all and stops when nothing moves. */
const moving = new Set();
let last = 0;

function tick(time) {
  const passed = Math.min(0.034, (time - last) / 1000 || 0.016);
  last = time;
  for (const body of moving) {
    let calm = true;
    const steps = Math.ceil(passed / 0.004);
    for (const key in body.goal) {
      const [stiffness, damping] = body.feel[key] || body.feel.all;
      for (let i = 0; i < steps; i++) {
        body.speed[key] += (stiffness * (body.goal[key] - body.now[key]) - damping * body.speed[key]) * passed / steps;
        body.now[key] += body.speed[key] * passed / steps;
      }
      const near = body.fine[key] || 0.0015;
      if (Math.abs(body.goal[key] - body.now[key]) < near && Math.abs(body.speed[key]) < near * 12) {
        body.now[key] = body.goal[key];
        body.speed[key] = 0;
      } else calm = false;
    }
    if (calm) moving.delete(body);
    body.draw(body.now, body.speed);
  }
  if (moving.size) requestAnimationFrame(tick);
}

function wake(body) {
  if (!moving.size) {
    last = performance.now();
    requestAnimationFrame(tick);
  }
  moving.add(body);
}

function spring(start, draw, feel, fine = {}) {
  const body = {
    now: { ...start }, goal: { ...start }, speed: {}, feel, fine, draw,
    to(goal, how) {
      Object.assign(body.goal, goal);
      if (how) body.feel = how;
      if (still.matches) body.put(body.goal); else wake(body);
    },
    put(values) {
      Object.assign(body.goal, values);
      Object.assign(body.now, body.goal);
      for (const key in body.speed) body.speed[key] = 0;
      moving.delete(body);
      body.draw(body.now, body.speed);
    },
    kick(key, speed) {
      if (still.matches) return;
      body.speed[key] += speed;
      wake(body);
    },
  };
  for (const key in start) body.speed[key] = 0;
  return body;
}

// A one-shot movement. Resolves when it is over, at once with reduced motion.
function play(element, frames, options) {
  if (still.matches) return Promise.resolve();
  return element.animate(frames, options).finished.catch(() => {});
}
const later = ms => new Promise(done => setTimeout(done, ms));
const ripple = screen => play(screen.querySelector('.rip'),
  [{ transform: 'scale(.08)', opacity: 0 }, { opacity: 1, offset: 0.12 }, { transform: 'scale(1.9)', opacity: 0 }],
  { duration: 620, easing: 'cubic-bezier(.2,.7,.3,1)' });

/* The desk: devices */
const DEVICE = { all: [190, 21], glow: [90, 17], dip: [420, 24] };
const devices = all('#devices .dev').map(element => {
  const slot = element.querySelector('.slot'), body = element.querySelector('.body'), glow = element.querySelector('.glow b');
  const cap = element.querySelector('.cap');
  return {
    element, slot, cap, name: cap.querySelector('b').textContent, state: cap.querySelector('.state > span'), jobs: 0,
    move: spring({ turn: 0, size: 1, glow: 0.74, dip: 0 }, now => {
      body.style.transform = `perspective(900px) translateY(${now.dip}px) rotateY(${now.turn}deg) rotate(${now.turn * 0.22}deg) scale(${now.size})`;
      glow.style.opacity = clamp(now.glow);
      glow.style.transform = `scale(${0.8 + now.glow * 0.27})`;
    }, DEVICE, { turn: 0.01, dip: 0.02 }),
  };
});

const middle = element => {
  const box = element.getBoundingClientRect();
  return { x: box.left + scrollX + box.width / 2, y: box.top + scrollY + box.height / 2, w: box.width, h: box.height };
};
let places = [];
const measure = () => { places = devices.map(device => ({ device, ...middle(device.slot) })).filter(place => place.w); };
const under = (x, y) => places.find(place => Math.abs(x - place.x) < place.w / 2 + 26 && Math.abs(y - place.y) < place.h / 2 + 30);

// Devices notice a thing in the air: they turn to it, the one below it lights up, the others step back.
function notice(x, y) {
  const over = under(x, y);
  for (const place of places) {
    const near = clamp(1 - Math.hypot(x - place.x, y - place.y) / (place.w + place.h * 1.3));
    const turn = clamp((x - place.x) / place.w, -1, 1) * (place === over ? 9 : 13 * near);
    place.device.move.to({ turn, size: place === over ? 1.035 : over ? 0.965 : 1, glow: place === over ? 1 : 0.74 + near * 0.12 }, DEVICE);
  }
  return over;
}
function relax() {
  for (const { device } of places) device.move.to({ turn: 0, size: 1, glow: device.jobs ? 1 : 0.74 }, DEVICE);
}

/* The desk: things */
const HAND = { all: [620, 44], turn: [160, 15], size: [320, 24], lift: [260, 30] };
const FLIGHT = { all: [150, 21], x: [170, 23], size: [110, 21] };
const SLOW = { all: [60, 14], x: [9, 5.6], y: [15, 7] };
const HOME = { all: [170, 20], turn: [150, 15] };
const say = document.querySelector('#say');
const front = document.querySelector('.front');

const things = all('.thing').map(element => {
  const face = element.querySelector('.face'), low = element.querySelector('.low'), high = element.querySelector('.high');
  const tilt = parseFloat(element.style.getPropertyValue('--tilt'));
  const thing = {
    element, tilt, name: element.dataset.name, held: '', target: null, land: null,
    move: spring({ x: 0, y: 0, turn: tilt, size: 1, lift: 0, fade: 1 }, (now, speed) => {
      const lean = clamp(speed.x * 0.011, -16, 16);
      element.style.transform = `translate3d(${now.x}px, ${now.y - now.lift * 5}px, 0) rotate(${now.turn + lean}deg) scale(${Math.max(0.02, now.size)})`;
      face.style.opacity = clamp(now.fade);
      low.style.opacity = clamp(1 - now.lift) * clamp(now.fade);
      high.style.opacity = clamp(now.lift) * clamp(now.fade);
      if (thing.held && thing.home) notice(thing.home.x + now.x, thing.home.y + now.y);
      if (thing.land && Math.hypot(now.x - thing.move.goal.x, now.y - thing.move.goal.y) < 16) {
        const land = thing.land;
        thing.land = null;
        land();
      }
    }, HOME, { x: 0.1, y: 0.1, turn: 0.03 }),
  };
  return thing;
});

function pickUp(thing, how) {
  measure();
  thing.home = middle(thing.element.parentElement);
  thing.land = null;
  thing.held = how;
  thing.element.classList.add('held');
  thing.move.to({ turn: 0, size: 1.07, lift: 1, fade: 1 }, HAND);
}
function letGo(thing) {
  thing.held = '';
  thing.target = null;
  relax();
}
function goHome(thing) {
  letGo(thing);
  thing.element.classList.remove('held');
  thing.move.to({ x: 0, y: 0, turn: thing.tilt, size: 1, lift: 0, fade: 1 }, HOME);
}

// Drop: it flies into the screen, the glass ripples, the device dips, the line fills, a check is drawn.
function send(thing, place, aloud) {
  const { device } = place;
  letGo(thing);
  device.jobs++;
  device.move.to({ glow: 1 });
  let landed = false;
  thing.land = async () => {
    landed = true;
    thing.element.classList.remove('held');
    thing.move.to({ fade: 0 }, { ...FLIGHT, fade: [900, 60] });
    ripple(device.slot);
    device.move.kick('dip', 95);
    device.cap.classList.remove('sent');
    device.cap.classList.add('sending');
    device.state.textContent = 'Sending';
    const line = device.cap.querySelector('.line i');
    await play(line, [{ transform: 'scaleX(0)' }, { transform: 'scaleX(.24)', offset: 0.2 }, { transform: 'scaleX(.4)', offset: 0.42 }, { transform: 'scaleX(.86)', offset: 0.78 }, { transform: 'scaleX(1)' }],
      { duration: 1250, fill: 'forwards' });
    device.jobs--;
    if (!device.jobs) {
      device.cap.classList.replace('sending', 'sent');
      device.state.textContent = 'Sent';
      play(device.cap.querySelector('.tick path'), [{ strokeDashoffset: 1 }, { strokeDashoffset: 0 }], { duration: 300, easing: 'cubic-bezier(.3,0,.2,1)' });
      play(device.element.querySelector('.glow'), [{ opacity: 1 }, { opacity: 1, offset: 0.3 }, {}], { duration: 900, easing: 'ease-out' });
      device.move.to({ glow: 0.74 });
      later(2200).then(() => {
        if (device.jobs) return;
        device.cap.classList.remove('sent');
        device.state.textContent = 'Ready';
        line.getAnimations().forEach(animation => animation.cancel());
      });
    }
    if (aloud) say.textContent = `${thing.name} sent to ${device.name}`;
    // A fresh one is put back on the desk, so the next visitor finds it full.
    await later(500);
    if (thing.held) return;
    thing.move.put({ x: 0, y: 34, turn: thing.tilt * 2, size: 0.9, lift: 0, fade: 0 });
    thing.move.to({ y: 0, turn: thing.tilt, size: 1, fade: 1 }, HOME);
  };
  thing.move.to({ x: place.x - thing.home.x, y: place.y - thing.home.y, size: 0.15, turn: 0, lift: 0.4 }, FLIGHT);
  thing.undo = () => { if (!landed) { device.jobs--; relax(); } };
}

things.forEach(thing => {
  const { element, move } = thing;
  let hold = null;
  element.addEventListener('dragstart', event => event.preventDefault());
  element.addEventListener('pointerdown', event => {
    if (event.button) return;
    touched();
    if (thing.land) thing.undo();
    pickUp(thing, 'hand');
    element.setPointerCapture(event.pointerId);
    hold = { x: event.pageX - move.now.x, y: event.pageY - move.now.y, travelled: 0, fromX: event.pageX, fromY: event.pageY };
  });
  element.addEventListener('pointermove', event => {
    if (!hold) return;
    hold.travelled = Math.max(hold.travelled, Math.hypot(event.pageX - hold.fromX, event.pageY - hold.fromY));
    move.to({ x: event.pageX - hold.x, y: event.pageY - hold.y });
  });
  const release = event => {
    if (!hold) return;
    const tapped = hold.travelled < 6;
    hold = null;
    if (event.type === 'pointercancel') return goHome(thing);
    // A tap sends it by itself; a flick counts where it was going.
    const at = { x: thing.home.x + move.goal.x, y: thing.home.y + move.goal.y };
    const place = tapped ? places[Math.min(1, places.length - 1)]
      : under(event.pageX, event.pageY) || under(at.x, at.y) || under(at.x + move.speed.x * 0.16, at.y + move.speed.y * 0.16);
    if (place) send(thing, place, true); else goHome(thing);
  };
  element.addEventListener('pointerup', release);
  element.addEventListener('pointercancel', release);

  // Keyboard: Enter picks it up, the arrows choose a device, Enter drops it, Escape puts it back.
  const aim = index => {
    thing.target = (index + places.length) % places.length;
    const place = places[thing.target];
    move.to({ x: place.x - thing.home.x, y: place.y + place.h * 0.3 - thing.home.y }, { ...HOME, lift: [260, 30] });
    say.textContent = `${thing.name} over ${place.device.name}. Enter drops it, the arrow keys choose another device, Escape puts it back.`;
  };
  element.addEventListener('keydown', event => {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      if (event.repeat) return;
      touched();
      if (thing.held === 'keys') return send(thing, places[thing.target], true);
      if (thing.land) thing.undo();
      pickUp(thing, 'keys');
      aim(0);
    } else if (thing.held === 'keys' && /^Arrow(Left|Right|Up|Down)$/.test(event.key)) {
      event.preventDefault();
      aim(thing.target + (/Left|Up/.test(event.key) ? -1 : 1));
    } else if (thing.held === 'keys' && event.key === 'Escape') {
      goHome(thing);
      say.textContent = `${thing.name} is back on the desk`;
    }
  });
  element.addEventListener('blur', () => { if (thing.held === 'keys') goHome(thing); });
  // Screen readers click without a pointer.
  element.addEventListener('click', event => {
    if (event.detail || thing.held || thing.land) return;
    touched();
    pickUp(thing, 'keys');
    send(thing, places[Math.min(1, places.length - 1)], true);
  });
});

/* If nobody touches the desk, it slowly plays by itself. The first touch ends that for good. */
const hold = document.querySelector('#hold');
const shown = new Set();
let show = 0, turn = 0, auto = null, byHand = false;

function next(wait) {
  clearTimeout(show);
  if (!byHand && !still.matches && hold.getAttribute('aria-pressed') === 'false') show = setTimeout(perform, wait);
}
async function perform() {
  if (document.hidden || !shown.has(front) || root.classList.contains('opening') || document.querySelector(':popover-open')) return next(1500);
  const free = things.filter(thing => thing.element.offsetWidth);
  const thing = auto = free[[0, 2, 1, 3][turn % 4] % free.length];
  pickUp(thing, 'auto');
  thing.move.to({ y: -34 }, { ...SLOW, y: [70, 14] });
  await later(620);
  if (auto !== thing) return;
  const place = places[[1, 0, 2][turn++ % 3] % places.length];
  thing.move.to({ x: place.x - thing.home.x, y: place.y - thing.home.y }, SLOW);
  await later(1750);
  if (auto !== thing) return;
  auto = null;
  send(thing, place, false);
  next(6200);
}
function stopShow() {
  clearTimeout(show);
  if (auto) goHome(auto);
  auto = null;
}
function touched() {
  byHand = true;
  stopShow();
  hold.hidden = true;
}
hold.addEventListener('click', () => {
  const paused = hold.getAttribute('aria-pressed') === 'false';
  hold.setAttribute('aria-pressed', String(paused));
  hold.setAttribute('aria-label', paused ? 'Play the moving picture' : 'Pause the moving picture');
  if (paused) stopShow(); else next(400);
});

/* Scenes: each one is a drawing of its own progress (0 to 1), followed by a spring so wheel steps feel smooth. */
const part = (progress, from, to) => clamp((progress - from) / (to - from));
const ease = t => 1 - (1 - t) ** 3;
const settle = t => t >= 1 ? 1 : 1 - Math.exp(-6 * t) * Math.cos(5.2 * t) * (1 - t * t * t);
const css = (element, transform, opacity) => {
  if (transform !== null) element.style.transform = transform;
  if (opacity !== undefined) element.style.opacity = opacity;
};
const pieces = dev => ({ dev, slot: dev.querySelector('.slot'), body: dev.querySelector('.body'), off: dev.querySelector('.off'), glow: dev.querySelector('.glow b'), rest: all(':scope > .shade, :scope > .cap', dev), spill: dev.querySelector('.spill') });
function appearing(piece, t) {
  piece.rest.forEach(element => css(element, null, t));
  piece.spill.style.setProperty('--on', t);
}
function arrive(piece, t) {
  const up = settle(part(t, 0, 0.6)), on = part(t, 0.5, 0.8);
  css(piece.body, `translateY(${(1 - up) * 116}%)`);
  piece.slot.style.clipPath = t < 1 ? 'inset(-60% -60% 0)' : '';
  css(piece.off, null, 1 - on);
  css(piece.glow, `scale(${0.7 + 0.3 * ease(part(t, 0.6, 1))})`, 0.74 * part(t, 0.6, 1));
  appearing(piece, part(t, 0.3, 0.7));
}
// Where the middle of an element sits inside its scene, without any transform.
function inside(element, scene) {
  let x = element.offsetWidth / 2, y = element.offsetHeight / 2;
  for (let node = element; node && node !== scene; node = node.offsetParent) { x += node.offsetLeft; y += node.offsetTop; }
  return { x, y };
}

const drawings = {
  appear(scene) {
    const list = all('.dev', scene).map(pieces), band = scene.querySelector('.band');
    return p => {
      css(band, `translateX(${part(p, 0, 0.5) * 460}%)`, 0.55 * Math.sin(Math.PI * part(p, 0, 0.5)));
      list.forEach((piece, i) => arrive(piece, part(p, 0.12 + i * 0.12, 0.5 + i * 0.12)));
    };
  },
  tap(scene) {
    const [left, right] = all('.dev', scene).map(pieces), ring = scene.querySelector('.touch'), print = scene.querySelector('.moving');
    return p => {
      const together = ease(part(p, 0, 0.5)), bump = Math.sin(Math.PI * part(p, 0.48, 0.62));
      const across = part(p, 0.62, 0.92), glide = across * across * (3 - 2 * across);
      const u = left.dev.offsetHeight / 21, apart = (1 - together) * 7.5 + bump * 0.35;
      [left, right].forEach((phone, i) => {
        const x = (i ? 1 : -1) * apart * u;
        css(phone.slot, `translateX(${x}px) rotate(${(i ? 9 : -9) * (1 - together)}deg)`);
        [phone.glow, phone.spill, ...phone.rest].forEach(element => css(element, `translateX(${x}px)`));
      });
      css(ring, `scale(${0.1 + part(p, 0.5, 0.8) * 1.1})`, part(p, 0.5, 0.54) * (1 - part(p, 0.6, 0.8)) * 0.9);
      css(print, `translate(${(glide * 2 - 1) * 5.2 * u}px, ${-Math.sin(Math.PI * glide) * 1.6 * u}px) rotate(${Math.sin(Math.PI * 2 * glide) * 7 - 3 + glide * 6}deg) scale(${1 + Math.sin(Math.PI * glide) * 0.16})`, part(p, 0.12, 0.3));
    };
  },
  scan(scene) {
    const [laptop, phone] = all('.dev', scene).map(pieces), page = scene.querySelector('.page'), finder = scene.querySelector('.finder i');
    const parts = [...page.children];
    return p => {
      const up = settle(part(p, 0, 0.45)), found = ease(part(p, 0.45, 0.58));
      css(phone.slot, `translate(${(1 - up) * 30}%, ${(1 - up) * 118}%) rotate(${(1 - up) * 12}deg)`);
      appearing(phone, part(p, 0.2, 0.45));
      css(phone.glow, null, 0.74 * part(p, 0.6, 0.8));
      css(laptop.body, `perspective(900px) rotateY(${up * 4}deg)`);
      css(finder, `scale(${1.25 - found * 0.35})`, 1);
      css(page, `translateY(${(1 - ease(part(p, 0.58, 0.76))) * 101}%)`);
      parts.forEach((element, i) => css(element, `translateY(${(1 - settle(part(p, 0.66 + i * 0.025, 0.85 + i * 0.025))) * 34}px)`, part(p, 0.66 + i * 0.025, 0.78 + i * 0.025)));
    };
  },
  cross(scene) {
    const [from, to] = all('.dev', scene).map(pieces), print = scene.querySelector('.moving');
    return p => {
      const a = inside(from.slot, scene), b = inside(to.slot, scene), t = part(p, 0.3, 0.86), glide = t * t * (3 - 2 * t);
      const high = Math.sin(Math.PI * glide), size = 0.2 + 0.95 * Math.min(1, high * 1.7);
      css(print, `translate(${a.x + (b.x - a.x) * glide}px, ${a.y + (b.y - a.y) * glide - high * from.dev.offsetHeight * 0.52}px) rotate(${(glide - 0.5) * 22}deg) scale(${size})`, part(t, 0, 0.1) * (1 - part(t, 0.93, 1)));
      css(from.body, `perspective(900px) rotateY(${ease(part(p, 0, 0.3)) * 8}deg)`);
      css(to.body, `perspective(900px) translateY(${Math.sin(Math.PI * part(p, 0.84, 0.96)) * 3}px) rotateY(${ease(part(p, 0, 0.3)) * -8}deg)`);
      css(to.off, null, 0.82 * (1 - part(p, 0.05, 0.35)));
      css(to.glow, `scale(${0.8 + 0.2 * part(p, 0.84, 1)})`, 0.5 * part(p, 0.05, 0.35) + 0.4 * part(p, 0.84, 0.95));
    };
  },
  paste(scene) {
    const [from, to] = all('.dev', scene).map(pieces), note = scene.querySelector('.moving');
    const [copied, pasted] = all('mark', scene), [copy, paste] = all('.key', scene), stage = scene.querySelector('.stage');
    const press = t => 1 - 0.1 * Math.sin(Math.PI * t);
    return p => {
      const a = inside(copied, stage), b = inside(pasted, stage), t = part(p, 0.34, 0.74), glide = t * t * (3 - 2 * t), high = Math.sin(Math.PI * glide);
      css(copy, `translateX(-50%) scale(${press(part(p, 0.18, 0.34))})`, part(p, 0.05, 0.16));
      css(paste, `translateX(-50%) scale(${press(part(p, 0.74, 0.88))})`, part(p, 0.6, 0.7));
      css(note, `translate(${a.x + (b.x - a.x) * glide}px, ${a.y + (b.y - a.y) * glide - high * from.dev.offsetHeight * 0.55}px) rotate(${Math.sin(Math.PI * 2 * glide) * -5}deg) scale(${0.72 + high * 0.36})`, part(t, 0, 0.08) * (1 - part(t, 0.93, 1)));
      css(pasted, `scale(${0.9 + 0.1 * settle(part(p, 0.8, 1))})`, part(p, 0.78, 0.88));
      css(to.glow, null, 0.45 + 0.29 * part(p, 0.7, 0.9));
      css(from.body, `perspective(900px) rotateY(${high * 5}deg)`);
      css(to.body, `perspective(900px) rotateY(${high * -6}deg)`);
    };
  },
  same(scene) {
    const digits = all('.dev', scene).map(dev => all('.digit', dev).map(digit => ({ reel: digit.firstElementChild, value: Number(digit.style.getPropertyValue('--d')) })));
    return p => digits.forEach((row, d) => row.forEach(({ reel, value }, i) => {
      const t = ease(part(p, 0.05 + i * 0.09 + d * 0.05, 0.5 + i * 0.09));
      css(reel, `translateY(${-value * t * 1.2}em)`);
    }));
  },
};

const scenes = all('[data-scene]').map(element => {
  const draw = drawings[element.dataset.scene](element);
  return { element, move: spring({ p: 0 }, now => {
    const p = clamp(now.p);
    element.classList.toggle('live', p > 0 && p < 1);
    draw(p);
  }, { all: [130, 23] }, { p: 0.0008 }) };
});
function layout() {
  scenes.forEach(scene => { scene.top = scene.element.offsetTop; scene.height = scene.element.offsetHeight; });
  follow(true);
}
function follow(jump) {
  if (still.matches) return scenes.forEach(({ move }) => move.now.p === 1 || move.put({ p: 1 }));
  const bottom = scrollY + innerHeight;
  for (const { top, height, move } of scenes) {
    // From a third of the scene in view until its desk is.
    const p = clamp((bottom - top - height * 0.34) / (Math.max(height, 480) * 0.62));
    if (jump === true) move.put({ p }); else if (p !== move.goal.p) move.to({ p });
  }
}
addEventListener('scroll', follow, { passive: true });
new ResizeObserver(layout).observe(document.body);
still.addEventListener('change', () => { stopShow(); layout(); next(3000); });

new IntersectionObserver(entries => entries.forEach(entry => entry.isIntersecting ? shown.add(entry.target) : shown.delete(entry.target))).observe(front);
if (root.classList.contains('opening')) addEventListener('opened', () => next(2400), { once: true }); else next(3000);

/* Install command: a guess from the visitor's system, always changeable. Only the visible command is copied. */
const sheet = document.querySelector('#install');
const code = document.querySelector('#install-command');
const copy = document.querySelector('#copy-install');
const status = document.querySelector('#copy-status');
const choices = all('.segments button');

function choose(button) {
  choices.forEach(item => item.setAttribute('aria-pressed', String(item === button)));
  code.textContent = button.dataset.command;
  status.textContent = '';
  copied(false);
}
function copied(yes) {
  copy.classList.toggle('copied', yes);
  copy.querySelector('span').textContent = yes ? 'Copied' : 'Copy';
}
choose(choices[root.dataset.os === 'windows' ? 1 : 0]);
choices.forEach(button => button.addEventListener('click', () => choose(button)));
let copiedTimer = 0;
copy.addEventListener('click', async () => {
  try {
    if (!navigator.clipboard?.writeText) throw new Error('Unavailable');
    await navigator.clipboard.writeText(code.textContent);
    copied(true);
    play(copy.querySelector('.tick path'), [{ strokeDashoffset: 1 }, { strokeDashoffset: 0 }], { duration: 280, easing: 'cubic-bezier(.3,0,.2,1)' });
    status.textContent = choices[1].getAttribute('aria-pressed') === 'true' ? 'Copied. Paste it in PowerShell.' : 'Copied. Paste it in a terminal.';
    clearTimeout(copiedTimer);
    copiedTimer = setTimeout(copied, 2400, false);
  } catch {
    status.textContent = 'Select the command and copy it yourself.';
    getSelection().selectAllChildren(code);
  }
});
// Browsers from before popovers: the same buttons show and hide the sheet.
if (!('popover' in sheet)) {
  const toggle = on => sheet.classList.toggle('shown', on);
  all('[popovertarget]').forEach(button => button.addEventListener('click', event => { event.stopPropagation(); toggle(); }));
  addEventListener('click', event => { if (!sheet.contains(event.target)) toggle(false); });
  addEventListener('keydown', event => { if (event.key === 'Escape') toggle(false); });
}
