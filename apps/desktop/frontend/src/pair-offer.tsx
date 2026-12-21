import {useEffect, useRef, useState} from 'react';

export type PairingOffer = {id:string, code:string, offer_card:string, qr_png:string, expires_at:string};
type OfferAPI = {
  StartPairingOffer(): Promise<PairingOffer>;
  CancelPairingOffer(id:string): Promise<void>;
  CopyText(value:string): Promise<void>;
};

export function PairOffer({getAPI, disabled}: {getAPI:() => OfferAPI, disabled:boolean}) {
  const [offer, setOffer] = useState<PairingOffer|null>(null);
  const [seconds, setSeconds] = useState(0);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const active = useRef<{id:string, api:OfferAPI}|null>(null);
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      const current = active.current;
      active.current = null;
      if (current) void current.api.CancelPairingOffer(current.id).catch(() => {});
    };
  }, []);

  useEffect(() => {
    if (!offer) return;
    const update = () => {
      const remaining = Math.max(0, Math.ceil((Date.parse(offer.expires_at) - Date.now()) / 1000));
      setSeconds(remaining);
      if (remaining === 0) {
        active.current = null;
        setOffer(null);
        setNotice('Pairing code expired.');
      }
    };
    update();
    const timer = window.setInterval(update, 500);
    return () => window.clearInterval(timer);
  }, [offer]);

  const start = async () => {
    setBusy(true);
    setNotice('');
    try {
      const api = getAPI();
      const result = await api.StartPairingOffer();
      if (!mounted.current) {
        await api.CancelPairingOffer(result.id);
        return;
      }
      active.current = {id: result.id, api};
      setOffer(result);
    } catch {
      if (mounted.current) setNotice('Could not start a pairing offer. Check the daemon or wait for an active code to expire.');
    } finally {
      if (mounted.current) setBusy(false);
    }
  };
  const cancel = async () => {
    const current = active.current;
    if (!current) return;
    setBusy(true);
    try {
      await current.api.CancelPairingOffer(current.id);
      if (mounted.current) {
        active.current = null;
        setOffer(null);
        setNotice('Pairing offer closed.');
      }
    } catch {
      if (mounted.current) setNotice('Could not close the offer. It will still expire automatically.');
    } finally {
      if (mounted.current) setBusy(false);
    }
  };
  const copy = async (value:string) => {
    try {
      await getAPI().CopyText(value);
      if (mounted.current) setNotice('Copied. Share it privately before it expires.');
    } catch {
      if (mounted.current) setNotice('Could not copy. Select the code or card manually.');
    }
  };

  return <section aria-labelledby="pair-offer-title">
    <h3 id="pair-offer-title">Show this device</h3>
    <p className="muted">A code or scan does not grant trust. Verify the full fingerprint on both devices.</p>
    {!offer ? <button type="button" disabled={disabled || busy} onClick={() => void start()}>Show one-time code and QR</button> : <>
      <img alt="Scan this private pairing QR" width="196" height="196" src={'data:image/png;base64,' + offer.qr_png} />
      <p><strong aria-label="One-time pairing code">{offer.code}</strong> · Expires in {seconds}s</p>
      <label>Private pairing card<input value={offer.offer_card} readOnly spellCheck={false} /></label>
      <button type="button" onClick={() => void copy(offer.code)}>Copy code</button>
      <button type="button" onClick={() => void copy(offer.offer_card)}>Copy card</button>
      <button type="button" disabled={busy} onClick={() => void cancel()}>Cancel offer</button>
    </>}
    {notice && <p role="status">{notice}</p>}
  </section>;
}
