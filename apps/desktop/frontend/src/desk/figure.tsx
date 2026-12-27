// The drawn device: metal, glass and the picture on its screen. Sizes are in em, 20em is its height.
import type {CSSProperties, ReactNode} from 'react';
import {clean} from '../ui';

export type Form = 'phone' | 'tablet' | 'laptop' | 'desktop' | 'server' | 'nas' | 'pi';

const initial = (name: string) => [...clean(name).trim()][0]?.toUpperCase() || '?';

export function Figure({form, height, name = '', picture, off, children}: {
  form: Form, height: number, name?: string, picture?: string, off?: boolean, children?: ReactNode,
}) {
  const wall = picture ? {backgroundImage: `url(${JSON.stringify(picture)})`} : undefined;
  return <span className={`fig fig-${form}`} style={{fontSize: height / 20} as CSSProperties} data-off={off || undefined} aria-hidden="true">
    <span className="fig-body"><span className="fig-bezel"><span className="fig-screen">
      <span className="fig-wall" data-empty={!picture || undefined} style={wall}>{!picture && name && <b className="fig-initial">{initial(name)}</b>}</span>
      <span className="fig-dark"/>
      {children}
      <span className="fig-glass"/>
    </span></span></span>
    {form === 'laptop' && <span className="fig-base"/>}
  </span>;
}
