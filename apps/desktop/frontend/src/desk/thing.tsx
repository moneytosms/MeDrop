// Files as things: a photo is a print, a document a sheet of paper, text a note.
import {useEffect, useState} from 'react';
import {useThumbnail} from '../picture';
import {Icon, api, baseName, clean, count, firstLine} from '../ui';

export type Look = {kind: string, name: string, path?: string, text?: string, files?: number}; // kind is file, text, url or clipboard

const ext = (name: string) => /\.([a-z0-9]{1,5})$/i.exec(name)?.[1]?.toUpperCase() || '';
const PLAYS = /^(MP4|MOV|MKV|WEBM|AVI|M4V|MP3|M4A|WAV|FLAC|OGG)$/;
// Every thing lies a little differently, and always the same way.
export const tilt = (key: string) => {
  let h = 7;
  for (const c of key) h = (h * 31 + c.charCodeAt(0)) | 0;
  return (Math.abs(h) % 90) / 10 - 4.5;
};

export function ThingFigure({look, height}: {look: Look, height: number}) {
  const isFile = look.kind === 'file', name = clean(look.name), kind = ext(name);
  const photo = useThumbnail(look.path || '', isFile);
  return <span className="thing-fig" style={{fontSize: height / 10}} data-many={(look.files || 1) > 1 || undefined} aria-hidden="true">
    {!isFile ? <span className="sheet-fig note"><span className="note-text"><bdi>{look.text || '…'}</bdi></span>{look.kind === 'url' && <Icon name="link" size={height * .17}/>}</span>
      : photo ? <span className="sheet-fig print"><img src={photo} alt="" draggable={false}/></span>
      : <span className="sheet-fig paper"><span className="paper-lines"/>{PLAYS.test(kind) && <span className="paper-play"/>}<b>{kind || 'File'}</b></span>}
  </span>;
}

// The first words of received notes, read only to show them.
const read = new Map<string, string>();
export function useWords(paths: string[]): (path: string) => string {
  const [, again] = useState(0);
  const key = paths.join('\n');
  useEffect(() => {
    let live = true;
    for (const path of paths) if (!read.has(path)) void api().InboxText(path).then(raw => { read.set(path, firstLine(raw)); if (live) again(n => n + 1); }).catch(() => {});
    return () => { live = false; };
  }, [key]);
  return path => read.get(path) || '';
}

export const lookName = (l: Look) => l.kind !== 'file' ? l.text || (l.kind === 'url' ? 'Link' : 'Text') : clean(l.name);
export const heldLook = (files: string[], text: string): Look => text
  ? {kind: 'text', name: '', text: firstLine(text)}
  : {kind: 'file', name: baseName(files[0] || ''), files: files.length};
export const lookTitle = (l: Look) => (l.files || 1) > 1 ? count(l.files!, 'file') : lookName(l);
