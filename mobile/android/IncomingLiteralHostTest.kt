package dev.deviceshare.android

fun main() {
    val cases = listOf(
        "" to "\"\"",
        "plain" to "\"plain\"",
        "quote\"slash\\" to "\"quote\\\"slash\\\\\"",
        "x\ny" to "\"x\\u000ay\"",
        "x\ry" to "\"x\\u000dy\"",
        "a\u202Eb" to "\"a\\u202eb\"",
        "a\u2028b" to "\"a\\u2028b\"",
        "a\u2029b" to "\"a\\u2029b\"",
        "a" + String(Character.toChars(0xE0001)) + "b" to "\"a\\U000e0001b\"",
        "a" + '\uD800' + "b" to "\"a\\ud800b\"",
        "a" + '\uDC00' + "b" to "\"a\\udc00b\"",
        "a" + String(Character.toChars(0x1F600)) + "b" to "\"a😀b\""
    )
    cases.forEach { (input, expected) ->
        check(incomingLiteral(input) == expected) { "unexpected escaped value" }
        check(reviewedDeviceLiteral(input) == expected) { "shared helper mismatch" }
    }
    println("Incoming review literal checks passed: " + cases.size)
    val meshHints = listOf(
        "100.64.0.1" to true, "100.127.255.254" to true,
        "100.63.255.255" to false, "100.128.0.0" to false,
        "127.0.0.1" to false, "192.168.1.1" to false,
        "fd7a:115c:a1e0::1" to true, "fd7a:115c:a1e1::1" to false,
        "fd00::1" to false, "fe80::1" to false
    )
    meshHints.forEach { (literal, expected) ->
        check(isTailscaleRangeAddress(java.net.InetAddress.getByName(literal)) == expected) {
            "unexpected contextual address classification"
        }
    }
    println("Contextual Tailscale address-range checks passed: " + meshHints.size)
}
