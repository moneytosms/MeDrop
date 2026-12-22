package dev.deviceshare.android

// Keep untrusted peer labels literal, including supplementary format/control
// characters. Shared by reviewed local device-book and multi-send controls.
internal fun reviewedDeviceLiteral(value: String): String = buildString {
    append('"')
    var index = 0
    while (index < value.length) {
        val cp = Character.codePointAt(value, index)
        index += Character.charCount(cp)
        val category = Character.getType(cp)
        when {
            cp == '"'.code || cp == '\\'.code -> { append('\\'); appendCodePoint(cp) }
            Character.isISOControl(cp) || category == Character.FORMAT.toInt() ||
                category == Character.LINE_SEPARATOR.toInt() || category == Character.PARAGRAPH_SEPARATOR.toInt() ||
                category == Character.SURROGATE.toInt() ->
                append(if (cp <= 0xffff) "\\u" + cp.toString(16).padStart(4, '0') else "\\U" + cp.toString(16).padStart(8, '0'))
            else -> appendCodePoint(cp)
        }
    }
    append('"')
}

// Incoming review uses the same codepoint-safe literal as the device book.
internal fun incomingLiteral(value: String): String = reviewedDeviceLiteral(value)
