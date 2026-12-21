package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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

func TestSaveClipboardPNGExplicitVerifiedAndNoClobber(t *testing.T) {
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 1, 2))); err != nil {
		t.Fatal(err)
	}
	payload := imageBytes.Bytes()
	digest := sha256.Sum256(payload)
	pin := strings.Repeat("b", 64)
	dir := t.TempDir()
	target := filepath.Join(dir, "clipboard.png")
	choose := func() (string, error) { return target, nil }
	var calls, mode atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q struct {
			Peer   string `json:"peer"`
			Pin    string `json:"target_fingerprint"`
			Accept bool   `json:"accept_png"`
		}
		if r.Method != "POST" || r.URL.Path != "/v1/clipboard/pull" ||
			json.NewDecoder(r.Body).Decode(&q) != nil || q.Peer != "lab" || q.Pin != pin || !q.Accept {
			t.Error("PNG pull did not retain the explicit capability and exact pin")
		}
		v := map[string]any{"format": "png", "png": payload, "size": len(payload), "digest": hex.EncodeToString(digest[:]), "width": 1, "height": 2}
		switch mode.Load() {
		case 1:
			v["digest"] = strings.Repeat("0", 64)
		case 2:
			v = map[string]any{"text": "<b>inert fixture</b>"}
		case 3:
			if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
				t.Error(err)
			}
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if got, err := a.saveClipboardPNG(t.Context(), "lab", pin, func() (string, error) { return "", nil }); err != nil || got.Saved || calls.Load() != 0 {
		t.Fatal("explicit cancellation triggered a pull")
	}
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.saveClipboardPNG(t.Context(), "lab", pin, choose); err == nil || calls.Load() != 0 {
		t.Fatal("existing destination triggered a pull")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	mode.Store(1)
	if got, err := a.saveClipboardPNG(t.Context(), "lab", pin, choose); err == nil || got.Saved {
		t.Fatal("digest mismatch was saved")
	}
	mode.Store(2)
	got, err := a.saveClipboardPNG(t.Context(), "lab", pin, choose)
	if err != nil || got.Saved || got.Preview == nil || got.Preview.Format != "text" || got.Preview.Text != "<b>inert fixture</b>" {
		t.Fatalf("text offer did not return only an inert preview: %+v %v", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("invalid or text reply left a file")
	}
	mode.Store(3)
	if got, err := a.saveClipboardPNG(t.Context(), "lab", pin, choose); err == nil || got.Saved {
		t.Fatal("replaced a destination that appeared after selection")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatal("destination was overwritten")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	mode.Store(0)
	if got, err := a.saveClipboardPNG(t.Context(), "lab", pin, choose); err != nil || !got.Saved || got.Preview != nil {
		t.Fatalf("PNG was not saved: %+v %v", got, err)
	}
	if data, err := os.ReadFile(target); err != nil || !bytes.Equal(data, payload) {
		t.Fatal("PNG bytes changed")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(target) {
		t.Fatal("save left staging files")
	}
}
