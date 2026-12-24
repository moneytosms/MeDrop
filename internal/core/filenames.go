package core

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	sendableNameMax = 240
	// A longer extension is treated as part of the name, so the stem keeps room.
	sendableExtMax = 100
)

// sendableName returns name unchanged when a receiver accepts it. Otherwise it
// keeps as much of the name as possible, so one odd file in a folder does not
// block the whole send. The result always satisfies safeName.
func sendableName(name string) string {
	// safeName alone accepts invalid UTF-8, which JSON would silently mangle.
	if safeName(name) && utf8.ValidString(name) {
		return name
	}
	clean := strings.TrimRight(cleanNameRunes(name), " .")
	ext := path.Ext(clean)
	if len(ext) > sendableExtMax {
		ext = ""
	}
	stem := strings.TrimRight(clean[:len(clean)-len(ext)], " .")
	out := fitName(stem, ext)
	if !safeName(out) {
		// Only a reserved Windows device name can still be refused here.
		out = fitName("_"+stem, ext)
	}
	return out
}

// cleanNameRunes replaces separators and reserved characters with "_", drops
// control and invisible format characters, and replaces invalid UTF-8 bytes.
func cleanNameRunes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == utf8.RuneError && size == 1, strings.ContainsRune(`/\:<>"|?*`, r):
			b.WriteByte('_')
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// fitName joins stem and ext within the length limit by cutting only the stem,
// on a rune boundary.
func fitName(stem, ext string) string {
	if room := sendableNameMax - len(ext); len(stem) > room {
		n := room
		for n > 0 && !utf8.RuneStart(stem[n]) {
			n--
		}
		stem = strings.TrimRight(stem[:n], " .")
	}
	if stem == "" {
		stem = "untitled"
	}
	return stem + ext
}
