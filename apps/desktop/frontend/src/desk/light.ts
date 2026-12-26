// The light a screen throws on the wall: the average colors of its left, middle and
// right, a little more saturated than the picture itself.
import {useEffect, useState} from 'react';

export type Light = readonly [left: string, middle: string, right: string];
export const WARM: Light = ['#d8cdbb', '#e3dac9', '#d8cdbb']; // a screen without a picture
const known = new Map<string, Light>();

function vivid(r: number, g: number, b: number) {
  const hi = Math.max(r, g, b), lo = Math.min(r, g, b), mid = (hi + lo) / 2;
  const more = hi === lo ? 1 : 1 + 1.5 * (1 - (hi - lo) / 255);
  const lit = mid < 110 ? 110 / Math.max(mid, 24) : mid > 190 ? 190 / mid : 1; // very dark and very pale pictures still glow
  const fix = (v: number) => Math.round(Math.max(0, Math.min(255, (mid + (v - mid) * more) * Math.min(lit, 2.4))));
  return `rgb(${fix(r)} ${fix(g)} ${fix(b)})`;
}

async function read(url: string): Promise<Light> {
  const image = new Image();
  image.src = url;
  await image.decode();
  const canvas = document.createElement('canvas');
  canvas.width = 9; canvas.height = 6;
  const c = canvas.getContext('2d', {willReadFrequently: true})!;
  c.drawImage(image, 0, 0, 9, 6);
  const {data} = c.getImageData(0, 0, 9, 6);
  const third = (from: number) => {
    const sum = [0, 0, 0];
    let weight = 0;
    for (let y = 0; y < 6; y++) for (let x = from; x < from + 3; x++) {
      const i = (y * 9 + x) * 4, r = data[i]!, g = data[i + 1]!, b = data[i + 2]!;
      const w = 1 + (Math.max(r, g, b) - Math.min(r, g, b)) / 32; // colored parts count more than grey ones
      sum[0]! += r * w; sum[1]! += g * w; sum[2]! += b * w; weight += w;
    }
    return vivid(sum[0]! / weight, sum[1]! / weight, sum[2]! / weight);
  };
  return [third(0), third(3), third(6)];
}

export function useLight(url: string | undefined): Light {
  const [light, setLight] = useState<Light>(() => url && known.get(url) || WARM);
  useEffect(() => {
    if (!url) { setLight(WARM); return; }
    const hit = known.get(url);
    if (hit) { setLight(hit); return; }
    let live = true;
    read(url).then(l => { known.set(url, l); if (live) setLight(l); }).catch(() => { if (live) setLight(WARM); });
    return () => { live = false; };
  }, [url]);
  return light;
}
