package dev.deviceshare.android;

import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.PlanarYUVLuminanceSource;
import com.google.zxing.ReaderException;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;
import java.util.Collections;

/**
 * Decodes one QR frame from the camera's Y plane locally. It has no Android
 * dependency so the same path can be checked on a host JVM.
 */
final class PairQrFrame {
    private static final int MAX_DIMENSION = 2048;

    static String decode(int width, int height, byte[] yPlane, int rowStride, int pixelStride)
            throws ReaderException {
        if (width < 32 || height < 32 || width > MAX_DIMENSION || height > MAX_DIMENSION ||
                pixelStride < 1 || rowStride < width * pixelStride || yPlane == null ||
                yPlane.length < rowStride * (height - 1) + width * pixelStride) {
            throw new IllegalArgumentException();
        }
        byte[] data = new byte[width * height];
        if (pixelStride == 1) {
            for (int y = 0; y < height; y++) {
                System.arraycopy(yPlane, y * rowStride, data, y * width, width);
            }
        } else {
            for (int y = 0; y < height; y++) {
                for (int x = 0; x < width; x++) {
                    data[y * width + x] = yPlane[y * rowStride + x * pixelStride];
                }
            }
        }
        var source = new PlanarYUVLuminanceSource(data, width, height, 0, 0, width, height, false);
        String text;
        try {
            text = PairQrImage.decodeSymbol(source);
        } catch (ReaderException missed) {
            // A code far away or at an angle: look closely at the middle, where it is aimed.
            int side = Math.min(width, height) * 2 / 3;
            var middle = new BinaryBitmap(new HybridBinarizer(source.crop((width - side) / 2, (height - side) / 2, side, side)));
            text = new QRCodeReader().decode(middle, Collections.singletonMap(DecodeHintType.TRY_HARDER, Boolean.TRUE)).getText();
        }
        // Encoded card URIs are ASCII, with percent-escaped UTF-8 in the fields.
        if (text.length() > 1024 || !text.chars().allMatch(ch -> ch >= 0x21 && ch <= 0x7e)) {
            throw new IllegalArgumentException();
        }
        return text;
    }

    private PairQrFrame() {}
}
