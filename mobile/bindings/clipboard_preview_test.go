package bindings

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func clipboardPreviewPNG(t *testing.T, dimension int) ([]byte, clipboard.PNGMetadata) {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, dimension, dimension))
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	meta, err := clipboard.DescribePNG(b.Bytes(), clipboard.MaxPNGBytes)
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), meta
}

func TestRichClipboardPreviewRealPeers(t *testing.T) {
	left := Start(t.TempDir(), "127.0.0.1:0", "left")
	defer left.Stop()
	right := Start(t.TempDir(), "127.0.0.1:0", "right")
	defer right.Stop()
	l, r := awaitStatus(t, left), awaitStatus(t, right)
	pair := func(s *Session, p map[string]string, allow bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": p["name"], "address": p["address"], "fingerprint": p["fingerprint"], "permissions": map[string]bool{"clipboard": allow}})
		if _, err := s.Call("POST", "peers", string(body)); err != nil {
			t.Fatal(err)
		}
	}
	pair(left, r, true)
	pair(right, l, false)
	data, meta := clipboardPreviewPNG(t, 2)
	body, _ := json.Marshal(map[string]any{"peer": "right", "target_fingerprint": r["fingerprint"], "png": data})
	if _, err := left.call("POST", "clipboard/offer-png", string(body)); err != nil {
		t.Fatal(err)
	}
	if _, err := right.PullClipboardPreview("left", l["fingerprint"]); err == nil {
		t.Fatal("unchecked receive permission")
	}
	pair(right, l, true)
	if _, err := right.PullClipboardPreview("left", strings.Repeat("0", 64)); err == nil {
		t.Fatal("unchecked peer identity")
	}
	if _, err := right.PullClipboard("left", l["fingerprint"]); err == nil {
		t.Fatal("text-only request accepted PNG")
	}
	got, err := right.PullClipboardPreview("left", l["fingerprint"])
	if err != nil || got == nil || got.Format() != "png" || !bytes.Equal(got.PNG(), data) || got.Digest() != meta.Digest || got.Size() != int64(meta.Size) || got.Width() != int64(meta.Width) || got.Height() != int64(meta.Height) || got.Text() != "" {
		t.Fatal("lost verified PNG", err)
	}
	copy := got.PNG()
	copy[0] ^= 1
	if !bytes.Equal(got.PNG(), data) {
		t.Fatal("PNG accessor exposed mutable backing storage")
	}
	if _, err := right.PullClipboardPreview("left", l["fingerprint"]); err == nil {
		t.Fatal("offer replayed")
	}
	for _, format := range []string{"", "html", "url"} {
		text := "<em>literal 🧪</em>"
		if format == "url" {
			text = "https://example.invalid/a"
		}
		payload, _ := json.Marshal(map[string]any{"peer": "right", "target_fingerprint": r["fingerprint"], "format": format, "text": text})
		if _, err := left.call("POST", "clipboard/offer", string(payload)); err != nil {
			t.Fatal(err)
		}
		p, err := right.PullClipboardPreview("left", l["fingerprint"])
		want := format
		if want == "" {
			want = "text"
		}
		m, _ := clipboard.Describe(format, text)
		if err != nil || p == nil || p.Format() != want || p.Text() != text || len(p.PNG()) != 0 || p.Size() != int64(len(text)) || p.Digest() != m.Digest {
			t.Fatal("lost literal text fallback", format, err)
		}
	}
	for _, s := range []*Session{left, right} {
		if raw, err := s.Call("GET", "inbox", ""); err != nil || strings.TrimSpace(raw) != "[]" {
			t.Fatal("preview unexpectedly wrote to the inbox", err)
		}
	}
}

func fakeClipboardPreviewSession(t *testing.T, handler http.HandlerFunc) *Session {
	t.Helper()
	state := t.TempDir()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	for file, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "synthetic-test-token"} {
		if err := os.WriteFile(filepath.Join(state, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() { <-ctx.Done(); close(done) }()
	return &Session{state: state, ctx: ctx, cancel: cancel, done: done}
}

func TestRichClipboardPreviewDedicatedBound(t *testing.T) {
	data, meta := clipboardPreviewPNG(t, 1360)
	body, err := json.Marshal(struct {
		clipboard.PNGMetadata
		PNG []byte `json:"png"`
	}{meta, data})
	if err != nil || len(body) <= 8<<20 {
		t.Fatal("fixture does not exceed legacy JSON bound", err)
	}
	s := fakeClipboardPreviewSession(t, func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if r.Method != http.MethodPost || r.URL.Path != "/v1/clipboard/pull" || r.Header.Get("Authorization") != "Bearer synthetic-test-token" || json.NewDecoder(r.Body).Decode(&got) != nil || len(got) != 3 || got["peer"] != "fixture" || got["target_fingerprint"] != strings.Repeat("a", 64) || got["accept_png"] != true {
			t.Error("unexpected request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write(body)
	})
	p, err := s.PullClipboardPreview("fixture", strings.Repeat("a", 64))
	if err != nil || p == nil || !bytes.Equal(p.PNG(), data) {
		t.Fatal("scoped rich response cap rejected valid image", err)
	}
	q := fakeClipboardPreviewSession(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	if _, err := q.call("GET", "status", ""); err == nil || err.Error() != "response too large" {
		t.Fatal("ordinary response cap widened", err)
	}
}

func TestRichClipboardPreviewRejectsUnsupportedResponses(t *testing.T) {
	for _, raw := range []string{"\xff", "garbage", "{}", `{"text":"literal","format":"html","size":7,"digest":"wrong"}`, `{"text":"literal","file_ref":null}`, `{"text":"literal","file_request":{"token":"synthetic"}}`, `{"text":"literal","png":"YQ=="}`, `{"format":"png","png":"YQ==","size":1,"width":1,"height":1}`} {
		if p, err := decodeClipboardPreview([]byte(raw)); p != nil || err != errClipboardPreview {
			t.Fatal("malformed or unsupported response escaped validation")
		}
	}
	pin := strings.Repeat("a", 64)
	s := fakeClipboardPreviewSession(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "should never expose synthetic secret", http.StatusBadGateway)
	})
	if p, err := s.PullClipboardPreview("fixture", pin); p != nil || err != errClipboardPreview {
		t.Fatal("daemon error escaped redaction")
	}
}

func TestRichClipboardPreviewStopsInFlight(t *testing.T) {
	started := make(chan struct{})
	s := fakeClipboardPreviewSession(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			t.Error("request not canceled")
		}
	})
	pin := strings.Repeat("a", 64)
	result := make(chan bool, 1)
	go func() {
		p, err := s.PullClipboardPreview("fixture", pin)
		result <- p == nil && err == errClipboardPreview
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not start")
	}
	if p, err := s.PullClipboardPreview("fixture", pin); p != nil || err != errClipboardPreview {
		t.Fatal("duplicate in-flight pull")
	}
	s.Stop()
	select {
	case rejected := <-result:
		if !rejected {
			t.Fatal("stopped session exposed a preview")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not cancel pending pull")
	}
}
