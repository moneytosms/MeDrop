'use strict';
// Synthetic interaction only: no clipboard, device discovery, files, storage,
// network request or real transfer. The demo's state is local to this page.
const demo = document.querySelector('#demo');
if (demo) {
  const peers = [...demo.querySelectorAll('.peer')];
  const send = demo.querySelector('#demo-send');
  const target = demo.querySelector('#demo-target');
  const status = demo.querySelector('#demo-status');
  const reduceMotion = matchMedia('(prefers-reduced-motion: reduce)');
  const names = { laptop: 'Laptop', phone: 'Android', server: 'Server' };
  let selected = 'phone';
  let timer;
  function reset() {
    clearTimeout(timer);
    demo.dataset.phase = 'idle';
    send.disabled = false;
    peers.forEach(peer => { peer.disabled = false; });
  }
  function finish() {
    clearTimeout(timer);
    demo.dataset.phase = 'done';
    send.disabled = false;
    peers.forEach(peer => { peer.disabled = false; });
    status.textContent = 'Demo complete. No actual file was sent.';
  }
  peers.forEach(peer => peer.addEventListener('click', () => {
    if (demo.dataset.phase === 'sending') return;
    reset();
    selected = peer.dataset.peer;
    demo.dataset.peer = selected;
    peers.forEach(button => button.setAttribute('aria-pressed', String(button === peer)));
    target.textContent = 'To ' + names[selected];
    status.textContent = 'Sample destination: ' + names[selected] + '. No actual files.';
  }));
  send.addEventListener('click', () => {
    if (demo.dataset.phase === 'sending') return;
    reset();
    status.textContent = 'Animating a sample transfer to ' + names[selected] + '.';
    if (reduceMotion.matches) {
      finish();
      return;
    }
    // Force the idle keyframe before starting another user-requested animation.
    void demo.offsetWidth;
    demo.dataset.phase = 'sending';
    send.disabled = true;
    peers.forEach(peer => { peer.disabled = true; });
    timer = setTimeout(finish, 1050);
  });
  reduceMotion.addEventListener('change', event => {
    if (event.matches && demo.dataset.phase === 'sending') finish();
  });
  reset();
}
