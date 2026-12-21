package clipboard

import (
	"strings"
	"testing"
)

func TestDescribeAndVerifyText(t *testing.T) {
	for _, item := range []struct{ kind, text string }{
		{"text", "hello 🌿\n"},
		{"html", "<strong>literal markup</strong>"},
		{"url", "https://example.test/docs?q=%22&o=1"},
	} {
		got, err := Describe(item.kind, item.text)
		if err != nil || got.Size != len(item.text) || len(got.Digest) != 64 || !got.Verify(item.text) {
			t.Fatalf("metadata for %s: %+v, %v", item.kind, got, err)
		}
		if got.Verify(item.text + "!") {
			t.Fatal("changed text unexpectedly verified")
		}
		got.Digest = ""
		if got.Verify(item.text) {
			t.Fatal("missing digest unexpectedly verified")
		}
	}
	if legacy, err := Describe("", "plain"); err != nil || legacy != (Metadata{}) || !legacy.Verify("plain") {
		t.Fatal("legacy text contract changed")
	}
	for _, item := range []struct{ kind, text string }{
		{"text", ""}, {"text", "\x00"}, {"text", string([]byte{0xff})}, {"html", strings.Repeat("a", MaxTextBytes+1)},
		{"image", "opaque"}, {"url", "file:///tmp/report"}, {"url", "//example.test"},
		{"url", "https:relative"}, {"url", "https://user:pass@example.test/"},
		{"url", "https://example.test/\u202E"}, {"url", " https://example.test/"},
		{"url", "https://example.test/" + strings.Repeat("a", maxURLBytes)},
	} {
		if _, err := Describe(item.kind, item.text); err == nil {
			t.Errorf("invalid %s input accepted", item.kind)
		}
	}
	if got, err := Describe("html", strings.Repeat("a", MaxTextBytes)); err != nil || got.Size != MaxTextBytes {
		t.Fatal("exact payload boundary was rejected")
	}
}
