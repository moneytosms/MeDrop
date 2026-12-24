import {useEffect, useEffectEvent, useRef, useState} from 'react';

export function PairCamera({onCard, fallback = 'Use a PNG or paste the pairing card text instead.'}: {onCard: (raw: string) => void, fallback?: string}) {
  const video = useRef<HTMLVideoElement>(null);
  const [status, setStatus] = useState('Waiting for camera access…');
  const [ended, setEnded] = useState(false);
  const previewCard = useEffectEvent(onCard);

  useEffect(() => {
    const player = video.current;
    if (!player) return;
    let active = true;
    let stream: MediaStream | undefined;
    let frame: number | undefined;
    const timeout = window.setTimeout(() => finish('Camera scan timed out.'), 60_000);

    function stop() {
      active = false;
      window.clearTimeout(timeout);
      window.clearTimeout(frame);
      stream?.getTracks().forEach(track => track.stop());
      player!.srcObject = null;
    }
    function finish(message: string) {
      stop();
      setStatus(message + ' ' + fallback);
      setEnded(true);
    }
    const hide = () => { if (document.hidden && active) finish('Camera stopped when the window was hidden.'); };
    const leave = () => { if (active) finish('Camera stopped.'); };
    document.addEventListener('visibilitychange', hide);
    window.addEventListener('pagehide', leave);

    async function start(player: HTMLVideoElement) {
      try {
        if (!navigator.mediaDevices?.getUserMedia) throw new Error('Camera unavailable');
        const source = await navigator.mediaDevices.getUserMedia({
          audio: false, video: {width: {ideal: 960}, height: {ideal: 720}, facingMode: {ideal: 'environment'}},
        });
        if (!active) {
          source.getTracks().forEach(track => track.stop());
          return;
        }
        stream = source;
        player.srcObject = source;
        const {default: scan} = await import('jsqr');
        if (!active) return;
        await player.play();
        if (!active) return;
        const canvas = document.createElement('canvas');
        const ctx = canvas.getContext('2d', {willReadFrequently: true});
        if (!ctx) throw new Error('No canvas');
        setStatus('Point the camera at the other device’s pairing QR.');
        function read() {
          if (!active) return;
          try {
            if (player.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA && player.videoWidth && player.videoHeight) {
              const scale = Math.min(1, 960 / Math.max(player.videoWidth, player.videoHeight));
              const width = Math.max(1, Math.round(player.videoWidth * scale));
              const height = Math.max(1, Math.round(player.videoHeight * scale));
              if (canvas.width !== width) canvas.width = width;
              if (canvas.height !== height) canvas.height = height;
              ctx!.drawImage(player, 0, 0, width, height);
              const raw = scan(ctx!.getImageData(0, 0, width, height).data, width, height, {inversionAttempts: 'dontInvert'})?.data;
              if (raw?.startsWith('deviceshare://pair?') && new TextEncoder().encode(raw).length <= 1024) {
                stop();
                previewCard(raw);
                return;
              }
            }
            frame = window.setTimeout(read, 200);
          } catch {
            finish('Could not read camera frames.');
          }
        }
        read();
      } catch {
        if (active) finish('Camera unavailable or permission denied.');
      }
    }

    void start(player);
    return () => {
      stop();
      document.removeEventListener('visibilitychange', hide);
      window.removeEventListener('pagehide', leave);
    };
  }, []);

  return <div>
    <p role="status">{status}</p>
    <video ref={video} aria-label="Pairing camera preview" muted playsInline hidden={ended}
      style={{maxWidth: '100%', maxHeight: '14rem'}} />
  </div>;
}
