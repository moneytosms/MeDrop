package localsend

import (
	"crypto/subtle"
	"net"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SanitizeAlias cleans an untrusted remote device alias for display.
func SanitizeAlias(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
	if out == "" {
		return "LocalSend Device"
	}
	return truncateUTF8(out, MaxAliasBytes)
}

// SanitizeModel cleans an untrusted deviceModel string.
func SanitizeModel(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
	return truncateUTF8(out, MaxModelBytes)
}

// MapDeviceType maps LocalSend deviceType to MeDrop's phone|tablet|computer kinds.
func MapDeviceType(deviceType, model string) string {
	lowerModel := strings.ToLower(model)
	switch strings.ToLower(strings.TrimSpace(deviceType)) {
	case "mobile":
		if strings.Contains(lowerModel, "ipad") || strings.Contains(lowerModel, "tablet") || strings.Contains(lowerModel, "tab ") {
			return "tablet"
		}
		return "phone"
	default:
		return "computer"
	}
}

// MapOS returns a short sanitized OS hint from a LocalSend deviceModel string.
func MapOS(model string) string {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "iphone"), strings.Contains(m, "ipad"), strings.Contains(m, "ios"):
		return "ios"
	case strings.Contains(m, "android"), strings.Contains(m, "pixel"), strings.Contains(m, "samsung"):
		return "android"
	case strings.Contains(m, "mac"), strings.Contains(m, "darwin"):
		return "darwin"
	case strings.Contains(m, "windows"):
		return "windows"
	case strings.Contains(m, "linux"), strings.Contains(m, "ubuntu"), strings.Contains(m, "fedora"):
		return "linux"
	default:
		return ""
	}
}

// SanitizeFileType cleans a MIME type string.
func SanitizeFileType(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > MaxFileTypeBytes || !utf8.ValidString(s) {
		return "application/octet-stream"
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "application/octet-stream"
		}
	}
	if s == "" {
		return "application/octet-stream"
	}
	return s
}

func isTextFileType(ft string) bool {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(ft)), ";")
	return strings.TrimSpace(base) == "text/plain"
}

// truncateUTF8 cuts s to at most maxBytes on a rune boundary.
func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimRight(s[:n], " .")
}

func isReservedWindowsName(s string) bool {
	b := strings.ToUpper(strings.TrimRight(strings.SplitN(s, ".", 2)[0], " ."))
	for _, reserved := range []string{"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³"} {
		if b == reserved {
			return true
		}
	}
	if b == "CON" || b == "PRN" || b == "AUX" || b == "NUL" {
		return true
	}
	return len(b) == 4 && (strings.HasPrefix(b, "COM") || strings.HasPrefix(b, "LPT")) && b[3] >= '0' && b[3] <= '9'
}

// IsSafeName matches MeDrop core's safeName check.
func IsSafeName(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > MaxFileNameBytes || !utf8.ValidString(s) ||
		strings.ContainsAny(s, "/\\:\x00") || strings.TrimRight(s, " .") != s {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || strings.ContainsRune("<>\"|?*", c) {
			return false
		}
	}
	return !isReservedWindowsName(s)
}

// SanitizeSegment turns a single untrusted filename component into a safe name
// that always satisfies IsSafeName.
func SanitizeSegment(raw string) string {
	if IsSafeName(raw) {
		return raw
	}
	var b strings.Builder
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRuneInString(raw[i:])
		i += size
		switch {
		case r == utf8.RuneError && size == 1, strings.ContainsRune(`/\:<>"|?*`, r):
			b.WriteByte('_')
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.TrimRight(b.String(), " .")
	ext := path.Ext(clean)
	if len(ext) > 100 {
		ext = ""
	}
	stem := strings.TrimRight(clean[:len(clean)-len(ext)], " .")
	out := fitSegment(stem, ext)
	if !IsSafeName(out) {
		out = fitSegment("_"+stem, ext)
	}
	if !IsSafeName(out) {
		out = "file"
	}
	return out
}

func fitSegment(stem, ext string) string {
	room := MaxFileNameBytes - len(ext)
	if room < 1 {
		ext = ""
		room = MaxFileNameBytes
	}
	if len(stem) > room {
		stem = truncateUTF8(stem, room)
	}
	if stem == "" || stem == "." || stem == ".." {
		stem = "untitled"
	}
	return stem + ext
}

// ParseIncomingFileName validates and sanitizes a LocalSend fileName.
// Path traversal (..), absolute paths, backslashes, NUL bytes, drive prefixes,
// and invalid UTF-8 are rejected outright. Valid slash-separated folder paths
// are preserved with every segment sanitized and bounded.
// Overly long single names (e.g. 4 KB) are truncated cleanly while keeping the extension.
func ParseIncomingFileName(raw string) (displayName, relative string, ok bool) {
	if raw == "" || !utf8.ValidString(raw) {
		return "", "", false
	}
	if strings.ContainsRune(raw, 0) || strings.ContainsRune(raw, '\\') {
		return "", "", false
	}
	if strings.HasPrefix(raw, "/") {
		return "", "", false
	}
	// Reject Windows drive letter prefix such as "C:" or "D:/foo".
	if len(raw) >= 2 && raw[1] == ':' && ((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z')) {
		return "", "", false
	}
	parts := strings.Split(raw, "/")
	if len(parts) > MaxPathDepth {
		return "", "", false
	}
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", "", false
		}
		seg := SanitizeSegment(p)
		if !IsSafeName(seg) {
			return "", "", false
		}
		clean = append(clean, seg)
	}
	if len(clean) == 0 {
		return "", "", false
	}
	if len(clean) == 1 {
		return clean[0], "", true
	}
	rel := strings.Join(clean, "/")
	if len(rel) > MaxRelativeBytes {
		// Fall back to a safe flat basename if the combined path is too long.
		return clean[len(clean)-1], "", true
	}
	return clean[len(clean)-1], rel, true
}

// RenameCandidate appends " (n)" before the extension while staying <= MaxFileNameBytes.
func RenameCandidate(base string, n int) string {
	if n <= 0 {
		return base
	}
	ext := path.Ext(base)
	if ext == base || len(ext) > 100 {
		ext = ""
	}
	stem := strings.TrimSuffix(base, ext)
	suffix := " (" + strconv.Itoa(n) + ")"
	room := MaxFileNameBytes - len(suffix) - len(ext)
	if room < 1 {
		ext = ""
		stem = base
		room = MaxFileNameBytes - len(suffix)
		if room < 1 {
			room = 1
		}
	}
	stem = truncateUTF8(stem, room)
	if stem == "" {
		stem = "file"
	}
	return stem + suffix + ext
}

// DeduplicatePath ensures each (name, relative) in a single batch is unique.
func DeduplicatePath(taken map[string]struct{}, name, relative string) (string, string) {
	key := name
	dir := ""
	if relative != "" {
		key = relative
		dir = relative[:len(relative)-len(name)]
	}
	if _, used := taken[key]; !used {
		taken[key] = struct{}{}
		return name, relative
	}
	for n := 1; n <= 9999; n++ {
		cand := RenameCandidate(name, n)
		candKey := dir + cand
		if _, used := taken[candKey]; !used {
			taken[candKey] = struct{}{}
			if relative != "" {
				return cand, candKey
			}
			return cand, ""
		}
	}
	cand := RenameCandidate("file", len(taken)+1)
	candKey := dir + cand
	taken[candKey] = struct{}{}
	if relative != "" {
		return cand, candKey
	}
	return cand, ""
}

// FormatHostPort joins an IP (IPv4 or IPv6, with optional zone) and port.
func FormatHostPort(addr netip.Addr, port int) string {
	return net.JoinHostPort(addr.Unmap().String(), strconv.Itoa(port))
}

// ParseRemoteIP extracts a netip.Addr from http.Request.RemoteAddr.
func ParseRemoteIP(remoteAddr string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// ConstantTimeTokenEqual compares two opaque tokens in constant time.
func ConstantTimeTokenEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// IsValidOpaqueID checks that a session/file/token ID is bounded and free of control chars.
func IsValidOpaqueID(s string, maxLen int) bool {
	if s == "" || len(s) > maxLen || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

// IsAllowedPeerAddr accepts loopback (for local tests) and private/link-local/ULA/Tailscale addresses.
func IsAllowedPeerAddr(addr netip.Addr, allowLoopback bool) bool {
	if !addr.IsValid() {
		return false
	}
	a := addr.Unmap()
	if a.IsLoopback() {
		return allowLoopback
	}
	if a.Is4() {
		if a.IsPrivate() || a.IsLinkLocalUnicast() {
			return true
		}
		tailscale := netip.MustParsePrefix("100.64.0.0/10")
		return tailscale.Contains(a)
	}
	// IPv6: private ULA (fc00::/7) or link-local unicast (fe80::/10)
	return a.IsPrivate() || a.IsLinkLocalUnicast()
}
