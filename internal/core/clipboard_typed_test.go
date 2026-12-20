package core

import (
	"encoding/json"
	"net/http"
	"testing"

	"deviceshare/internal/clipboard"
)

func TestTypedClipboardOfferRealPeersAndLegacyShape(t *testing.T) {
	sender, receiver := startDaemonPair(t)
	offer := func(b []byte, expected int) []byte {
		t.Helper()
		code, body := callControl(sender, http.MethodPost, "/v1/clipboard/offer", b)
		if code != expected {
			t.Fatalf("offer: got status %d, want %d", code, expected)
		}
		return body
	}
	pull := func(expected int) []byte {
		t.Helper()
		code, body := callControl(receiver, http.MethodPost, "/v1/clipboard/pull", []byte(`{"peer":"A"}`))
		if code != expected {
			t.Fatalf("pull: got status %d, want %d (%s)", code, expected, body)
		}
		return body
	}
	for _, item := range []struct{ kind, text string }{
		{"html", "<b>Hello</b> & literal"},
		{"url", "https://example.test/?q=A&n=2"},
		{"text", "hello 🌿\n"},
	} {
		req, err := json.Marshal(map[string]string{"peer": "B", "format": item.kind, "text": item.text})
		if err != nil {
			t.Fatal(err)
		}
		var meta clipboard.Metadata
		if err := json.Unmarshal(offer(req, 200), &meta); err != nil || !meta.Verify(item.text) || meta.Format != item.kind {
			t.Fatalf("missing verified %s receipt metadata", item.kind)
		}
		// Refusing a malformed replacement must leave the valid offer intact.
		offer([]byte(`{"peer":"B","format":"url","text":"file:///tmp/report"}`), 400)
		var got clipboardReply
		if err := json.Unmarshal(pull(200), &got); err != nil || got.Metadata != meta || got.Text != item.text {
			t.Fatalf("%s lost exact bytes or metadata", item.kind)
		}
		pull(404)
	}
	offer([]byte(`{"peer":"B","text":"legacy content"}`), 200)
	var legacy map[string]string
	if err := json.Unmarshal(pull(200), &legacy); err != nil || len(legacy) != 1 || legacy["text"] != "legacy content" {
		t.Fatalf("legacy wire shape changed: %v", err)
	}
}
