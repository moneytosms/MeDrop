package core

import "testing"

func TestTornManifestIsNotAConflict(t *testing.T) {
	want := "abc:6:642e747874::file"
	for got, torn := range map[string]bool{
		"": true, "abc:6": true, "abc:6:642e747874::fil": true, "\x00\x00\x00": true,
		want: false, "abd:6": false, "abc:7:642e747874::file": false,
	} {
		if tornManifest(got, want) != torn {
			t.Errorf("%q: torn = %v, want %v", got, !torn, torn)
		}
	}
}
