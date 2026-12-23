package dev.deviceshare.android;

import java.util.Locale;

/** IEC units: the divisor and label always advance together. */
final class DisplayBytes {
    private static final String[] UNITS = { "B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB" };
    private DisplayBytes() {}

    static String format(long bytes) {
        if (bytes < 0) return "Unknown size";
        if (bytes < 1024) return bytes + " B";
        double value = bytes;
        int unit = 0;
        while (value >= 1024 && unit < UNITS.length - 1) {
            value /= 1024;
            unit++;
        }
        return String.format(Locale.US, "%.1f %s", value, UNITS[unit]);
    }
}
