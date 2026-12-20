package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run against an explicitly provided daemon built from the same checkout.
// The test creates isolated config and private endpoints and never uses external peers.
func TestLiveDesktopBridge(t *testing.T) {
	daemon := os.Getenv("DEVICE_SHARE_TEST_DAEMON")
	if daemon == "" {
		t.Skip("provide DEVICE_SHARE_TEST_DAEMON to run the two-daemon desktop check")
	}
	start := func(name string) *App {
		t.Helper()
		path := filepath.Join(t.TempDir(), "state")
		reserved, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := reserved.Addr().String()
		reserved.Close()
		cmd := exec.Command(daemon, "--state", path, "--listen", addr, "--name", name)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		a := &App{state: path}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := a.Snapshot(); err == nil {
				return a
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("daemon did not start: %s", name)
		return nil
	}
	left, right := start("left"), start("right")
	type peer struct {
		Name        string
		Address     string
		Fingerprint string
	}
	status := func(a *App) peer {
		t.Helper()
		s, err := a.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		var p peer
		if err := json.Unmarshal(s.Status, &p); err != nil {
			t.Fatal(err)
		}
		if p.Fingerprint == "" || p.Address == "" {
			t.Fatalf("unexpected status: %s", s.Status)
		}
		return p
	}
	candidate := status(right)
	fields := url.Values{"v": {"1"}, "name": {candidate.Name}, "addr": {candidate.Address}, "sha256": {candidate.Fingerprint}}
	raw := "deviceshare://pair?" + fields.Encode()
	preview, err := left.PreviewPairCard(raw)
	if err != nil || preview != (PairCardPreview{candidate.Name, candidate.Address, candidate.Fingerprint}) {
		t.Fatalf("canonical preview: %+v: %v", preview, err)
	}
	if _, err := left.PreviewPairCard(raw + "&v=1"); err == nil {
		t.Fatal("duplicate version was accepted")
	}
	if snapshot, err := left.Snapshot(); err != nil || string(snapshot.Peers) != "[]" {
		t.Fatalf("preview must not trust a device: %s: %v", snapshot.Peers, err)
	}
	for _, pair := range []struct{ a, b *App }{{left, right}, {right, left}} {
		p := status(pair.b)
		if err := pair.a.Pair(p.Name, p.Address, p.Fingerprint); err != nil {
			t.Fatal(err)
		}
	}
	note := "desktop bridge e2e — received exactly"
	livePin := status(right).Fingerprint
	stalePin := strings.Repeat("0", 64)
	before, err := left.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := left.Send("right", stalePin, nil, note); err == nil {
		t.Fatal("stale pin accepted an explicit text send")
	}
	if err := left.SendClipboard("right", stalePin, note); err == nil {
		t.Fatal("stale pin accepted an explicit clipboard send")
	}
	after, err := left.Snapshot()
	if err != nil || string(before.Queue) != string(after.Queue) {
		t.Fatalf("stale sends changed queue: %s -> %s, %v", before.Queue, after.Queue, err)
	}
	clipboard := func(text string) func() (string, error) {
		return func() (string, error) { return text, nil }
	}
	if err := left.forwardClipboard(func() (string, error) { t.Fatal("disabled automation read clipboard"); return "", nil }); err != nil {
		t.Fatal(err)
	}
	if err := left.clip.start("right", strings.Repeat("0", 64), "fixture baseline"); err != nil {
		t.Fatal(err)
	}
	if err := left.forwardClipboard(clipboard("wrong identity")); err == nil {
		t.Fatal("accepted stale fingerprint")
	}
	if err := left.clip.start("right", status(right).Fingerprint, "fixture baseline"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"fixture baseline", "-----BEGIN OPENSSH PRIVATE KEY-----", strings.Repeat("x", 4097), note, note} {
		if err := left.forwardClipboard(clipboard(value)); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		s, err := right.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		var items []struct {
			Path string
			Kind string
		}
		if err := json.Unmarshal(s.Inbox, &items); err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if strings.EqualFold(item.Kind, "clipboard") {
				got, err := right.InboxText(item.Path)
				if err != nil || got != note {
					t.Fatal(fmt.Errorf("inbox copy mismatch: %q: %v", got, err))
				}
				record, err := right.exportRecord(item.Path)
				if err != nil {
					t.Fatal(err)
				}
				saved := filepath.Join(t.TempDir(), "saved.txt")
				if err := right.exportInbox(record, saved); err != nil {
					t.Fatal(err)
				}
				if bytes, err := os.ReadFile(saved); err != nil || string(bytes) != note {
					t.Fatalf("export changed bytes: %v", err)
				}

				s, err := left.Snapshot()
				if err != nil {
					t.Fatal(err)
				}
				var jobs []struct{ ID, Status string }
				if err := json.Unmarshal(s.Queue, &jobs); err != nil {
					t.Fatal(err)
				}
				if len(jobs) != 1 {
					t.Fatalf("unexpected clipboard queue: %s", s.Queue)
				}
				for ; ; time.Sleep(25 * time.Millisecond) {
					if err := left.QueueAction(jobs[0].ID, "discard"); err == nil {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("completed clipboard job could not be discarded")
					}
				}
				if after, err := right.InboxText(item.Path); err != nil || after != note {
					t.Fatalf("discard touched receiver: %q %v", after, err)
				}
				if err := left.Send("right", livePin, nil, note); err != nil {
					t.Fatal(err)
				}
				if err := left.SendClipboard("right", livePin, note); err != nil {
					t.Fatal(err)
				}
				if err := left.Revoke("right", livePin); err != nil {
					t.Fatal(err)
				}
				if err := left.Send("right", livePin, nil, note); err == nil {
					t.Fatal("revoked peer accepted a send")
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	s, _ := left.Snapshot()
	t.Fatalf("message did not arrive; sender queue=%s", s.Queue)
}

func TestLiveExplicitLaunch(t *testing.T) {
	daemon := os.Getenv("DEVICE_SHARE_TEST_DAEMON")
	if daemon == "" {
		t.Skip("provide DEVICE_SHARE_TEST_DAEMON for the real launch check")
	}
	a := &App{state: filepath.Join(t.TempDir(), "state")}
	if a.CanStartDaemon() || a.StartLocalDaemon() == nil {
		t.Fatal("launcher silently found a daemon")
	}
	a.daemon = daemon
	if !a.CanStartDaemon() {
		t.Fatal("explicitly configured daemon is unavailable")
	}
	if err := a.StartLocalDaemon(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.request(context.Background(), "POST", "stop", map[string]string{}, nil) })
	data, err := a.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var status struct{ Address string }
	if err := json.Unmarshal(data.Status, &status); err != nil {
		t.Fatal(err)
	}
	ip, _, err := net.SplitHostPort(status.Address)
	if err != nil || !net.ParseIP(ip).IsLoopback() {
		t.Fatalf("launcher opened a non-loopback address: %q", status.Address)
	}
}
