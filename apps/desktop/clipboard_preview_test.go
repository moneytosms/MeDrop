package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTypedClipboardOfferAndInertPreview(t *testing.T) {
	pin := strings.Repeat("b", 64)
	payload := "<strong>fixture HTML</strong>"
	digest := sha256.Sum256([]byte(payload))
	meta := typedClipboardMetadata{"html", len(payload), hex.EncodeToString(digest[:])}
	var corrupt atomic.Bool
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var notice map[string]string
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&notice) != nil ||
			notice["peer"] != "lab" || notice["target_fingerprint"] != pin {
			t.Error("clipboard request lost its selected peer or pin")
		}
		switch r.URL.Path {
		case "/v1/clipboard/offer":
			if len(notice) != 4 || notice["format"] != "html" || notice["text"] != payload {
				t.Error("clipboard offer did not contain the exact format and composer text")
			}
			_ = json.NewEncoder(w).Encode(struct {
				typedClipboardMetadata
				OfferID string `json:"offer_id"`
				Expires string `json:"expires"`
			}{meta, strings.Repeat("B", 26), "2027-01-01T00:00:00Z"})
		case "/v1/clipboard/pull":
			if len(notice) != 2 {
				t.Error("preview requested capabilities beyond text")
			}
			reply := meta
			if corrupt.Load() {
				reply.Digest = strings.Repeat("0", 64)
			}
			_ = json.NewEncoder(w).Encode(struct {
				typedClipboardMetadata
				Text string `json:"text"`
			}{reply, payload})
		default:
			t.Error("unexpected clipboard route")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if _, err := a.OfferTypedClipboard("lab", pin, "png", payload); err == nil || calls.Load() != 0 {
		t.Fatal("unsupported format caused a request")
	}
	if receipt, err := a.OfferTypedClipboard("lab", pin, "html", payload); err != nil || !validOfferID(receipt.OfferID) {
		t.Fatalf("typed offer: %v", err)
	}
	if got, err := a.PullClipboardPreview("lab", pin); err != nil || got.Format != "html" || got.Text != payload {
		t.Fatalf("preview did not preserve literal source: %v", err)
	}
	corrupt.Store(true)
	if _, err := a.PullClipboardPreview("lab", pin); err == nil {
		t.Fatal("accepted mismatched format integrity metadata")
	}
	if _, err := a.PullClipboardPreview("lab", "unverified"); err == nil || calls.Load() != 3 {
		t.Fatal("unverified peer caused a request")
	}
}

func TestClipboardPreviewLegacyText(t *testing.T) {
	for _, row := range []struct {
		name, response string
		valid          bool
	}{
		{"legacy", `{"text":"old client text"}`, true},
		{"ambiguous", `{"text":"old client text","digest":"not a legacy payload"}`, false},
		{"unknown", `{"text":"old client text","format":"file-ref"}`, false},
		{"nontext", `{"text":"old client text","file_ref":{"name":"note.txt"}}`, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(row.response))
			}))
			defer server.Close()
			a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
			preview, err := a.PullClipboardPreview("lab", strings.Repeat("b", 64))
			if row.valid && (err != nil || preview.Format != "text" || preview.Text != "old client text") ||
				!row.valid && err == nil {
				t.Fatalf("unexpected preview validation result: %v", err)
			}
		})
	}
}
