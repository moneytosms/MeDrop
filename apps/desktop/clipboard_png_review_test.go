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

func TestDesktopPNGReviewSeparateSaveAndDiscard(t *testing.T) {
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()
	sum := sha256.Sum256(data)
	pin := strings.Repeat("a", 64)
	var pulls atomic.Int32
	var revoked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing loopback authorization")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"name": "lab", "fingerprint": pin, "permissions": map[string]bool{"clipboard": !revoked.Load()}}})
		case "POST /v1/clipboard/pull":
			pulls.Add(1)
			var fields map[string]any
			if json.NewDecoder(r.Body).Decode(&fields) != nil || len(fields) != 3 || fields["peer"] != "lab" || fields["target_fingerprint"] != pin || fields["accept_png"] != true {
				t.Error("not exact PNG pull")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"format": "png", "size": len(data), "digest": hex.EncodeToString(sum[:]), "png": data, "width": 2, "height": 3})
		default:
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	path := filepath.Join(t.TempDir(), "review.png")
	review := func() ClipboardPNGReview {
		t.Helper()
		result, err := a.reviewClipboardPNG(t.Context(), "lab", pin)
		if err != nil || result.Key == "" || result.Size != len(data) || result.Width != 2 || result.Height != 3 {
			t.Fatalf("review: %+v %v", result, err)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("review wrote a file")
		}
		return result
	}
	first := review()
	a.DiscardClipboardPNGReview(first.Key)
	if ok, err := a.saveReviewedClipboardPNG(t.Context(), first.Key, func() (string, error) { t.Fatal("discarded review opened a chooser"); return "", nil }); ok || err == nil {
		t.Fatal("discarded review saved")
	}
	second := review()
	if ok, err := a.saveReviewedClipboardPNG(t.Context(), second.Key, func() (string, error) { revoked.Store(true); return path, nil }); ok || err == nil {
		t.Fatal("revoked review saved")
	}
	revoked.Store(false)
	third := review()
	if ok, err := a.saveReviewedClipboardPNG(t.Context(), third.Key, func() (string, error) {
		return path, os.WriteFile(path, []byte("keep"), 0600)
	}); ok || err == nil {
		t.Fatal("overwrite allowed")
	}
	if actual, _ := os.ReadFile(path); string(actual) != "keep" {
		t.Fatal("existing file changed")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	fourth := review()
	if ok, err := a.saveReviewedClipboardPNG(t.Context(), fourth.Key, func() (string, error) { return path, nil }); !ok || err != nil {
		t.Fatalf("save: %v %v", ok, err)
	}
	if actual, _ := os.ReadFile(path); !bytes.Equal(actual, data) || pulls.Load() != 4 {
		t.Fatal("wrong bytes or save pulled again")
	}
}
