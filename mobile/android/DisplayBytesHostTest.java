package dev.deviceshare.android;

public final class DisplayBytesHostTest {
    private static void expect(long bytes, String expected) {
        String actual = DisplayBytes.format(bytes);
        if (!actual.equals(expected)) throw new AssertionError(bytes + " rendered as " + actual);
    }

    public static void main(String[] args) {
        expect(-1, "Unknown size");
        expect(0, "0 B");
        expect(1023, "1023 B");
        expect(1024, "1.0 KiB");
        expect(4099, "4.0 KiB");
        expect(1024L * 1024, "1.0 MiB");
        expect(1024L * 1024 * 1024, "1.0 GiB");
        expect(1024L * 1024 * 1024 * 1024, "1.0 TiB");
        expect(Long.MAX_VALUE, "8.0 EiB");
        System.out.println("PASS IEC display units and exact 4099-byte receipt");
    }
}
