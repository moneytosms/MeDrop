package bindings

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func TestAndroidTypedClipboardOfferAndPreview(t *testing.T) {
	left := Start(t.TempDir(), "127.0.0.1:0", "android")
	defer left.Stop()
	right := Start(t.TempDir(), "127.0.0.1:0", "desktop")
	defer right.Stop()
	l, r := awaitStatus(t, left), awaitStatus(t, right)
	pair := func(s *Session, p map[string]string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"name": p["name"], "address": p["address"], "fingerprint": p["fingerprint"], "permissions": map[string]bool{"clipboard": true}})
		if _, e := s.Call("POST", "peers", string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	pair(left, r)
	pair(right, l)
	for _, tc := range []struct{ format, text string }{
		{"text", "literal text\nسلام"},
		{"html", "<script>alert('not executed')</script>"},
		{"url", "https://example.invalid/path?q=hello"},
	} {
		meta, e := clipboard.Describe(tc.format, tc.text)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := InspectClipboardText(tc.format, tc.text)
		var inspected clipboard.Metadata
		if e != nil || json.Unmarshal([]byte(raw), &inspected) != nil || inspected != meta {
			t.Fatal("inspect metadata mismatch", e)
		}
		raw, e = left.OfferClipboardText("desktop", r["fingerprint"], tc.format, tc.text)
		receipt, ok := decodeClipboardTextReceipt([]byte(raw), meta, time.Now())
		if e != nil || !ok || receipt.OfferID == "" {
			t.Fatal("typed offer failed", e)
		}
		preview, e := right.PullClipboardPreview("android", l["fingerprint"])
		if e != nil || preview.Format() != tc.format || preview.Text() != tc.text || preview.Digest() != meta.Digest || preview.Size() != int64(meta.Size) {
			t.Fatalf("bad exact typed preview %s %v", tc.format, e)
		}
		if _, e = right.PullClipboardPreview("android", l["fingerprint"]); e == nil {
			t.Fatal("one-time offer was replayed")
		}
	}
	for _, u := range []string{"javascript:alert(1)", "data:text/html,hello", "file:///tmp/a", "https://user:pass@example.invalid/x", "https://example.invalid/a b"} {
		if _, e := InspectClipboardText("url", u); e == nil {
			t.Fatalf("invalid URL accepted: %q", u)
		}
		if _, e := left.OfferClipboardText("desktop", r["fingerprint"], "url", u); e == nil {
			t.Fatal("invalid URL offered")
		}
	}
	if _, e := left.OfferClipboardText("desktop", strings.Repeat("a", 64), "text", "wrong pin"); e == nil {
		t.Fatal("mismatched pin accepted")
	}
	if _, e := InspectClipboardText("text", strings.Repeat("a", clipboard.MaxTextBytes+1)); e == nil {
		t.Fatal("oversized text accepted")
	}
	if _, e := left.OfferClipboardText("desktop", r["fingerprint"], "html", "<b>legacy client literal</b>"); e != nil {
		t.Fatal(e)
	}
	if got, e := right.PullClipboard("android", l["fingerprint"]); e != nil || got != "<b>legacy client literal</b>" {
		t.Fatal("legacy method failed to validate typed text", e)
	}
}

func TestClipboardTextReceiptRejectsUnconfirmedMetadata(t *testing.T) {
	meta, _ := clipboard.Describe("html", "<b>literal</b>")
	now := time.Now()
	r := clipboardTextReceipt{OfferID: strings.Repeat("A", 26), Expires: now.Add(time.Second), Metadata: meta}
	raw, _ := json.Marshal(r)
	if _, ok := decodeClipboardTextReceipt(raw, meta, now); !ok {
		t.Fatal("valid receipt rejected")
	}
	for _, modified := range []string{
		strings.Replace(string(raw), meta.Digest, strings.Repeat("a", 64), 1),
		strings.Replace(string(raw), r.OfferID, "short", 1),
		strings.TrimSuffix(string(raw), "}") + `,"unexpected":true}`,
		strings.TrimSuffix(string(raw), "}") + `,"format":"html"}`,
		string(raw) + "{}",
	} {
		if _, ok := decodeClipboardTextReceipt([]byte(modified), meta, now); ok {
			t.Fatal("unconfirmed receipt accepted")
		}
	}
	r.Expires = now.Add(2 * time.Minute)
	raw, _ = json.Marshal(r)
	if _, ok := decodeClipboardTextReceipt(raw, meta, now); ok {
		t.Fatal("unexpected TTL accepted")
	}
}
