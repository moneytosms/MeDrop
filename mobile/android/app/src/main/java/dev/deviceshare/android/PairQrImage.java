package dev.deviceshare.android;

import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.LuminanceSource;
import com.google.zxing.RGBLuminanceSource;
import com.google.zxing.ReaderException;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;
import java.io.IOException;
import java.io.InputStream;
import java.nio.ByteBuffer;
import java.util.Collections;

final class PairQrImage {
    private static final int MAX_IMAGE_BYTES = 4 * 1024 * 1024;
    private static final int MAX_DIMENSION = 1024;
    private static final byte[] PNG = {(byte) 137, 80, 78, 71, 13, 10, 26, 10};

    static byte[] read(InputStream input) throws IOException {
        // Android API 26 does not guarantee InputStream.readNBytes.
        var output = new java.io.ByteArrayOutputStream();
        byte[] buffer = new byte[8192];
        while (true) {
            int count = input.read(buffer, 0, Math.min(buffer.length, MAX_IMAGE_BYTES + 1 - output.size()));
            if (count < 0) return output.toByteArray();
            if (count == 0) throw new IOException("Image stream stalled");
            if (count > MAX_IMAGE_BYTES - output.size()) throw new IOException("Image too large");
            output.write(buffer, 0, count);
        }
    }

    static int[] dimensions(byte[] bytes) {
        if (bytes.length < 33 || bytes.length > MAX_IMAGE_BYTES) throw new IllegalArgumentException();
        for (int i = 0; i < PNG.length; i++) if (bytes[i] != PNG[i]) throw new IllegalArgumentException();
        ByteBuffer data = ByteBuffer.wrap(bytes);
        if (data.getInt(8) != 13 || data.getInt(12) != 0x49484452) throw new IllegalArgumentException();
        int width = data.getInt(16), height = data.getInt(20);
        if (width < 1 || height < 1 || width > MAX_DIMENSION || height > MAX_DIMENSION)
            throw new IllegalArgumentException();
        return new int[]{width, height};
    }

    static String decode(int width, int height, int[] argb) throws ReaderException {
        if (width < 1 || height < 1 || width > MAX_DIMENSION || height > MAX_DIMENSION || argb.length != width * height)
            throw new IllegalArgumentException();
        var luminance = new RGBLuminanceSource(width, height, argb);
        String text = decodeSymbol(luminance);
        // Encoded card URIs are ASCII, with percent-escaped UTF-8 in the fields.
        if (text.length() > 1024 || !text.chars().allMatch(ch -> ch >= 0x21 && ch <= 0x7e))
            throw new IllegalArgumentException();
        return text;
    }

    // Finder detection can fail on a clean, axis-aligned generated symbol
    // with certain data/mask patterns. Try ZXing's pure-symbol decoder once
    // only after standard detection fails. Both decoders enforce QR format,
    // error correction and the caller's unchanged pairing-text validation.
    static String decodeSymbol(LuminanceSource source) throws ReaderException {
        var bitmap = new BinaryBitmap(new HybridBinarizer(source));
        try {
            return new QRCodeReader().decode(bitmap).getText();
        } catch (ReaderException detectedFailure) {
            try {
                return new QRCodeReader().decode(bitmap,
                        Collections.singletonMap(DecodeHintType.PURE_BARCODE, Boolean.TRUE)).getText();
            } catch (ReaderException pureFailure) {
                throw detectedFailure;
            }
        }
    }

    private PairQrImage() {}
}
