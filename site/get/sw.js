// Turns what the page receives into an ordinary download, so a large file goes
// to disk while it arrives instead of being held in memory.
'use strict';
const waiting = new Map();

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', event => event.waitUntil(self.clients.claim()));

self.addEventListener('message', event => {
  const d = event.data;
  if (!d || !d.id) return; // a ping only keeps this worker running
  waiting.set(d.id, d);
  setTimeout(() => waiting.delete(d.id), 30000);
  d.port.postMessage('waiting');
});

self.addEventListener('fetch', event => {
  const url = new URL(event.request.url);
  const at = url.pathname.indexOf('/_stream/');
  if (url.origin !== self.location.origin || at < 0) return;
  const id = url.pathname.slice(at + 9);
  const d = waiting.get(id);
  if (!d) {
    event.respondWith(new Response('gone', {status: 410}));
    return;
  }
  waiting.delete(id);
  const name = encodeURIComponent(d.name).replace(/['()*]/g, c => '%' + c.charCodeAt(0).toString(16).toUpperCase());
  event.respondWith(new Response(d.readable, {headers: {
    'Content-Type': 'application/octet-stream',
    'Content-Disposition': "attachment; filename*=UTF-8''" + name,
    'Content-Length': String(d.size),
    'Content-Security-Policy': "default-src 'none'",
    'X-Content-Type-Options': 'nosniff',
  }}));
  d.port.postMessage('started');
});
