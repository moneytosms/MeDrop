package dev.deviceshare.android;

import com.google.zxing.ReaderException;
import java.awt.image.BufferedImage;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Arrays;
import javax.imageio.ImageIO;

final class PairQrImageHostTest {
    public static void main(String[] args) throws Exception {
        byte[] input = Files.readAllBytes(Path.of(args[0]));
        byte[] png = PairQrImage.read(new ByteArrayInputStream(input));
        int[] dim = PairQrImage.dimensions(png);
        BufferedImage image = ImageIO.read(new ByteArrayInputStream(png));
        int[] pixels = image.getRGB(0, 0, dim[0], dim[1], null, 0, dim[0]);
        String result = PairQrImage.decode(dim[0], dim[1], pixels);
        if (!result.equals(Files.readString(Path.of(args[1])).strip())) throw new AssertionError("Pairing text mismatch");
        reject(IllegalArgumentException.class, () -> PairQrImage.dimensions(Arrays.copyOf(png, 30)));
        byte[] oversized = png.clone();
        ByteBuffer.wrap(oversized).putInt(16, 1025);
        reject(IllegalArgumentException.class, () -> PairQrImage.dimensions(oversized));
        byte[] wrongType = png.clone();
        wrongType[0] = 0;
        reject(IllegalArgumentException.class, () -> PairQrImage.dimensions(wrongType));
        byte[] max = new byte[4 * 1024 * 1024];
        if (PairQrImage.read(new ByteArrayInputStream(max)).length != max.length) throw new AssertionError("Byte limit");
        reject(IOException.class, () -> PairQrImage.read(new ByteArrayInputStream(new byte[max.length + 1])));
        Arrays.fill(pixels, 0xffffffff);
        reject(ReaderException.class, () -> PairQrImage.decode(dim[0], dim[1], pixels));
        reject(IllegalArgumentException.class, () -> PairQrImage.decode(dim[0], dim[1], new int[1]));
        System.out.println("Android QR JVM checks passed (live Go export, limits, malformed input and no-QR)");
    }

    private static void reject(Class<? extends Exception> expected, Checked action) throws Exception {
        try { action.run(); } catch (Exception exception) {
            if (expected.isInstance(exception)) return;
            throw exception;
        }
        throw new AssertionError("Expected " + expected.getSimpleName());
    }

    private interface Checked { void run() throws Exception; }
}
