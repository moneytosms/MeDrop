package core

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

func TestClipboardHistoryExplicitReceiverOnly(t *testing.T) {
	a, b := startDaemonPair(t)
	policy := func(d *testDaemon, enabled bool) {
		post(t, d, "/v1/config", map[string]any{"clipboard": map[string]any{"history_enabled": enabled, "max_payload_bytes": 128, "history_limit": 2}}, 200)
	}
	get := func(d *testDaemon) clipboardHistoryList {
		t.Helper()
		code, raw := callControl(d, http.MethodGet, clipboardHistoryPath, nil)
		var v clipboardHistoryList
		if code != 200 || json.Unmarshal(raw, &v) != nil || v.Entries == nil {
			t.Fatalf("invalid history response: %d", code)
		}
		return v
	}
	offer := func(format, text string) {
		post(t, a, "/v1/clipboard/offer", map[string]any{"peer": "B", "format": format, "text": text}, 200)
	}
	pull := func(status int, png bool) {
		post(t, b, "/v1/clipboard/pull", map[string]any{"peer": "A", "accept_png": png}, status)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		if code, _ := callControl(&testDaemon{addr: b.addr}, method, clipboardHistoryPath, nil); code != 403 {
			t.Fatal("unauthenticated history accepted")
		}
	}
	offer("", "disabled sample")
	pull(200, false)
	if v := get(b); v.Enabled || len(v.Entries) != 0 {
		t.Fatal("history enabled by default")
	}
	policy(a, true)
	policy(b, true)
	offer("", "meeting notes")
	if len(get(a).Entries) != 0 || len(get(b).Entries) != 0 {
		t.Fatal("pending offer persisted")
	}
	pull(200, false)
	pull(404, false)
	offer("text", "meeting notes")
	pull(200, false)
	offer("text", "password: sample-only")
	pull(200, false)
	offer("url", "https://example.invalid/?ticket=sample-only")
	pull(200, false)
	offer("text", strings.Repeat("a", 129))
	pull(200, false)
	if v := get(b); !v.Enabled || len(v.Entries) != 1 || v.Entries[0].Preview != "meeting notes" || v.Entries[0].Peer != "A" {
		t.Fatal("bad history or failed exclusions")
	}
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1, 2))); err != nil {
		t.Fatal(err)
	}
	post(t, a, "/v1/clipboard/offer-png", map[string]any{"peer": "B", "target_fingerprint": b.status.Fingerprint, "png": img.Bytes()}, 200)
	pull(404, false)
	pull(200, true)
	v := get(b)
	if len(v.Entries) != 2 || v.Entries[0].Format != "png" || v.Entries[0].Size != img.Len() || v.Entries[0].Preview != "" {
		t.Fatal("incorrect PNG receipt")
	}
	target := clipboardHistoryPath + "/" + v.Entries[0].ID
	if code, _ := callControl(b, http.MethodDelete, target, nil); code != 200 {
		t.Fatalf("deletion failed: %d", code)
	}
	if code, _ := callControl(b, http.MethodDelete, target, nil); code != 404 {
		t.Fatalf("stale deletion: %d", code)
	}
	if code, _ := callControl(b, http.MethodDelete, clipboardHistoryPath, nil); code != 200 || len(get(b).Entries) != 0 {
		t.Fatal("clear failed")
	}
	offer("text", "purge on opt out")
	pull(200, false)
	policy(b, false)
	policy(b, true)
	if len(get(b).Entries) != 0 || len(get(a).Entries) != 0 {
		t.Fatal("history survived opt out or appeared on sender")
	}
}

func TestClipboardHistoryPersistenceAndBounds(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()
	cfg := ClipboardSettings{HistoryEnabled: true, MaxPayloadBytes: 32, HistoryLimit: 2, HistoryTTLSeconds: 60}
	now := time.Now().UTC().Truncate(time.Second)
	add := func(at time.Time, value string) error {
		meta, _ := clipboard.Describe("text", value)
		record := clipboardHistoryInsert{entry: clipboardHistoryEntry{ID: rand.Text(), Format: "text", Size: len(value), Digest: meta.Digest, Peer: "fixture", Received: at, Preview: value}, payload: []byte(value)}
		return s.insertClipboardHistory(ctx, cfg, at, record)
	}
	for i, value := range []string{"first", "second", "second", "third"} {
		if err := add(now.Add(time.Duration(i)*time.Second), value); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.listClipboardHistory(ctx, cfg, now.Add(4*time.Second))
	if err != nil || len(rows) != 2 || rows[0].Preview != "third" || rows[1].Preview != "second" || !rows[1].Received.Equal(now.Add(time.Second)) {
		t.Fatal("persistence or dedupe failed")
	}
	rows, err = s.listClipboardHistory(ctx, cfg, now.Add(61*time.Second))
	if err != nil || len(rows) != 1 || rows[0].Preview != "third" {
		t.Fatal("TTL failed")
	}
	cfg.MaxPayloadBytes = 4
	rows, err = s.listClipboardHistory(ctx, cfg, now.Add(62*time.Second))
	if err != nil || len(rows) != 0 {
		t.Fatal("payload bound not applied")
	}
	cfg.MaxPayloadBytes = 32
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := add(now.Add(65*time.Second), string(rune('a'+i))+" fixture"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	rows, err = s.listClipboardHistory(ctx, cfg, now.Add(66*time.Second))
	if err != nil || len(rows) != 2 {
		t.Fatal("concurrency or count failed")
	}
}

func TestClipboardHistoryFiltersAndPreview(t *testing.T) {
	for _, c := range []struct{ format, text string }{{"text", "password: sample"}, {"html", "<b>api&#95;key=sample</b>"}, {"text", "401270"}, {"text", "Authorization: Bearer sample"}, {"url", "https://example.invalid/#auth"}} {
		if !clipboardHistorySensitive(c.format, c.text) {
			t.Error("sensitive sample retained")
		}
	}
	if clipboardHistorySensitive("text", "notes for Wednesday") {
		t.Fatal("blocked ordinary sample")
	}
	p := clipboardHistoryPreview("\u001b\u202e" + strings.Repeat("界", 200))
	if utf8.RuneCountInString(p) != clipboardHistoryPreviewLen || !strings.HasPrefix(p, "  ") {
		t.Fatal("unsafe or unbounded preview")
	}
}
