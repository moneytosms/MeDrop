package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPinnedSnapshotRejectsMismatchAndSendsExactBytes(t *testing.T) {
	sender, recipient := startDaemonPair(t)
	payload := []byte("snapshot contents")
	hash := sha256.Sum256(payload)
	digest := hex.EncodeToString(hash[:])
	send := func(pin, sha, name string, data []byte, want int) Job {
		t.Helper()
		v := url.Values{"peer": {"B"}, "name": {name}, "fingerprint": {pin}, "sha256": {sha}}
		req, e := http.NewRequest(http.MethodPost, "http://"+sender.addr+"/v1/send-snapshot?"+v.Encode(), bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Authorization", "Bearer "+sender.token)
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, e := (&http.Client{Timeout: 8 * time.Second}).Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		raw, e := io.ReadAll(resp.Body)
		if e != nil || resp.StatusCode != want {
			t.Fatalf("snapshot result %d, want %d", resp.StatusCode, want)
		}
		var j Job
		if want == 202 && (json.Unmarshal(raw, &j) != nil || !j.Spooled || j.TargetFingerprint != pin || j.Status != "queued" || len(j.Files) != 1 || j.Files[0].ExpectedSHA256 != sha) {
			t.Fatal("invalid durable snapshot receipt")
		}
		return j
	}
	send(strings.Repeat("0", 64), digest, "sample.txt", payload, 409)
	send(recipient.status.Fingerprint, digest, "sample.txt", []byte("changed contents!"), 400)
	send(recipient.status.Fingerprint, digest, "../bad", payload, 400)
	if code, raw := callControl(sender, http.MethodGet, "/v1/queue", nil); code != 200 || string(bytes.TrimSpace(raw)) != "[]" {
		t.Fatal("invalid snapshot left queued job")
	}
	if entries, e := os.ReadDir(filepath.Join(sender.dir, ".stdin")); e != nil || len(entries) != 0 {
		t.Fatal("invalid snapshot retained bytes")
	}
	send(recipient.status.Fingerprint, digest, "sample.txt", payload, 202)
	empty := sha256.Sum256(nil)
	send(recipient.status.Fingerprint, hex.EncodeToString(empty[:]), "empty.txt", nil, 202)
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		code, raw := callControl(recipient, http.MethodGet, "/v1/inbox", nil)
		var inbox []Item
		if code != 200 || json.Unmarshal(raw, &inbox) != nil || len(inbox) < 2 {
			continue
		}
		if len(inbox) != 2 {
			t.Fatal("unexpected inbox entries")
		}
		for _, item := range inbox {
			want := payload
			if item.Name == "empty.txt" {
				want = nil
			} else if item.Name != "sample.txt" {
				t.Fatal("unexpected snapshot name")
			}
			path := item.Path
			if !filepath.IsAbs(path) {
				path = filepath.Join(recipient.dir, path)
			}
			b, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(b, want) {
				t.Fatal("snapshot delivery bytes changed")
			}
		}
		return
	}
	t.Fatal("snapshot delivery did not complete")
}
