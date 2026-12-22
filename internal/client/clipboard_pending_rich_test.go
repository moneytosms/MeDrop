package client

import (
	"bytes"
	"deviceshare/internal/clipboard"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCheckedRichPNGPreflightAndCopiedHandleOneAttempt(t *testing.T) {
	var buf bytes.Buffer
	if e := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	imageBytes := buf.Bytes()
	p, e := clipboard.DescribePNG(imageBytes, clipboard.MaxPNGBytes)
	if e != nil {
		t.Fatal(e)
	}
	meta := clipboard.RichPendingMeta{Metadata: clipboard.Metadata{Format: p.Format, Size: p.Size, Digest: p.Digest}, Width: p.Width, Height: p.Height}
	pin, gen := strings.Repeat("a", 64), strings.Repeat("b", 64)
	var attempts atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/clipboard/pending":
			json.NewEncoder(w).Encode(map[string]string{"state": "pending", "generation": gen})
		case "/v1/clipboard/inspect-pending-rich", "/v1/clipboard/accept-pending-rich":
			var q struct {
				Peer string
				Pin  string `json:"target_fingerprint"`
				clipboard.RichPendingRequest
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Peer != "fixture" || q.Pin != pin || q.Generation != gen {
				t.Error("lost exact selection")
			}
			if r.URL.Path == "/v1/clipboard/inspect-pending-rich" {
				if q.Expected != nil {
					t.Error("unexpected metadata")
				}
				json.NewEncoder(w).Encode(clipboard.RichPendingResponse{State: "pending", Meta: &meta})
			} else {
				attempts.Add(1)
				if q.Expected == nil || *q.Expected != meta {
					t.Error("lost expected meta")
				}
				json.NewEncoder(w).Encode(clipboard.RichPendingResponse{State: "accepted", Meta: &meta, PNG: imageBytes})
			}
		default:
			t.Error("unexpected route")
		}
	}))
	defer h.Close()
	state, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e = os.WriteFile(filepath.Join(state, n), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	o := CheckClipboardPendingPinned(t.Context(), state, "fixture", pin)
	if o == nil {
		t.Fatal("no handle")
	}
	m, ok := o.InspectRich(t.Context())
	if !ok || m != meta {
		t.Fatal("no exact metadata")
	}
	existing := filepath.Join(state, "existing.png")
	if e = os.WriteFile(existing, []byte("preserve"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = o.SaveRichPNG(t.Context(), m, existing); e == nil || attempts.Load() != 0 {
		t.Fatal("existing destination consumed")
	}
	copyHandle := *o
	dest := filepath.Join(state, "new.png")
	if e = o.SaveRichPNG(t.Context(), m, dest); e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(dest)
	if e != nil || !bytes.Equal(got, imageBytes) {
		t.Fatal("wrong PNG bytes")
	}
	if e = copyHandle.SaveRichPNG(t.Context(), m, filepath.Join(state, "never.png")); e == nil || attempts.Load() != 1 || copyHandle.Decline(t.Context()) {
		t.Fatal("copied handle replayed")
	}
}
