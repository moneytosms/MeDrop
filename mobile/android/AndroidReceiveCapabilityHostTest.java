package dev.deviceshare.android;

/** Pure host checks; Android native behavior is independently exercised. */
public final class AndroidReceiveCapabilityHostTest {
    private static void check(boolean condition, String detail) {
        if (!condition) throw new AssertionError(detail);
    }

    public static void main(String[] args) {
        for (int sdk = 26; sdk <= 29; sdk++) {
            check(!AndroidReceiveCapability.supportsNativeReceive(sdk), "old Android receive capability");
        }
        for (int sdk : new int[] {30, 31, 35, 36}) {
            check(AndroidReceiveCapability.supportsNativeReceive(sdk), "supported Android receive capability");
        }
        for (String policy : new String[] {"reject", "rename", "skip", "compare"}) {
            check(AndroidReceiveCapability.canSaveConflictPolicy(policy), "safe explicit policy");
            check(AndroidReceiveCapability.readSavedConflictPolicy(policy).equals(policy), "preserve safe persisted policy");
        }
        for (String legacy : new String[] {"replace", "overwrite"}) {
            check(AndroidReceiveCapability.isLegacyReplace(legacy), "legacy replacement recognized");
            check(!AndroidReceiveCapability.canSaveConflictPolicy(legacy), "unsupported replacement cannot be saved");
            check(AndroidReceiveCapability.readSavedConflictPolicy(legacy).equals(legacy), "legacy policy not silently changed");
        }
        check(!AndroidReceiveCapability.canSaveConflictPolicy(null), "missing policy must not save");
        check(AndroidReceiveCapability.readSavedConflictPolicy("unknown").equals("unknown"), "unknown saved choice not silently changed");
        check(!AndroidReceiveCapability.canSaveConflictPolicy("unknown"), "unknown cannot save");
        check(AndroidReceiveCapability.readSavedConflictPolicy(null).equals("reject"), "missing read remains safe");
        System.out.println("Android native receiving capability checks passed.");
    }
}
