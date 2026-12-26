import {useCallback, useEffect, useRef, useState} from 'react';
import {Icon, Sheet, api, clean, size, when, type Person} from './ui';
import {personDisplay} from './sync';

type OfferFormat = 'text' | 'html' | 'url';
type OfferReceipt = {offer_id: string, expires: string};
type ClipPreview = {format: OfferFormat, text: string};
type PNGReview = {key: string, width: number, height: number, size: number, expires: string};
type HistoryEntry = {peer: string, format: string, size: number, received: string, preview?: string, removal_key?: string};
type ClipboardHistoryView = {enabled: boolean, entries: HistoryEntry[]};
type FileRequest = {id: string, peer: string, expires: string, file_ref: {name: string, size_bytes: number}};
type SourceItem = {generation: string, received: string, expires: string, format: 'text', size: number, digest: string};
type SourceView = {enabled: boolean, peer?: string, fingerprint?: string, format?: 'text', runtime: 'volatile_application_inbox', current?: SourceItem};
type SourceReceipt = {state: 'enabled' | 'paused' | 'cleared' | 'cancelled', status: SourceView};
type SourcePreview = Pick<SourceItem, 'generation' | 'expires' | 'format' | 'size' | 'digest'> & {state: 'received', text: string};

type ClipboardAPI = {
  OfferClipboard(peer: string, pin: string, text: string): Promise<OfferReceipt>;
  OfferTypedClipboard(peer: string, pin: string, format: OfferFormat, text: string): Promise<OfferReceipt>;
  OfferClipboardPNG(peer: string, pin: string): Promise<OfferReceipt | null>;
  CancelClipboardOffer(id: string): Promise<boolean>;
  PullClipboardPreview(peer: string, pin: string): Promise<ClipPreview>;
  SaveClipboardPNG(peer: string, pin: string): Promise<{saved: boolean, preview?: ClipPreview}>;
  ReviewClipboardPNG(peer: string, pin: string): Promise<PNGReview>;
  SaveReviewedClipboardPNG(key: string): Promise<boolean>;
  DiscardClipboardPNGReview(key: string): Promise<void>;
  PasteClipboard(): Promise<string>;
  CopyText(text: string): Promise<void>;
  EnableDraftClipboardPolicy(peer: string, pin: string): Promise<{state: 'enabled' | 'cancelled'}>;
  PauseDraftClipboardPolicy(peer: string, pin: string): Promise<{state: 'paused' | 'cancelled'}>;
  StartDraftClipboardForwarding(peer: string, pin: string): Promise<string>;
  StartDraftClipboardDelivery(peer: string, pin: string): Promise<string>;
  StopDraftClipboardForwarding(id: string): Promise<void>;
  OfferCopiedDraft(id: string, text: string): Promise<{state: 'offered' | 'skipped', offer_id?: string, expires?: string, auto_delivery?: 'received' | 'not_confirmed'}>;
  ClipboardHistory(): Promise<ClipboardHistoryView>;
  ClearClipboardHistory(): Promise<{cleared: boolean, deleted: number}>;
  RemoveClipboardHistoryEntry(key: string): Promise<{removed: boolean}>;
  ClipboardFileRequests(): Promise<FileRequest[]>;
  ApproveClipboardFileRequest(noticeID: string): Promise<{queued: boolean, transfer_id?: string}>;
  SourceInboxStatus(): Promise<SourceView>;
  EnableSourceInbox(peer: string, pin: string): Promise<SourceReceipt>;
  PauseSourceInbox(peer: string, pin: string): Promise<SourceReceipt>;
  ClearSourceInbox(peer: string, pin: string, generation: string): Promise<SourceReceipt>;
  ReadSourceInbox(peer: string, pin: string, generation: string): Promise<SourcePreview>;
  CopySourceInbox(peer: string, pin: string, generation: string, digest: string): Promise<void>;
};

const historyFormatLabel = (f: string) => ({text: 'Text', url: 'Link', html: 'HTML', png: 'PNG'}[f.toLowerCase()] || clean(f));
const clipApi = () => api() as unknown as ClipboardAPI;
const formatNames: Record<OfferFormat, string> = {text: 'Plain text', html: 'HTML source', url: 'HTTP(S) URL'};

type ActiveDraft = {name: string, pin: string, id: string, deliver?: boolean};
type ActiveOffer = OfferReceipt & {peer: string};

function sameSourceItem(v: SourceView | undefined, p: SourcePreview & {peer: string, pin: string}) {
  return !!v?.enabled && v.peer === p.peer && v.fingerprint === p.pin && v.current?.generation === p.generation && v.current.digest === p.digest && v.current.expires === p.expires && Date.parse(p.expires) > Date.now();
}

function ClipboardDeviceSheet({person, activeOffer, onOffer, activeDraft, onDraft, onClose}: {
  person: Person;
  activeOffer?: ActiveOffer;
  onOffer: (o?: ActiveOffer) => void;
  activeDraft?: ActiveDraft;
  onDraft: (d?: ActiveDraft) => void;
  onClose: () => void;
}) {
  const [text, setText] = useState('');
  const [format, setFormat] = useState<OfferFormat>('text');
  const [pulled, setPulled] = useState<ClipPreview>();
  const [pngReview, setPngReview] = useState<PNGReview>();
  const [sourceView, setSourceView] = useState<SourceView>();
  const [sourcePreview, setSourcePreview] = useState<SourcePreview & {peer: string, pin: string}>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const heldReview = useRef('');
  const alive = useRef(true);
  const name = personDisplay(person);
  const thisDraft = activeDraft?.name === person.name && activeDraft.pin === person.fingerprint ? activeDraft : undefined;

  const discardHeld = (key: string) => {
    if (key) void Promise.resolve().then(() => clipApi().DiscardClipboardPNGReview(key)).catch(() => {});
  };

  useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; discardHeld(heldReview.current); heldReview.current = ''; };
  }, []);

  useEffect(() => {
    if (!pngReview) return;
    const t = window.setTimeout(() => {
      if (heldReview.current === pngReview.key) {
        discardHeld(pngReview.key);
        heldReview.current = '';
        setPngReview(undefined);
        setNotice('Image check expired. Nothing was saved');
      }
    }, Math.max(0, Date.parse(pngReview.expires) - Date.now()));
    return () => window.clearTimeout(t);
  }, [pngReview]);

  const loadSource = useCallback(async () => {
    try {
      const view = await clipApi().SourceInboxStatus();
      if (!alive.current) return;
      setSourceView(view);
      setSourcePreview(old => old && sameSourceItem(view, old) ? old : undefined);
    } catch {
      if (alive.current) setSourceView(undefined);
    }
  }, []);

  useEffect(() => { void loadSource(); }, [loadSource]);

  useEffect(() => {
    if (!sourceView?.enabled) return;
    const timer = window.setInterval(() => { void loadSource(); }, 2500);
    return () => window.clearInterval(timer);
  }, [sourceView?.enabled, loadSource]);

  const run = async (fn: () => Promise<void>) => {
    if (busy) return;
    setBusy(true); setError(''); setNotice('');
    try { await fn(); }
    catch { if (alive.current) setError('That didn’t work. Check the connection and try again'); }
    finally { if (alive.current) setBusy(false); }
  };

  const offerText = () => {
    if (!text) return;
    if (!window.confirm(`Offer the composer as ${formatNames[format]} to ${person.name}? This replaces any previous offer on this device.`)) return;
    void run(async () => {
      const r = format === 'text'
        ? await clipApi().OfferClipboard(person.name, person.fingerprint, text)
        : await clipApi().OfferTypedClipboard(person.name, person.fingerprint, format, text);
      onOffer({...r, peer: name});
      setNotice('Offered once to ' + name);
    });
  };

  const offerPNG = () => void run(async () => {
    const r = await clipApi().OfferClipboardPNG(person.name, person.fingerprint);
    if (r) { onOffer({...r, peer: name}); setNotice('PNG offered once to ' + name); }
  });

  const cancelOffer = () => {
    if (!activeOffer) return;
    void run(async () => {
      const ok = await clipApi().CancelClipboardOffer(activeOffer.offer_id);
      onOffer(undefined);
      setNotice(ok ? 'Offer cancelled' : 'Offer is no longer available');
    });
  };

  const pullText = () => {
    setPulled(undefined);
    void run(async () => {
      const p = await clipApi().PullClipboardPreview(person.name, person.fingerprint);
      setPulled(p);
    });
  };

  const savePNG = () => void run(async () => {
    const res = await clipApi().SaveClipboardPNG(person.name, person.fingerprint);
    if (res.saved) { setPulled(undefined); setNotice('Saved offered PNG'); }
    else if (res.preview) { setPulled(res.preview); setNotice('That offer had text instead. Nothing was saved'); }
  });

  const inspectPNG = () => void run(async () => {
    const r = await clipApi().ReviewClipboardPNG(person.name, person.fingerprint);
    if (!alive.current) { discardHeld(r.key); return; }
    heldReview.current = r.key;
    setPngReview(r);
  });

  const saveReviewedPNG = () => {
    if (!pngReview) return;
    void run(async () => {
      const saved = await clipApi().SaveReviewedClipboardPNG(pngReview.key);
      discardHeld(pngReview.key); heldReview.current = ''; setPngReview(undefined);
      setNotice(saved ? 'Saved verified PNG' : 'Save cancelled');
    });
  };

  const discardReviewedPNG = () => {
    if (!pngReview) return;
    discardHeld(pngReview.key); heldReview.current = ''; setPngReview(undefined);
    setNotice('Check discarded. Nothing was saved');
  };

  const changeDraftPolicy = (action: 'enable' | 'pause') => void run(async () => {
    const res = action === 'enable'
      ? await clipApi().EnableDraftClipboardPolicy(person.name, person.fingerprint)
      : await clipApi().PauseDraftClipboardPolicy(person.name, person.fingerprint);
    if (res.state === 'cancelled') { setNotice('No change made'); return; }
    if (action === 'pause' && thisDraft) {
      onDraft(undefined);
      await clipApi().StopDraftClipboardForwarding(thisDraft.id).catch(() => {});
    }
    setNotice(action === 'enable' ? 'Draft sharing policy turned on' : 'Draft sharing policy paused');
  });

  const startDraftOffers = () => {
    if (!window.confirm(`Offer selected text you copy from this draft to ${person.name}?\nSecurity code: ${person.fingerprint}\nOther apps’ clipboards are never monitored.`)) return;
    void run(async () => {
      const id = await clipApi().StartDraftClipboardForwarding(person.name, person.fingerprint);
      onDraft({name: person.name, pin: person.fingerprint, id});
      setNotice('Copy selected text below to offer it once');
    });
  };

  const startDraftDelivery = () => void run(async () => {
    const id = await clipApi().StartDraftClipboardDelivery(person.name, person.fingerprint);
    if (!id) { setNotice('Draft delivery not started'); return; }
    onDraft({name: person.name, pin: person.fingerprint, id, deliver: true});
    setNotice('Copy selected text below to deliver it to their text inbox');
  });

  const stopDraft = () => {
    if (!thisDraft) return;
    void run(async () => {
      await clipApi().StopDraftClipboardForwarding(thisDraft.id);
      onDraft(undefined);
      setNotice('Stopped draft copy sharing');
    });
  };

  const handleCopy = (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    if (!e.nativeEvent.isTrusted || !thisDraft || busy) return;
    const chosen = e.currentTarget.value.slice(e.currentTarget.selectionStart, e.currentTarget.selectionEnd);
    if (!chosen) return;
    const src = thisDraft;
    void run(async () => {
      const res = await clipApi().OfferCopiedDraft(src.id, chosen);
      if (res.state === 'offered' && res.offer_id && res.expires) {
        if (src.deliver && res.auto_delivery === 'received') {
          onOffer(undefined);
          setNotice('Delivered to ' + name);
        } else if (src.deliver && res.auto_delivery === 'not_confirmed') {
          onOffer({peer: name, offer_id: res.offer_id, expires: res.expires});
          setNotice('Delivery not confirmed. Offer is still available');
        } else {
          onOffer({peer: name, offer_id: res.offer_id, expires: res.expires});
          setNotice('Copied draft offered once to ' + name);
        }
      } else if (res.state === 'skipped') {
        setNotice('Kept local under your draft policy');
      }
    });
  };

  const changeSource = (action: 'enable' | 'pause' | 'clear') => {
    const target = action === 'enable'
      ? {name: person.name, pin: person.fingerprint}
      : sourceView?.peer && sourceView.fingerprint ? {name: sourceView.peer, pin: sourceView.fingerprint} : undefined;
    if (!target || (action === 'clear' && !sourceView?.current)) return;
    void run(async () => {
      const res = action === 'enable'
        ? await clipApi().EnableSourceInbox(target.name, target.pin)
        : action === 'pause'
          ? await clipApi().PauseSourceInbox(target.name, target.pin)
          : await clipApi().ClearSourceInbox(target.name, target.pin, sourceView!.current!.generation);
      setSourceView(res.status);
      if (action !== 'enable') setSourcePreview(undefined);
      setNotice(res.state === 'cancelled' ? 'No change made'
        : res.state === 'enabled' ? 'Ready to receive text from ' + name
        : res.state === 'paused' ? 'Text inbox paused'
        : 'Item cleared');
    });
  };

  const revealSource = () => {
    if (!sourceView?.current || !sourceView.peer || !sourceView.fingerprint) return;
    const {peer, fingerprint: pin} = sourceView, item = sourceView.current;
    void run(async () => {
      const p = await clipApi().ReadSourceInbox(peer, pin, item.generation);
      if (p.state === 'received' && p.generation === item.generation && p.digest === item.digest) {
        setSourcePreview({...p, peer, pin});
      }
    });
  };

  const copySource = () => {
    if (!sourcePreview) return;
    void run(async () => {
      await clipApi().CopySourceInbox(sourcePreview.peer, sourcePreview.pin, sourcePreview.generation, sourcePreview.digest);
      setNotice('Copied to your clipboard');
    });
  };

  const sourceForThis = sourceView?.enabled && sourceView.peer === person.name && sourceView.fingerprint === person.fingerprint;
  const visibleSource = sourcePreview && sameSourceItem(sourceView, sourcePreview) ? sourcePreview : undefined;

  return <Sheet title={`Clipboard with ${name}`} onClose={onClose} error={error}>
    {notice && <p role="status" className="settings-muted">{notice}</p>}

    <div className="settings-sheet-group">
      <h3>Share once</h3>
      <textarea aria-label="Text to share" rows={3} value={text} onChange={e => setText(e.target.value)} onCopy={handleCopy} placeholder="Paste text, a link, or a note"/>
      <div className="settings-inline-actions">
        <select aria-label="Format" value={format} onChange={e => setFormat(e.target.value as OfferFormat)}>
          <option value="text">Plain text</option>
          <option value="url">Link</option>
          <option value="html">HTML</option>
        </select>
        <button type="button" disabled={busy} onClick={() => void run(async () => setText(await clipApi().PasteClipboard()))}>Paste</button>
        <span className="space"/>
        <button type="button" className="primary" disabled={busy || !text} onClick={offerText}>Share once</button>
      </div>
      <div className="settings-inline-actions">
        <button type="button" disabled={busy} onClick={offerPNG}>Offer a PNG</button>
        {activeOffer && <button type="button" className="link danger" disabled={busy} onClick={cancelOffer}>Cancel active offer</button>}
      </div>
    </div>

    <div className="settings-sheet-group">
      <h3>Receive from <bdi>{name}</bdi></h3>
      <div className="settings-inline-actions">
        <button type="button" disabled={busy} onClick={pullText}>Pull text</button>
        <button type="button" disabled={busy} onClick={savePNG}>Save PNG</button>
        <button type="button" disabled={busy || !!pngReview} onClick={inspectPNG}>Check PNG first</button>
      </div>
      {pngReview && <div className="settings-callout">
        <small>Verified PNG: {pngReview.width} × {pngReview.height} px · {size(pngReview.size)}</small>
        <div className="settings-inline-actions">
          <button type="button" className="primary" disabled={busy} onClick={saveReviewedPNG}>Save PNG</button>
          <button type="button" className="quiet" disabled={busy} onClick={discardReviewedPNG}>Discard</button>
        </div>
      </div>}
      {pulled && <div className="settings-callout">
        <small>{formatNames[pulled.format]}</small>
        <pre className="settings-pre">{pulled.text}</pre>
        <div className="settings-inline-actions">
          <button type="button" className="primary" disabled={busy} onClick={() => void run(async () => { await clipApi().CopyText(pulled.text); setPulled(undefined); setNotice('Copied to your clipboard'); })}>Copy</button>
          <button type="button" className="quiet" onClick={() => setPulled(undefined)}>Dismiss</button>
        </div>
      </div>}
    </div>

    <div className="settings-sheet-group">
      <h3>Text inbox</h3>
      {sourceForThis ? <>
        <div className="row">
          <span>{sourceView.current ? `Waiting · ${size(sourceView.current.size)}` : 'Waiting for text'}</span>
          <button type="button" className="link" disabled={busy} onClick={() => changeSource('pause')}>Pause</button>
        </div>
        {sourceView.current && <div className="settings-inline-actions">
          <button type="button" disabled={busy} onClick={revealSource}>Show text</button>
          <button type="button" className="link danger" disabled={busy} onClick={() => changeSource('clear')}>Clear</button>
        </div>}
        {visibleSource && <div className="settings-callout">
          <pre className="settings-pre">{visibleSource.text}</pre>
          <div className="settings-inline-actions">
            <button type="button" className="primary" disabled={busy} onClick={copySource}>Copy</button>
            <button type="button" className="quiet" onClick={() => setSourcePreview(undefined)}>Hide</button>
          </div>
        </div>}
      </> : <div className="row">
        <span className="settings-muted">Off for this device</span>
        <button type="button" className="link" disabled={busy} onClick={() => changeSource('enable')}>Turn on</button>
      </div>}
    </div>

    <div className="settings-sheet-group">
      <h3>Draft copy sharing</h3>
      {thisDraft ? <div className="row">
        <span>{thisDraft.deliver ? 'Sending copies to text inbox' : 'Offering copies once'}</span>
        <button type="button" className="link danger" disabled={busy} onClick={stopDraft}>Stop</button>
      </div> : <div className="settings-inline-actions">
        <button type="button" disabled={busy} onClick={() => changeDraftPolicy('enable')}>Allow policy</button>
        <button type="button" disabled={busy} onClick={() => changeDraftPolicy('pause')}>Pause policy</button>
        <button type="button" disabled={busy} onClick={startDraftOffers}>Offer copies</button>
        <button type="button" disabled={busy} onClick={startDraftDelivery}>Deliver copies</button>
      </div>}
    </div>
  </Sheet>;
}

export function ClipboardSection({people}: {people: Person[]}) {
  const [selected, setSelected] = useState<Person>();
  const [activeOffer, setActiveOffer] = useState<ActiveOffer>();
  const [activeDraft, setActiveDraft] = useState<ActiveDraft>();
  const [history, setHistory] = useState<ClipboardHistoryView>();
  const [historyError, setHistoryError] = useState('');
  const [historyNotice, setHistoryNotice] = useState('');
  const [historyBusy, setHistoryBusy] = useState(false);
  const [revealed, setRevealed] = useState<number>();
  const [requests, setRequests] = useState<FileRequest[]>();
  const [requestError, setRequestError] = useState('');
  const [requestNotice, setRequestNotice] = useState('');
  const [requestBusy, setRequestBusy] = useState(false);

  const loadHistory = async () => {
    setHistoryBusy(true); setHistoryError(''); setHistoryNotice(''); setRevealed(undefined);
    try { setHistory(await clipApi().ClipboardHistory()); }
    catch { setHistoryError('Recent items are unavailable'); }
    finally { setHistoryBusy(false); }
  };

  const clearHistory = async () => {
    setHistoryBusy(true); setHistoryError(''); setHistoryNotice(''); setRevealed(undefined);
    try {
      const r = await clipApi().ClearClipboardHistory();
      if (r.cleared) { setHistory(undefined); setHistoryNotice(r.deleted ? 'Cleared recent items' : 'Nothing to clear'); }
    } catch { setHistoryError('Could not confirm clearing. Check again'); }
    finally { setHistoryBusy(false); }
  };

  const removeHistoryEntry = async (key: string) => {
    setHistoryBusy(true); setHistoryError(''); setHistoryNotice(''); setRevealed(undefined);
    try {
      const r = await clipApi().RemoveClipboardHistoryEntry(key);
      if (r.removed) {
        setHistory(old => old && {...old, entries: old.entries.filter(e => e.removal_key !== key)});
        setHistoryNotice('Removed item');
      }
    } catch { setHistoryError('Could not confirm removal. Check again'); }
    finally { setHistoryBusy(false); }
  };

  const loadRequests = async () => {
    setRequestBusy(true); setRequestError(''); setRequestNotice('');
    try { setRequests(await clipApi().ClipboardFileRequests()); }
    catch { setRequestError('Waiting requests are unavailable'); }
    finally { setRequestBusy(false); }
  };

  const approveRequest = async (req: FileRequest) => {
    if (Date.now() >= Date.parse(req.expires)) { setRequestError('That request expired'); return; }
    setRequestBusy(true); setRequestError(''); setRequestNotice('');
    try {
      const res = await clipApi().ApproveClipboardFileRequest(req.id);
      if (res.queued) {
        setRequests(old => old?.filter(r => r.id !== req.id));
        setRequestNotice('Queued to send');
      } else {
        setRequestNotice('No file was sent');
      }
    } catch { setRequestError('Could not confirm queuing'); }
    finally { setRequestBusy(false); }
  };

  const cancelOffer = async () => {
    if (!activeOffer) return;
    try {
      const ok = await clipApi().CancelClipboardOffer(activeOffer.offer_id);
      setActiveOffer(undefined);
      setHistoryNotice(ok ? 'Offer cancelled' : 'Offer is no longer available');
    } catch { setHistoryError('Could not cancel the offer'); }
  };

  return <div className="settings-section-body">
    <div className="settings-block">
      <h2>Share with a device</h2>
      {activeOffer && <div className="row settings-callout-row">
        <span className="cut">Active offer for <bdi>{activeOffer.peer}</bdi><small>Until {new Date(activeOffer.expires).toLocaleTimeString()}</small></span>
        <button type="button" className="link danger" onClick={() => void cancelOffer()}>Cancel</button>
      </div>}
      {people.length === 0 ? <p className="settings-muted settings-empty">Add a device to share your clipboard</p>
        : <div className="rows">
          {people.map(p => {
            const label = personDisplay(p);
            return <div className="row" key={p.fingerprint}>
              <span className="cut">Share my clipboard with <bdi>{label}</bdi></span>
              <button type="button" className="link" onClick={() => setSelected(p)}>Open</button>
            </div>;
          })}
        </div>}
    </div>

    <div className="settings-block">
      <div className="settings-block-head">
        <h2>Recent clipboard items</h2>
        <div className="settings-inline-actions">
          {history?.enabled && history.entries.length > 0 && <button type="button" className="link danger" disabled={historyBusy} onClick={() => void clearHistory()}>Clear all</button>}
          <button type="button" className="link" disabled={historyBusy} onClick={() => void loadHistory()}>{history ? 'Refresh' : 'Load'}</button>
        </div>
      </div>
      {historyError && <p role="alert" className="error">{historyError}</p>}
      {historyNotice && <p role="status" className="settings-muted">{historyNotice}</p>}
      {!history && !historyBusy && <p className="settings-muted">Off by default. Load to view saved items</p>}
      {history && !history.enabled && <p className="settings-muted">Clipboard history is off</p>}
      {history?.enabled && history.entries.length === 0 && <p className="settings-muted">No recent clipboard items</p>}
      {history?.enabled && history.entries.length > 0 && <div className="rows">
        {history.entries.map((entry, i) => <div className="settings-history-item" key={entry.removal_key ?? i}>
          <div className="row">
            <span className="cut"><bdi>{clean(entry.peer || 'Paired device')}</bdi><small>{historyFormatLabel(entry.format)} · {size(entry.size)} · {when(entry.received)}</small></span>
            <div className="settings-inline-actions">
              {entry.preview && entry.format !== 'png' && <button type="button" className="link" onClick={() => setRevealed(revealed === i ? undefined : i)}>{revealed === i ? 'Hide' : 'Show'}</button>}
              {entry.removal_key && <button type="button" className="link danger" disabled={historyBusy} onClick={() => void removeHistoryEntry(entry.removal_key!)}>Remove</button>}
            </div>
          </div>
          {revealed === i && entry.preview && entry.format !== 'png' && <pre className="settings-pre">{entry.preview}</pre>}
        </div>)}
      </div>}
    </div>

    <div className="settings-block">
      <div className="settings-block-head">
        <h2>Waiting requests</h2>
        <button type="button" className="link" disabled={requestBusy} onClick={() => void loadRequests()}>{requests ? 'Refresh' : 'Check'}</button>
      </div>
      {requestError && <p role="alert" className="error">{requestError}</p>}
      {requestNotice && <p role="status" className="settings-muted">{requestNotice}</p>}
      {!requests && !requestBusy && <p className="settings-muted">Requests from other devices to pull a file appear here</p>}
      {requests?.length === 0 && <p className="settings-muted">No waiting requests</p>}
      {requests && requests.length > 0 && <div className="rows">
        {requests.map(req => <div className="row" key={req.id}>
          <span className="settings-icon-row">
            <Icon name="file"/>
            <span className="cut"><bdi>{clean(req.file_ref.name)}</bdi><small><bdi>{clean(req.peer)}</bdi> · {size(req.file_ref.size_bytes)}</small></span>
          </span>
          <button type="button" className="link" disabled={requestBusy} onClick={() => void approveRequest(req)}>Choose file</button>
        </div>)}
      </div>}
    </div>

    {selected && <ClipboardDeviceSheet
      person={selected}
      activeOffer={activeOffer}
      onOffer={setActiveOffer}
      activeDraft={activeDraft}
      onDraft={setActiveDraft}
      onClose={() => setSelected(undefined)}
    />}
  </div>;
}
