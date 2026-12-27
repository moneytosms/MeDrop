// Where everything stands. Pure numbers in window pixels, so a drag never has to measure the page.
import type {Form} from './figure';

export const TOP = 64;
export type Spot = {x: number, h: number, w: number, feet: number, slot: number, below: number}; // x is the middle, w what the device covers, slot its share of the desk, below the gap to its name
export type Room = {width: number, wide: number, height: number, horizon: number, feet: number, spots: Spot[], thing: number};

// How wide each kind is for a height of 1. A laptop is counted with its base.
export const WIDE: Record<Form, number> = {phone: .485, tablet: .76, laptop: 1.42, desktop: 1.1, server: .56, nas: .8, pi: .9};
const clamp = (low: number, v: number, high: number) => Math.max(low, Math.min(v, high));

export function arrange(width: number, height: number, items: {form: Form, back: boolean}[]): Room {
  const n = items.length, low = height * .655, far = items.every(i => i.back) ? .8 : .58;
  const tallest = Math.min(low - TOP - 18, height * .405);
  const smallest = Math.min(tallest, clamp(112, height * .235, 260));
  const edge = clamp(20, width * .045, 96), roomy = clamp(20, width * .035, 76);
  // A laptop is as tall as a phone in the hand, not twice its size.
  const tall = (i: {form: Form, back: boolean}, h: number) => h * (i.back ? far : 1) * (i.form === 'laptop' && n > 1 ? .9 : 1);
  // When it gets crowded, neighbours may stand a little in front of each other.
  const measure = (h: number, tight: number) => {
    const gap = roomy * (.45 + .55 * h / tallest);
    const slots = items.map(i => i.back ? Math.max(tall(i, h) * WIDE[i.form] * tight, 96) : Math.max(tall(i, h) * WIDE[i.form] * tight, 138));
    return {gap, slots, sum: slots.reduce((a, b) => a + b, 0) + gap * Math.max(0, n - 1)};
  };
  let h = tallest, tight = 1;
  const room = width - edge * 2;
  while (h > smallest && measure(h, 1).sum > room) h -= 2;
  h = Math.round(Math.max(h, smallest));
  while (tight > .74 && measure(h, tight).sum > room) tight -= .02;
  if (measure(h, tight).sum > room) tight = .9; // more than fits: they go on sideways
  const {gap, slots, sum} = measure(h, tight);
  const wide = Math.max(width, Math.ceil(sum + edge * 2));
  // Smaller devices stand a little higher, so the wall above them is not empty.
  const feet = Math.round(Math.min(height - clamp(78, height * .165, 150) - 74, low - (tallest - h) * .42));
  const horizon = feet - Math.round(clamp(9, height * .022, 22));
  // Two or three devices do not huddle in the middle of a big window.
  const spare = (width - edge * 2 - sum) / (n + 1), air = spare > 0 ? Math.min(spare, gap * 1.4) : 0;
  let x = (wide - sum - air * Math.max(0, n - 1)) / 2;
  const spots = items.map((i, k) => {
    const s = slots[k]!, t = Math.round(tall(i, h)), step = i.back ? horizon + 3 : tight < 1 && k % 2 ? Math.round((feet + horizon) / 2) : feet;
    const spot = {x: Math.round(x + s / 2), h: t, w: Math.round(t * WIDE[i.form]), feet: step, slot: Math.round(s + gap * .8), below: feet - step + 18};
    x += s + gap + air;
    return spot;
  });
  return {width, wide, height, horizon, feet, spots, thing: Math.round(clamp(54, height * .118, 112))};
}

// The same scene from close by: one device large on the left, room for its page on the right.
export function closeUp(width: number, height: number, form: Form): Spot & {panel: number} {
  const panel = Math.round(width < 900 ? width * .46 : Math.max(width * .47, width / 2 - 80));
  const h = Math.round(Math.min(height * .58, height - TOP - 150, (panel - 56) / WIDE[form]));
  return {x: Math.round(panel / 2 + 4), h, w: Math.round(h * WIDE[form]), feet: Math.round(Math.min(height - 96, (height + h) / 2 + 24)), slot: 0, below: 14, panel};
}
