package bindings

import (
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Accept only explicit canonical reviewed paired identities, never discovery
// labels or unvalidated aliases. Independent of clipboard feature bindings.
func validReviewedBookPeer(peer, pin string) bool {
	if peer == "" || len(peer) > 100 || strings.TrimSpace(peer) != peer || !utf8.ValidString(peer) || strings.ContainsFunc(peer, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }) || len(pin) != 64 || strings.ToLower(pin) != pin {
		return false
	}
	_, err := hex.DecodeString(pin)
	return err == nil
}
