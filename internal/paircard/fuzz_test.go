package paircard

import (
	"net"
	"strings"
	"testing"
)

func FuzzCardCanonicalRoundTrip(f *testing.F) {
	f.Add("")
	f.Add("deviceshare://pair?v=1&name=a&addr=host%3a9&sha256=" + strings.Repeat("ab", 32))
	f.Add("deviceshare://pair?v=1&name=k%20p&addr=%5B%3A%3A1%5D%3A80&sha256=" + strings.Repeat("AB", 32))
	f.Add("deviceshare://pair?v=1&v=2&name=duplicate")
	f.Add(strings.Repeat("x", MaxCard+1))
	f.Fuzz(func(t *testing.T, s string) {
		card, err := Parse(s)
		if err != nil {
			return
		}
		if len(s) > MaxCard || len(card.Fingerprint) != 64 || strings.ToLower(card.Fingerprint) != card.Fingerprint {
			t.Fatal("successful parse violated bounds or canonical fingerprint")
		}
		if _, _, err := net.SplitHostPort(card.Address); err != nil {
			t.Fatal("returned address is unusable")
		}
		encoded, err := Encode(card)
		if err != nil {
			t.Fatal(err)
		}
		after, err := Parse(encoded)
		if err != nil || after != card {
			t.Fatalf("round trip mismatch: %v", err)
		}
	})
}
