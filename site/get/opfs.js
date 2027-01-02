// Writes one file into this page's private storage. Safari only allows the
// fast way of writing from a worker.
'use strict';
let handle, at = 0;

onmessage = async ({data: m}) => {
  try {
    const root = await navigator.storage.getDirectory();
    if (m.op === 'open') {
      handle = await (await root.getFileHandle(m.name, {create: true})).createSyncAccessHandle();
      handle.truncate(0);
    } else if (m.op === 'write') {
      if (handle.write(m.data, {at}) !== m.data.byteLength) throw new Error('full');
      at += m.data.byteLength;
    } else {
      handle.flush();
      handle.close();
      handle = null;
      if (m.op === 'drop') await root.removeEntry(m.name);
    }
    postMessage(true);
  } catch (e) {
    postMessage(false);
  }
};
