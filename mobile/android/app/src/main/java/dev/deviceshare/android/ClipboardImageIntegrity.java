package dev.deviceshare.android;

import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;

/** Verifies that the bytes opened for export still match the selected preview. */
final class ClipboardImageIntegrity {
    private static final long MAX_BYTES = 8L << 20;
    private static final String HEX = "0123456789abcdef";

    private ClipboardImageIntegrity() {}

    static boolean validSize(long expectedSize) {
        return expectedSize > 0 && expectedSize <= MAX_BYTES;
    }

    static boolean matches(byte[] payload, long expectedSize, String expectedDigest) {
        if (!validSize(expectedSize) || payload == null || payload.length != expectedSize
                || expectedDigest == null || expectedDigest.length() != 64) {
            return false;
        }
        final byte[] digest;
        try {
            digest = MessageDigest.getInstance("SHA-256").digest(payload);
        } catch (NoSuchAlgorithmException e) {
            return false;
        }
        char[] actual = new char[64];
        for (int i = 0; i < digest.length; i++) {
            int value = digest[i] & 255;
            actual[i * 2] = HEX.charAt(value >>> 4);
            actual[i * 2 + 1] = HEX.charAt(value & 15);
        }
        return MessageDigest.isEqual(
                new String(actual).getBytes(java.nio.charset.StandardCharsets.US_ASCII),
                expectedDigest.getBytes(java.nio.charset.StandardCharsets.UTF_8));
    }
}
