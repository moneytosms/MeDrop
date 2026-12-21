package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestPairedClipboardAcceptBrokerIsExactAndDoesNotWriteHistory(t *testing.T) {
	a, b := startDaemonPair(t)
	post(t, a, "/v1/config", map[string]any{"clipboard": map[string]bool{"history_enabled": true}}, 200)
	hc, before := callControl(a, http.MethodGet, "/v1/clipboard/history", nil)
	if hc != 200 {
		t.Fatal("local history unavailable")
	}
	offer := func(text, format string) {
		post(t, b, "/v1/clipboard/offer", map[string]string{"peer": "A", "text": text, "format": format}, 200)
	}
	lookup := func() clipboardPendingReply {
		t.Helper()
		c, raw := callControl(a, http.MethodPost, localClipboardPendingPath, []byte(fmt.Sprintf(`{"peer":"B","target_fingerprint":%q}`, b.status.Fingerprint)))
		var o clipboardPendingReply
		if c != 200 || json.Unmarshal(raw, &o) != nil {
			t.Fatal("invalid pending response")
		}
		return o
	}
	accept := func(g string) []byte {
		t.Helper()
		c, raw := callControl(a, http.MethodPost, localClipboardAcceptPendingPath, []byte(fmt.Sprintf(`{"peer":"B","target_fingerprint":%q,"generation":%q}`, b.status.Fingerprint, g)))
		if c != 200 {
			t.Fatalf("invalid accepted status %d", c)
		}
		return raw
	}
	offer("legacy fixture", "")
	legacy := lookup()
	accepted, ok := decodeLocalClipboardAcceptReply(accept(legacy.Generation), clipboardLimit)
	if legacy.State != "pending" || !ok || accepted.Text != "legacy fixture" || accepted.Format != "text" {
		t.Fatal("legacy offer not canonical literal text")
	}
	offer("old fixture", "text")
	old := lookup()
	offer("<b>literal</b>", "html")
	current := lookup()
	if old.Generation == current.Generation || strings.TrimSpace(string(accept(old.Generation))) != `{"state":"unknown"}` || lookup() != current {
		t.Fatal("stale accept did not preserve replacement")
	}
	accepted, ok = decodeLocalClipboardAcceptReply(accept(current.Generation), clipboardLimit)
	if !ok || accepted.Text != "<b>literal</b>" || accepted.Format != "html" {
		t.Fatal("exact replacement was not returned as literal data")
	}
	if strings.TrimSpace(string(accept(current.Generation))) != `{"state":"unknown"}` || lookup().State != "unknown" {
		t.Fatal("accepted offer was not one-shot")
	}
	hc, after := callControl(a, http.MethodGet, "/v1/clipboard/history", nil)
	if hc != 200 || string(before) != string(after) {
		t.Fatal("accept path wrote clipboard history")
	}
}
