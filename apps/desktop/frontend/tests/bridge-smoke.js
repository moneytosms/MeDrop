const actions = [];
let transfer;

let sentOffers = 0;
const receiptA = "A".repeat(26), receiptB = "B".repeat(26), receiptC = "C".repeat(26);
window.confirm = () => true;
window.go = { main: { App: {
  Snapshot: async () => ({
    status: { name: 'Test' }, peers: [{ name: 'Right', address: '127.0.0.1:3456', fingerprint: 'b'.repeat(64) }],
    inbox: [{ kind: 'clipboard', path: 'inbox/item', name: 'Received text' }],
    queue: [{ id: 'p1', status: 'paused', name: 'Paused sample' }, ...(transfer ? [transfer] : [])],
  }),
  PeerBook: async () => ({favorites: [], groups: {Home: ['Right']}}),
  SetFavorite: async (...args) => { actions.push(['favorite', ...args]); },
  OfferClipboard: async (...args) => { actions.push(['offer', ...args]); return {offer_id:[receiptA, receiptB, receiptC][sentOffers++], expires: '2027-01-01T00:00:00Z'}; },
  CancelClipboardOffer: async (id) => { actions.push(['cancel-offer', id]); return id === receiptB; },
  PullClipboard: async (...args) => { actions.push(['pull', ...args]); return '<b>offered preview</b>'; },
  PreviewPairCard: async (raw) => {
    const u = new URL(raw);
    const f = u.searchParams;
    if (u.protocol !== 'deviceshare:' || u.hostname !== 'pair' || [...f].length !== 4 ||
      ['v','name','addr','sha256'].some(k=>f.getAll(k).length!==1)) {
      throw Error('Invalid or unsupported pairing card.');
    }
    return {name:f.get('name'),address:f.get('addr'),fingerprint:f.get('sha256')};
  },
  Pair: async (...args) => { actions.push(['pair', ...args]); },
  CanStartDaemon: async () => false,
  QuickShare: async () => true,
  PasteClipboard: async () => 'sample clipboard',
  SendClipboard: async (...args) => { actions.push(['clipboard', ...args]); },
  QueueAction: async (...args) => { actions.push(['queue', ...args]); },
  SaveInbox: async (...args) => { actions.push(['save', ...args]); return true; },
  InboxText: async () => '<b>literal content</b>',
  CopyText: async (text) => { actions.push(['copy', text]); },
} } };

async function waitFor(fn, label) {
  for (let i = 0; i < 170; i++) {
    const value = fn();
    if (value) return value;
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  throw Error('not found: ' + label);
}
const isEnabled = element => element && !element.disabled;
async function click(name) {
  const button = await waitFor(
    () => [...document.querySelectorAll('button')].find(el => el.textContent === name && isEnabled(el)), name,
  );
  button.click();
}

addEventListener('load', async () => {
  try {
    (await waitFor(() => document.querySelector('input[type=radio]'), 'trusted peer')).click();
    await click('Resume');
    await waitFor(() => actions.length === 1, 'queue command');
    await click('Clipboard');
    await click('Use clipboard text');
    await click('Send');
    await waitFor(() => actions.length === 2, 'clipboard command');
    await click('Inbox');
    await click('Save as');
    await waitFor(() => actions.length === 3, 'native-save command');
    await click('Preview text');
    const preview = await waitFor(() => document.querySelector('.inbox-preview'), 'inbox preview');
    if (JSON.stringify(actions) !== JSON.stringify([["queue","p1","resume"],["clipboard","Right","b".repeat(64),"sample clipboard"],["save","inbox/item"]]) ||
        preview.textContent !== '<b>literal content</b>' || preview.querySelector('b')) {
      throw Error('unexpected bridge actions or preview');
    }
    await click('＋ Pair');
    const card = await waitFor(() => document.querySelector('input[placeholder^="deviceshare:"]'), 'pair card');
    const setInput = (input, value) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, value);
      input.dispatchEvent(new Event('input', { bubbles: true }));
    };
    const pin = 'a'.repeat(64);
    setInput(card, `deviceshare://pair?v=1&name=Left&addr=127.0.0.1%3A9876&sha256=${pin}`);
    await click('Preview pairing card');
    await waitFor(() => document.body.innerText.includes('Card preview loaded'), 'text preview');
    const verify = await waitFor(() => [...document.querySelectorAll('form label')].find(x => x.textContent.includes('separate trusted channel'))?.querySelector('input'), 'confirmation');
    const save = [...document.querySelectorAll('form button')].find(x => x.textContent === 'Save trusted device');
    if (!save?.disabled || actions.length !== 3) throw Error('preview granted trust');
    const image = await waitFor(() => {
      const field = document.querySelector('input[type=file][accept*="image/png"]');
      return isEnabled(field) ? field : undefined;
    }, 'ready QR image input');
    const selectFile = (file) => {
      const dt=new DataTransfer();dt.items.add(file);image.files=dt.files;
      image.dispatchEvent(new Event('change',{bubbles:true}));
    };
    const expected = await fetch('/pair-smoke.txt');
    if (expected.ok) {
      const raw=(await expected.text()).trim();
      const fixture=await fetch('/pair-smoke.png');
      if (!fixture.ok) throw Error('missing QR smoke PNG');
      selectFile(new File([await fixture.blob()], 'pair.png',{type:'image/png'}));
      await waitFor(()=>card.value===raw&&!verify.disabled, 'decoded actual QR PNG');
      if (verify.checked || !save.disabled || actions.length!==3) throw Error('QR preview granted trust');
    }
    selectFile(new File([new Uint8Array(24)], 'invalid.png',{type:'image/png'}));
    await waitFor(()=>document.body.innerText.includes('Choose a PNG with a device pairing QR code')&&!verify.disabled, 'invalid PNG rejected');
    setInput(card, `deviceshare://pair?v=1&name=Left&addr=127.0.0.1%3A9876&sha256=${pin}`);
    verify.click();
    await waitFor(() => !save.disabled, 'verified submit enabled');
    setInput(card, card.value + '&v=1');
    await waitFor(() => save.disabled, 'modified preview reset confirmation');
    await click('Preview pairing card');
    await waitFor(() => document.body.innerText.includes('Invalid or unsupported pairing card'), 'duplicate rejected');
    if (!save.disabled || actions.length !== 3) throw Error('invalid card granted trust');
    setInput(card, `deviceshare://pair?v=1&name=Left&addr=127.0.0.1%3A9876&sha256=${pin}`);
    await click('Preview pairing card');
    await waitFor(() => document.body.innerText.includes('Card preview loaded')&&!verify.disabled, 'valid preview');
    verify.click();
    await click('Save trusted device');
    await waitFor(() => actions.length === 4, 'confirmed pair IPC');
    if (JSON.stringify(actions[3]) !== JSON.stringify(['pair', 'Left', '127.0.0.1:9876', pin])) throw Error('incorrect pair details');
    await waitFor(() => !document.querySelector('form') && !document.querySelector('input[type=radio]').checked, 'paired view settled');
    document.querySelector('input[type=radio]').click();
    await click('Add favorite');
    await waitFor(() => actions.length === 5, 'favorite request');
    if (JSON.stringify(actions[4]) !== JSON.stringify(['favorite','Right','b'.repeat(64),true])) throw Error('favorite pin mismatch');
    [...document.querySelectorAll('summary')].find(x=>x.textContent==='One-time clipboard sharing').click();
    await click('Clipboard');
    await click('Use clipboard text');
    await click('Offer composer text');
    await click('Pull offered text');
    const offered = await waitFor(() => [...document.querySelectorAll('.inbox-preview')].find(x=>x.textContent==='<b>offered preview</b>'), 'one-time preview');
    if (offered.querySelector('b') || JSON.stringify(actions.slice(5)) !== JSON.stringify([['offer','Right','b'.repeat(64),'sample clipboard'],['pull','Right','b'.repeat(64)]])) throw Error('incorrect one-time offer or preview');
    await click('Copy offered text');
    await waitFor(() => document.body.innerText.includes('Offered text copied.'), 'explicit copy feedback');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['copy','<b>offered preview</b>'])) throw Error('copy lost exact preview text');
    if ([...document.querySelectorAll('button')].some(x=>x.textContent==='Copy offered text')) throw Error('copied preview retained');
    await click('Offer composer text');
    await waitFor(() => document.body.innerText.includes('Last clipboard offer: Right'), 'named offer receipt');
    await click('Cancel clipboard offer');
    await waitFor(() => document.body.innerText.includes('Clipboard offer for Right cancelled.'), 'successful cancellation');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['cancel-offer', receiptB])) throw Error('replacement did not use exact latest receipt');
    await click('Offer composer text');
    await click('Cancel clipboard offer');
    await waitFor(() => document.body.innerText.includes('It may have expired, been replaced, or already been retrieved.'), 'stale offer');
    if (JSON.stringify(actions.at(-1)) !== JSON.stringify(['cancel-offer', receiptC])) throw Error('stale cancellation target');
    if ([...document.querySelectorAll('button')].some(x=>x.textContent==='Cancel clipboard offer')) throw Error('stale receipt still displayed');
    await click("Queue");
    const row = () => [...document.querySelectorAll('.transfer li')].find(x=>x.textContent.includes('Progress sample'));
    transfer = {id:'sending-1', status:'sending', name:'Progress sample'};
    await waitFor(row, 'old daemon sending row');
    if (row().querySelector('progress')) throw Error('invented progress for old daemon');
    transfer = {...transfer, progress:{phase:'preparing'}};
    await waitFor(()=>row()?.textContent.includes('Preparing transfer'), 'preparing phase');
    transfer = {...transfer, progress:{phase:'streaming', total_bytes:1024, streamed_bytes:512, acknowledged_bytes:128, bytes_per_second:256, eta_seconds:2}};
    await waitFor(()=>row()?.querySelector('progress')?.value===50, 'streaming phase');
    if (!row().textContent.includes('128 B confirmed') || !row().textContent.includes('2 s left to stream')) throw Error('missing distinct receipt count or estimate');
    transfer = {...transfer, progress:{...transfer.progress, streamed_bytes:1200}};
    await waitFor(()=>row()?.textContent.includes('Streaming data')&&!row().querySelector('progress'), 'invalid metric suppressed');
    transfer = {...transfer, progress:{...transfer.progress, phase:'awaiting_receipt', streamed_bytes:1024, acknowledged_bytes:1024}};
    await waitFor(()=>row()?.textContent.includes('Confirming receipt'), 'awaiting durable confirmation');
    if (row().querySelector('progress')?.value!==99 || row().textContent.includes('left to stream')) throw Error('premature progress completion or ETA');
    transfer = {...transfer, status:'complete'};
    await waitFor(()=>row()?.textContent.includes('complete')&&!row().querySelector('progress'), 'completed without stale progress');
    if (!document.querySelector('input[type=radio]').checked) throw Error('progress reset device selection');
    if (document.documentElement.scrollWidth > innerWidth + 1) throw Error('viewport has horizontal overflow');
    if (!document.querySelector('.device-note')?.textContent.includes('Reachability')) throw Error('missing trust/availability distinction');
    document.body.dataset.qa = 'pass';
  } catch (error) {
    document.body.dataset.qa = 'fail:' + error.message;
  }
});
