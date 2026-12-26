// Check the opening, how fast clicks answer, that everything comes to rest, and reduced motion.
import { startBrowser } from './check-harness.mjs';

const browser = await startBrowser(process.argv[2], 'motion');
const failures = [];
const expect = (condition, message) => { if (!condition) failures.push(message); };
const opening = () => browser.js(`document.documentElement.classList.contains('opening')`);
const running = () => browser.js(`document.getAnimations().length`);

// Time from an action to the first visible change, in milliseconds.
const feedbackScript = action => `(async () => {
  const start = performance.now();
  let elapsed = null;
  const observer = new MutationObserver(() => { if (elapsed === null) elapsed = performance.now() - start; });
  observer.observe(document.querySelector('#install'), { subtree: true, childList: true, characterData: true, attributes: true });
  ${action}
  await new Promise(r => setTimeout(r, 200));
  observer.disconnect();
  return elapsed;
})()`;

try {
  await browser.call('Page.addScriptToEvaluateOnNewDocument', { source: `
    addEventListener('opened', () => { window.__opened = performance.now(); });
    window.__opening = false;
    document.addEventListener('DOMContentLoaded', () => {
      window.__opening = document.documentElement.classList.contains('opening');
      const h1 = document.querySelector('h1');
      window.__headline = h1.checkVisibility({ opacityProperty: true, visibilityProperty: true }) && h1.getAnimations({ subtree: true }).length === 0;
    });
    new PerformanceObserver(list => list.getEntries().forEach(e => { window.__largest = e.element?.tagName; window.__painted = e.startTime; })).observe({ type: 'largest-contentful-paint', buffered: true });` });

  // First visit: it plays once, the headline is there from the first paint, and it ends by itself.
  await browser.open(1280);
  expect(await browser.js('window.__opening'), 'the opening does not play on the first visit');
  expect(await browser.js('window.__headline'), 'the headline waits for the opening');
  await browser.until(async () => !await opening(), 'the opening never ends');
  const first = await browser.js(`({ opened: window.__opened, largest: window.__largest, painted: window.__painted, first: performance.getEntriesByName('first-contentful-paint')[0].startTime })`);
  expect(first.largest === 'H1' && first.painted - first.first < 50, `largest paint is ${first.largest} ${first.painted - first.first} ms after the first`);
  await browser.wait(400);
  expect(await running() === 0, `${await running()} animation(s) still run after the opening`);
  const mark = await browser.js(`(() => { const i = document.querySelector('.brand img'); return getComputedStyle(i).opacity + getComputedStyle(document.querySelector('.slab')).display; })()`);
  expect(mark === '1none', `the mark is not in its place after the opening (${mark})`);

  // Any key, click or scroll ends it at once.
  for (const [name, act] of [
    ['key', () => browser.key('Shift')],
    ['click', () => browser.mouse('mousePressed', 600, 200)],
    ['scroll', () => browser.call('Input.dispatchMouseEvent', { type: 'mouseWheel', x: 600, y: 300, deltaX: 0, deltaY: 40 })],
  ]) {
    await browser.open(1280, { opening: true });
    expect(await opening(), `${name}: the opening was not playing`);
    await browser.js(`addEventListener(${JSON.stringify({ key: 'keydown', click: 'pointerdown', scroll: 'wheel' }[name])}, () => { window.__acted = performance.now(); }, { once: true, capture: true })`);
    await act();
    await browser.until(async () => !await opening(), `${name} does not end the opening`);
    const took = await browser.js('window.__opened - window.__acted');
    expect(took < 260, `${name}: the opening took ${took} ms to end`);
  }

  // A phone reports a resize and a scroll while loading; those must not end it.
  await browser.open(390, { opening: true, height: 740 });
  await browser.js(`dispatchEvent(new Event('resize')); dispatchEvent(new Event('scroll'));`);
  await browser.until(async () => !await opening(), 'the opening never ends on a phone');
  expect(await browser.js('window.__opened') >= 1450, 'a resize or scroll event without movement ends the opening');

  // Every scene reaches its end when its desk is in view: no dark screen, nothing half shown.
  await browser.open(1280, { height: 800 });
  const unfinished = await browser.js(`(async () => {
    const left = [];
    for (const scene of document.querySelectorAll('[data-scene]')) {
      scrollTo({ top: scene.offsetTop + scene.offsetHeight - innerHeight, behavior: 'instant' });
      await new Promise(r => setTimeout(r, 900));
      const half = [...scene.querySelectorAll('.off, .page > *, .key, mark, .cap, .shade')].filter(e => getComputedStyle(e).opacity !== (e.matches('.off') ? '0' : '1'));
      if (half.length) left.push(scene.id + ': ' + half.map(e => e.className || e.tagName).join(' '));
    }
    return left;
  })()`);
  expect(!unfinished.length, `scenes that never finish: ${unfinished.join('; ')}`);

  // It is skipped when coming back, for a link to a section, and with reduced motion.
  await browser.open(1280);
  expect(!await browser.js('window.__opening'), 'the opening plays again in the same visit');
  // A reload plays it again from the top, also when scrolled down on a link to a section.
  await browser.open(1280, { hash: '#private' });
  await browser.js('window.__before = true; scrollTo(0, 1200)');
  await browser.call('Page.reload');
  await browser.until(() => browser.js(`!window.__before && document.readyState === 'complete'`), 'the reload never finished');
  expect(await browser.js(`window.__opening && scrollY === 0 && !location.hash`), 'a reload does not play the opening from the top');
  await browser.open(1280, { opening: true, hash: '#private' });
  expect(!await browser.js('window.__opening'), 'the opening plays on a link to a section');
  await browser.open(1280, { opening: true, reducedMotion: true });
  expect(!await browser.js('window.__opening'), 'the opening plays with reduced motion');

  // Reduced motion: nothing moves, every scene shows its end, and the desk still works.
  await browser.wait(3600);
  const calm = await browser.js(`({ running: document.getAnimations().length, button: getComputedStyle(document.querySelector('.go')).transitionDuration,
    off: [...document.querySelectorAll('.off')].every(e => getComputedStyle(e).opacity === '0'), hold: getComputedStyle(document.querySelector('.hold')).display,
    states: [...document.querySelectorAll('#devices .state')].map(e => e.textContent.trim()).join() })`);
  expect(calm.running === 0 && calm.button === '0s', `reduced motion: ${calm.running} animation(s), button transition ${calm.button}`);
  expect(calm.off, 'reduced motion: a screen stays dark');
  expect(calm.hold === 'none' && calm.states === 'Ready,Ready,Ready', `reduced motion: the desk plays by itself (${calm.states})`);
  await browser.js(`document.querySelector('.thing').focus()`);
  await browser.key('Enter');
  await browser.key('Enter');
  await browser.until(() => browser.js(`document.querySelector('#say').textContent === 'Sunset.jpg sent to Pixel'`), 'reduced motion: the desk does not send');

  // Left alone, the desk plays by itself; Pause stops it and then nothing is drawn any more.
  await browser.open(1280, { height: 800 });
  await browser.until(() => browser.js(`[...document.querySelectorAll('#devices .state')].some(e => e.textContent.trim() === 'Sending')`), 'the desk does not play by itself');
  await browser.click('#hold');
  await browser.wait(4800);
  const frames = await browser.js(`(async () => {
    let changes = 0;
    const observer = new MutationObserver(list => { changes += list.length; });
    observer.observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true });
    await new Promise(r => setTimeout(r, 1200));
    return changes + document.getAnimations().length;
  })()`);
  expect(frames === 0, `the page keeps working while nothing happens (${frames} changes)`);

  // Feedback speed.
  await browser.js(`Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => {} } })`);
  const segment = await browser.js(feedbackScript(`document.querySelector('.segments button:last-child').click();`));
  expect(segment !== null && segment < 100, `choosing Windows shows no change within 100 ms (${segment} ms)`);
  const copy = await browser.js(feedbackScript(`document.querySelector('#copy-install').click();`));
  expect(copy !== null && copy < 100, `copy shows no change within 100 ms (${copy} ms)`);

  console.log(`Motion checks: opening (${Math.round(first.opened)} ms after navigation), early end, skips, rest, feedback and reduced motion checked.`);
} finally {
  await browser.close();
}
if (failures.length) {
  console.error(failures.join('\n'));
  process.exit(1);
}
console.log('Motion checks passed.');
