package dev.deviceshare.android;

import java.nio.charset.StandardCharsets;

public final class ClipboardImageIntegrityHostTest {
    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        byte[] payload = "abc".getBytes(StandardCharsets.US_ASCII);
        String digest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
        check(ClipboardImageIntegrity.matches(payload, 3, digest), "exact verified preview");
        check(!ClipboardImageIntegrity.matches(payload, 2, digest), "size mismatch");
        check(!ClipboardImageIntegrity.matches(payload, 3, digest.substring(1)), "bad digest");
        check(!ClipboardImageIntegrity.matches(payload, 3, digest.toUpperCase(java.util.Locale.ROOT)), "noncanonical digest");
        check(!ClipboardImageIntegrity.matches(payload, 3, "𝔯".repeat(32)), "unicode digest");
        payload[1] = 'd';
        check(!ClipboardImageIntegrity.matches(payload, 3, digest), "same-length changed bytes");
        check(!ClipboardImageIntegrity.matches(null, 3, digest), "missing bytes");
        check(!ClipboardImageIntegrity.matches(payload, 3, null), "missing digest");
        check(!ClipboardImageIntegrity.validSize(0) && !ClipboardImageIntegrity.validSize(-1)
                && ClipboardImageIntegrity.validSize(8L << 20)
                && !ClipboardImageIntegrity.validSize((8L << 20) + 1), "hard byte limits");
        System.out.println("Verified Android clipboard document byte guards");
    }
}
