import {useEffect, useState} from 'react';
import {api} from './ui';
import type {Form} from './desk/figure';

const pictureCache = new Map<string, string>();
const thumbCache = new Map<string, string>();

export function deviceForm(device?: string, os?: string): Form {
  const d = (device || '').toLowerCase();
  if (d === 'phone' || d === 'tablet' || d === 'desktop' || d === 'server' || d === 'nas' || d === 'pi') return d;
  if (d === 'computer' || d === 'laptop') return 'laptop';
  const o = (os || '').toLowerCase();
  if (o === 'android' || o === 'ios' || o === 'iphone' || o === 'ipad') return 'phone';
  return 'laptop';
}

// '' means it has no picture, undefined that it is still on its way.
export function useDevicePicture(pin: string, version?: string): string | undefined {
  const key = version ? `${pin}:${version}` : '';
  const [loaded, setLoaded] = useState<{key: string, url: string}>();
  useEffect(() => {
    if (!key || !version || pictureCache.has(key)) return;
    let live = true;
    void api().Picture(pin, version).then(url => {
      if (url) pictureCache.set(key, url);
      if (live) setLoaded({key, url: url || ''});
    }).catch(() => { if (live) setLoaded({key, url: ''}); });
    return () => { live = false; };
  }, [pin, version, key]);
  return key ? pictureCache.get(key) ?? (loaded?.key === key ? loaded.url : undefined) : '';
}

const IMAGE_EXT = /\.(jpe?g|png|gif)$/i;
const VIDEO_EXT = /\.(mp4|mov|m4v|mkv|webm)$/i;

export function useThumbnail(path: string, enabled: boolean): string {
  const canThumb = enabled && (IMAGE_EXT.test(path) || VIDEO_EXT.test(path));
  const [url, setUrl] = useState(() => (canThumb ? thumbCache.get(path) || '' : ''));
  useEffect(() => {
    if (!canThumb) { setUrl(''); return; }
    const hit = thumbCache.get(path);
    if (hit !== undefined) { setUrl(hit); return; }
    let live = true;
    setUrl('');
    void api().Thumbnail(path).then(next => {
      thumbCache.set(path, next || '');
      if (live) setUrl(next || '');
    }).catch(() => { if (live) setUrl(''); });
    return () => { live = false; };
  }, [path, canThumb]);
  return url;
}
