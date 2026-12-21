package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGuardedReceivingFolderStaysWithReviewedIdentity(t *testing.T) {
	sender, recipient := startDaemonPair(t)
	replacement, _ := startDaemonPair(t)
	pairDir := func() string {
		t.Helper()
		dir, err := canonicalTempDirLike(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	defaultDir, firstDir, chosenDir := pairDir(), pairDir(), pairDir()
	config := func() DaemonConfig {
		t.Helper()
		code, raw := callControl(recipient, http.MethodGet, "/v1/config", nil)
		var cfg DaemonConfig
		if code != 200 || json.Unmarshal(raw, &cfg) != nil {
			t.Fatalf("GET config failed: %d", code)
		}
		return cfg
	}
	patch := func(pin, expected, newDir string, want int) {
		t.Helper()
		post(t, recipient, "/v1/config", map[string]any{
			"per_peer": map[string]any{sender.status.Name: map[string]string{
				"expected_peer_fingerprint": pin, "expected_receiving_dir": expected, "receiving_dir": newDir,
			}},
		}, want)
	}
	post(t, recipient, "/v1/config", map[string]any{
		"receiving": map[string]string{"default_dir": defaultDir},
		"per_peer":  map[string]any{"legacy": map[string]string{"receiving_dir": firstDir}},
	}, 200)

	for _, malformed := range []map[string]string{
		{"expected_peer_fingerprint": sender.status.Fingerprint, "receiving_dir": firstDir},
		{"expected_receiving_dir": "", "receiving_dir": firstDir},
		{"expected_peer_fingerprint": "bad", "expected_receiving_dir": "", "receiving_dir": firstDir},
	} {
		post(t, recipient, "/v1/config", map[string]any{"per_peer": map[string]any{sender.status.Name: malformed}}, 400)
	}
	patch(replacement.status.Fingerprint, "", firstDir, 409)
	if _, ok := config().PerPeer[sender.status.Name]; ok {
		t.Fatal("stale identity created a folder override")
	}

	patch(strings.ToUpper(sender.status.Fingerprint), "", firstDir, 200)
	patch(sender.status.Fingerprint, firstDir, chosenDir, 200)
	patch(sender.status.Fingerprint, firstDir, firstDir, 409)
	post(t, recipient, "/v1/config", map[string]any{
		"receiving": map[string]string{"conflict_policy": "rename"},
		"per_peer":  map[string]any{sender.status.Name: map[string]string{"receiving_dir": ""}},
	}, 409)
	cfg := config()
	if cfg.Receiving.ConflictPolicy != "reject" ||
		cfg.PerPeer[sender.status.Name] != (PeerReceiving{ReceivingDir: chosenDir, PeerFingerprint: sender.status.Fingerprint}) {
		t.Fatal("stale or unguarded edit changed a guarded setting")
	}

	sendAndCheck := func(peer *testDaemon, name, dest string) {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		payload := []byte("receiving-folder guard synthetic bytes")
		if err := os.WriteFile(path, payload, 0600); err != nil {
			t.Fatal(err)
		}
		post(t, peer, "/v1/send", map[string]any{"peer": recipient.status.Name,
			"target_fingerprint": recipient.status.Fingerprint, "kind": "file", "paths": []string{path}}, 202)
		end := time.Now().Add(8 * time.Second)
		for time.Now().Before(end) {
			code, raw := callControl(recipient, http.MethodGet, "/v1/inbox", nil)
			var inbox []Item
			if code != 200 || json.Unmarshal(raw, &inbox) != nil {
				t.Fatal("receiver inbox unavailable")
			}
			for _, v := range inbox {
				if v.Name != name {
					continue
				}
				if v.Path != filepath.Join(dest, name) {
					t.Fatalf("file stored outside expected folder: %q", v.Path)
				}
				if data, err := os.ReadFile(v.Path); err != nil || !bytes.Equal(data, payload) {
					t.Fatal("received bytes differ")
				}
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal("file did not arrive")
	}
	sendAndCheck(sender, "guarded.txt", chosenDir)
	post(t, recipient, "/v1/revoke", sender.status, 200)
	if _, ok := config().PerPeer[sender.status.Name]; ok {
		t.Fatal("revoked identity's guarded folder was retained")
	}
	if files := config().PerPeer; files["legacy"].ReceivingDir != firstDir || files["legacy"].PeerFingerprint != "" {
		t.Fatal("legacy override changed")
	}

	post(t, replacement, "/v1/revoke", Peer{Name: recipient.status.Name}, 200)
	post(t, replacement, "/v1/peers", recipient.status, 200)
	post(t, recipient, "/v1/peers", replacement.status, 200)
	patch(sender.status.Fingerprint, "", chosenDir, 409)
	sendAndCheck(replacement, "fallback.txt", defaultDir)
	if _, err := os.Stat(filepath.Join(chosenDir, "fallback.txt")); !os.IsNotExist(err) {
		t.Fatal("replacement identity inherited the prior owner's folder")
	}
	if _, err := os.Stat(filepath.Join(chosenDir, "guarded.txt")); err != nil {
		t.Fatal("revoke removed a previously received file")
	}
}

func TestGuardedReceivingFolderUsesOnlyMatchingCertificate(t *testing.T) {
	pin := strings.Repeat("a", 64)
	d := &daemon{data: db{Config: DaemonConfig{
		Receiving: ReceivingSettings{DefaultDir: "default"},
		PerPeer: map[string]PeerReceiving{"paired": {ReceivingDir: "guarded", PeerFingerprint: pin},
			"legacy": {ReceivingDir: "legacy"}},
	}}}
	if got := d.snapshotReceiveSettings("paired", pin).configuredDir; got != "guarded" {
		t.Fatal("matching certificate didn't get reviewed path")
	}
	if got := d.snapshotReceiveSettings("paired", strings.Repeat("b", 64)).configuredDir; got != "default" {
		t.Fatal("mismatched certificate got a pinned folder")
	}
	if got := d.snapshotReceiveSettings("legacy", pin).configuredDir; got != "legacy" {
		t.Fatal("existing alias-based config changed")
	}
}
