import scan from 'jsqr';

const pngSignature = [137, 80, 78, 71, 13, 10, 26, 10];

export async function readPairingPNG(file: File): Promise<string> {
  if (file.size < 24 || file.size > 4 * 1024 * 1024) throw new Error('Choose a pairing PNG under 4 MiB.');
  const header = new Uint8Array(await file.slice(0, 24).arrayBuffer());
  const view = new DataView(header.buffer);
  if (!pngSignature.every((byte, i) => header[i] === byte)
      || view.getUint32(8) !== 13 || view.getUint32(12) !== 0x49484452) {
    throw new Error('Choose a PNG with a device pairing QR code.');
  }
  const width = view.getUint32(16), height = view.getUint32(20);
  if (!width || !height || width > 1024 || height > 1024) throw new Error('Use a pairing PNG no larger than 1,024 × 1,024 pixels.');
  if (typeof createImageBitmap !== 'function') throw new Error('This desktop WebView cannot read the image. Paste the pairing card text instead.');
  const image = await createImageBitmap(file);
  try {
    if (image.width !== width || image.height !== height) throw new Error('The PNG dimensions do not match its header.');
    const canvas = document.createElement('canvas');
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext('2d', {willReadFrequently: true});
    if (!ctx) throw new Error('Could not read pixels. Paste the pairing card text instead.');
    ctx.drawImage(image, 0, 0);
    const pixels = ctx.getImageData(0, 0, width, height);
    const result = scan(pixels.data, width, height, {inversionAttempts: 'dontInvert'});
    if (!result || new TextEncoder().encode(result.data).length > 1024) throw new Error('No supported pairing QR code found in this PNG.');
    return result.data;
  } finally {
    image.close();
  }
}
