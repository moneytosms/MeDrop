// Check that clicks give feedback at once, and that reduced motion turns transitions off.
import { startBrowser } from './check-harness.mjs';

const browser = await startBrowser(process.argv[2], 'motion');
const failures = [];
const expect = (condition, message) => { if (!condition) failures.push(message); };

// Time from a click to the first visible text change, in milliseconds.
const feedbackScript = (selector, action) => `(async () => {
  const target = document.querySelector(${JSON.stringify(selector)});
  const start = performance.now();
  let elapsed = null;
  const observer = new MutationObserver(() => { if (elapsed === null) elapsed = performance.now() - start; });
  observer.observe(document.querySelector('.hero'), { subtree: true, childList: true, characterData: true, attributes: true });
  ${action}
  await new Promise(r => setTimeout(r, 200));
  observer.disconnect();
  return { elapsed, target: !!target };
})()`;

try {
  await browser.call('Page.enable');

  for (const reducedMotion of [false, true]) {
    await browser.open(1440, { scheme: 'light', reducedMotion });
    const label = reducedMotion ? 'reduced motion' : 'default motion';

    const transition = await browser.js(`getComputedStyle(document.querySelector('.button')).transitionDuration`);
    expect(reducedMotion ? transition === '0s' : transition !== '0s',
      `${label}: button transition is ${transition}`);

    const animations = await browser.js(`document.getAnimations().length`);
    expect(animations === 0, `${label}: ${animations} running animation(s) after load`);
  }

  // Feedback speed, default motion, desktop width.
  await browser.open(1440, { scheme: 'light' });
  await browser.js(`(() => {
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => {} } });
  })()`);

  const segment = await browser.js(feedbackScript('.segments button',
    `[...document.querySelectorAll('.segments button')].find(b => b.textContent === 'Windows').click();`));
  expect(segment.elapsed !== null && segment.elapsed < 100,
    `choosing Windows shows no change within 100 ms (${segment.elapsed} ms)`);
  await browser.js(`[...document.querySelectorAll('.segments button')].find(b => b.textContent === 'Mac and Linux').click()`);

  const copy = await browser.js(feedbackScript('#copy-install',
    `document.querySelector('#copy-install').click();`));
  expect(copy.elapsed !== null && copy.elapsed < 100,
    `copy shows no status within 100 ms (${copy.elapsed} ms)`);

  // Every shown control and navigation link is at least 32 px high (hidden ones have no box).
  const small = await browser.js(`[...document.querySelectorAll('button, .button, .brand, .top nav a, footer nav a')]
    .filter(el => el.getClientRects().length && el.getBoundingClientRect().height < 32).map(el => el.textContent.trim())`);
  expect(small.length === 0, `targets shorter than 32 px: ${small.join(', ')}`);

  console.log('Motion checks: feedback time, reduced motion and target size checked at 1440 px.');
} finally {
  await browser.close();
}
if (failures.length) {
  console.error(failures.join('\n'));
  process.exit(1);
}
console.log('Motion checks passed.');
