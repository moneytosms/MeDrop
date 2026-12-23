package dev.deviceshare.android;

/** UI representation of the embedded Android engine's native receiving limits. */
public final class AndroidReceiveCapability {
    public static final int MIN_SAFE_RECEIVE_SDK = 30;
    public static final String UNSUPPORTED_VERSION =
        "Incoming file and text transfers require Android 11 or later in this build. Sending still works.";
    public static final String LEGACY_OVERWRITE =
        "Previously saved policy: Overwrite. Replacing existing files is unavailable on Android. " +
        "Choose a supported policy before saving. The saved policy has not been changed automatically.";
    public static final String UNKNOWN_POLICY =
        "The saved conflict policy is not supported here. Choose a supported policy before saving.";

    private AndroidReceiveCapability() {}

    public static boolean supportsNativeReceive(int sdk) {
        return sdk >= MIN_SAFE_RECEIVE_SDK;
    }

    public static boolean canSaveConflictPolicy(String policy) {
        return "reject".equals(policy) || "rename".equals(policy) ||
            "skip".equals(policy) || "compare".equals(policy);
    }

    public static boolean isLegacyReplace(String policy) {
        // The shared engine calls this "replace"; preserve a historical
        // Android "overwrite" value too rather than changing user settings.
        return "replace".equals(policy) || "overwrite".equals(policy);
    }

    public static String readSavedConflictPolicy(String stored) {
        // Keep an explicit stored value visible and unsaved unless the user
        // chooses a supported policy. A missing value means engine default.
        return stored == null || stored.isEmpty() ? "reject" : stored;
    }
}
