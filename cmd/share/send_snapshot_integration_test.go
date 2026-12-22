package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"deviceshare/internal/client"
	"deviceshare/internal/core"
)

func TestSnapshotOfflineRestart(t *testing.T) {
	type instance struct {
		state   string
		peer    core.Peer
		cancel  context.CancelFunc
		done    chan error
		stopped bool
	}
	stop := func(i *instance) {
		t.Helper()
		if i.stopped {
			return
		}
		i.stopped = true
		i.cancel()
		select {
		case e := <-i.done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(10 * time.Second):
			t.Error("daemon stop timeout")
		}
	}
	start := func(state, name, addr string) *instance {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		i := &instance{state: state, cancel: cancel, done: make(chan error, 1)}
		go func() { i.done <- core.Run(ctx, state, addr, name) }()
		t.Cleanup(func() { stop(i) })
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			raw, e := client.Call(ctx, state, "GET", "status", nil)
			if e == nil && json.Unmarshal(raw, &i.peer) == nil && i.peer.Address != "" {
				return i
			}
		}
		t.Fatal("daemon unavailable")
		return nil
	}
	a, b := start(t.TempDir(), "A", "127.0.0.1:0"), start(t.TempDir(), "B", "127.0.0.1:0")
	ap, bp := a.peer, b.peer
	pair := func(i *instance, p core.Peer) {
		t.Helper()
		if _, e := client.Call(t.Context(), i.state, "POST", "peers", p); e != nil {
			t.Fatal(e)
		}
	}
	pair(a, bp)
	pair(b, ap)
	stop(b)
	content := []byte("immutable queued snapshot")
	path := filepath.Join(t.TempDir(), "snapshot.txt")
	if e := os.WriteFile(path, content, 0600); e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	if e := sendSnapshot(t.Context(), a.state, []string{"--fingerprint", bp.Fingerprint, "B", path}, &out); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	stop(a)
	a2 := start(a.state, "A", ap.Address)
	if a2.peer.Fingerprint != ap.Fingerprint {
		t.Fatal("sender identity changed")
	}
	b2 := start(b.state, "B", bp.Address)
	if b2.peer.Fingerprint != bp.Fingerprint {
		t.Fatal("recipient identity changed")
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		raw, e := client.Call(t.Context(), b2.state, "GET", "inbox", nil)
		var rows []core.Item
		if e != nil || json.Unmarshal(raw, &rows) != nil || len(rows) == 0 {
			continue
		}
		if len(rows) != 1 || rows[0].Name != "snapshot.txt" {
			t.Fatal("wrong receipt")
		}
		p := rows[0].Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(b2.state, p)
		}
		got, e := os.ReadFile(p)
		if e != nil || !bytes.Equal(got, content) {
			t.Fatal("snapshot lost after original deletion/restart")
		}
		return
	}
	t.Fatal("offline snapshot was not delivered after restart")
}
