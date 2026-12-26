import {useEffect, useState} from 'react';
import {api, clean} from './ui';

const pictureCache = new Map<string, string>();
const thumbCache = new Map<string, string>();

export function deviceForm(device?: string, os?: string): 'phone' | 'laptop' {
  const d = (device || '').toLowerCase();
  if (d === 'phone' || d === 'tablet' || d === 'mobile') return 'phone';
  if (d === 'computer' || d === 'laptop' || d === 'desktop') return 'laptop';
  const o = (os || '').toLowerCase();
  if (o === 'android' || o === 'ios' || o === 'iphone' || o === 'ipad') return 'phone';
  return 'laptop';
}

export function useDevicePicture(pin: string, version?: string): string {
  const key = version ? `${pin}:${version}` : '';
  const [url, setUrl] = useState(() => (key ? pictureCache.get(key) || '' : ''));
  useEffect(() => {
    if (!key || !version) { setUrl(''); return; }
    const hit = pictureCache.get(key);
    if (hit !== undefined) { setUrl(hit); return; }
    let live = true;
    setUrl('');
    void api().Picture(pin, version).then(next => {
      if (next) pictureCache.set(key, next);
      if (live) setUrl(next || '');
    }).catch(() => { if (live) setUrl(''); });
    return () => { live = false; };
  }, [pin, version, key]);
  return url;
}

const IMAGE_EXT = /\.(jpe?g|png|gif)$/i;

export function useThumbnail(path: string, enabled: boolean): string {
  const canThumb = enabled && IMAGE_EXT.test(path);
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

function initialLetter(name: string): string {
  return [...clean(name).trim()][0]?.toUpperCase() || '?';
}

export function DeviceFigure({name, device, os, pin, version, size = 'card'}: {
  name: string, device?: string, os?: string, pin: string, version?: string, size?: 'card' | 'hero',
}) {
  const form = deviceForm(device, os);
  const picture = useDevicePicture(pin, version);
  const screenStyle = picture ? {backgroundImage: `url(${JSON.stringify(picture)})`} : undefined;
  return <div className={`device-frame device-${form} device-${size}`} aria-hidden="true">
    <div className="device-body">
      <div className="device-screen" data-empty={!picture || undefined} style={screenStyle}>
        {!picture && <span className="device-initial">{initialLetter(name)}</span>}
      </div>
    </div>
    {form === 'laptop' && <div className="device-base"/>}
  </div>;
}
