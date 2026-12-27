package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestQueueLanesRespectPinsOrderAndPayload(t *testing.T) {
	now := time.Now()
	expired := now.Add(-time.Second)
	d := &daemon{jobCancels: map[string]context.CancelFunc{}}
	d.data.Queue = []Job{
		{ID: "active", TargetFingerprint: "pin-A", Status: "paused"},
		{ID: "same-pin", TargetFingerprint: "pin-A", Kind: "text", Status: "queued", Files: []File{{Size: 1}}},
		{ID: "priority-bulk", TargetFingerprint: "pin-B", Kind: "file", Status: "queued", Files: []File{{Size: 1}}},
		{ID: "large-text", TargetFingerprint: "pin-C", Kind: "text", Status: "queued", Files: []File{{Size: smallQueuePayloadLimit + 1}}},
		{ID: "future", TargetFingerprint: "pin-D", Kind: "text", Status: "queued", Next: now.Add(time.Second), Files: []File{{Size: 1}}},
		{ID: "expired", TargetFingerprint: "pin-D", Kind: "text", Status: "queued", Expires: &expired, Files: []File{{Size: 1}}},
		{ID: "small", TargetFingerprint: "pin-D", Kind: "clipboard", Status: "queued", Files: []File{{Size: smallQueuePayloadLimit}}},
	}
	if got := d.nextQueueJobLocked(now, true); got != -1 {
		t.Fatalf("auxiliary lane started without general activity: %d", got)
	}
	d.jobCancels["active"] = func() {}
	if got := d.nextQueueJobLocked(now, false); got != 2 {
		t.Fatalf("general lane lost prioritized eligible order: %d", got)
	}
	if got := d.nextQueueJobLocked(now, true); got != 6 {
		t.Fatalf("small lane accepted blocked pin, size, or deadline: %d", got)
	}
	d.data.Queue[6].Status = "sending"
	d.jobCancels["small"] = func() {}
	if got := d.nextQueueJobLocked(now, true); got != -1 {
		t.Fatalf("already-active job was selected again: %d", got)
	}
	delete(d.jobCancels, "active")
	if got := d.nextQueueJobLocked(now, false); got != 1 {
		t.Fatalf("general lane could not resume first eligible pin: %d", got)
	}
	if smallQueueJob(Job{Kind: "text", Files: []File{{Size: 1}, {Size: 1}}}) ||
		smallQueueJob(Job{Kind: "file", Files: []File{{Size: 1}}}) ||
		smallQueueJob(Job{Kind: "url", Files: []File{{Size: -1}}}) {
		t.Fatal("invalid auxiliary payload admitted")
	}
}

// One real receiving daemon and exact pinned TLS test fixtures exercise the
// actual outgoing workers. Gate the first bulk and small requests rather
// than use a timing-sensitive bandwidth benchmark.
func TestQueueLanesSmallMessageBypassesBlockedBulk(t *testing.T) {
	sender, receiver := startDaemonPair(t)
	stallPeer := func(name, kind string) (Peer, <-chan string, func(), <-chan struct{}) {
		t.Helper()
		cert, err := identity(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		started := make(chan string, 1)
		release, cancelled := make(chan struct{}), make(chan struct{}, 1)
		var unblock sync.Once
		releaseNow := func() { unblock.Do(func() { close(release) }) }
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A small message comes without a HEAD first.
			if r.Header.Get("X-Kind") == kind {
				select {
				case started <- strings.TrimPrefix(r.URL.Path, "/peer/v1/"):
				default:
				}
				select {
				case <-release:
				case <-r.Context().Done():
					select {
					case cancelled <- struct{}{}:
					default:
					}
					return
				}
			}
			switch r.Method {
			case http.MethodHead:
				w.Header().Set("X-Offset", "0")
				w.WriteHeader(http.StatusOK)
			case http.MethodPut:
				body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
				if err != nil || fingerprint(body) != r.Header.Get("X-SHA256") ||
					int64(len(body)) != r.ContentLength {
					http.Error(w, "invalid body", 400)
					return
				}
				w.WriteHeader(http.StatusCreated)
			default:
				http.NotFound(w, r)
			}
		}))
		server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAnyClientCert,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				if err := validCert(raw); err != nil {
					return err
				}
				if fingerprint(raw[0]) != sender.status.Fingerprint {
					return errors.New("unpaired test sender")
				}
				return nil
			}}
		server.StartTLS()
		t.Cleanup(func() {
			releaseNow()
			server.Close()
		})
		peer := Peer{Name: name, Address: strings.TrimPrefix(server.URL, "https://"), Fingerprint: fingerprint(cert.Certificate[0])}
		post(t, sender, "/v1/peers", peer, 200)
		return peer, started, releaseNow, cancelled
	}
	bulkPeer, bulkStarted, _, bulkCancelled := stallPeer("slow-bulk", "file")
	smallPeer, smallStarted, releaseSmall, _ := stallPeer("slow-small", "text")
	source := filepath.Join(t.TempDir(), "bulk.txt")
	mustWriteFile(t, source, strings.Repeat("bulk", 20000))
	queue := func(req map[string]any) Job {
		t.Helper()
		var job Job
		out := post(t, sender, "/v1/send", req, 202)
		if err := json.Unmarshal(out, &job); err != nil || job.ID == "" {
			t.Fatalf("invalid job receipt: %s", out)
		}
		return job
	}
	waitHead := func(started <-chan string, job Job) {
		t.Helper()
		select {
		case got := <-started:
			if got != job.ID+"-0" {
				t.Fatalf("wrong job acquired slot: %s, want %s", got, job.ID)
			}
		case <-time.After(12 * time.Second):
			t.Fatal("expected transfer did not acquire slot")
		}
	}
	bulk := queue(map[string]any{"peer": bulkPeer.Name, "paths": []string{source}})
	waitHead(bulkStarted, bulk)
	samePin := queue(map[string]any{"peer": bulkPeer.Name, "kind": "text", "text": "same pin"})
	largeText := queue(map[string]any{"peer": smallPeer.Name, "kind": "text", "text": strings.Repeat("x", int(smallQueuePayloadLimit)+1)})
	otherBulk := queue(map[string]any{"peer": receiver.status.Name, "paths": []string{source}})
	small := queue(map[string]any{"peer": smallPeer.Name, "kind": "text", "text": "held small"})
	waitHead(smallStarted, small)
	realSmall := queue(map[string]any{"peer": receiver.status.Name, "kind": "text", "text": "bypassed bulk"})

	queueRows := func() map[string]queueEntry {
		t.Helper()
		code, body := callControl(sender, http.MethodGet, "/v1/queue", nil)
		var entries []queueEntry
		if code != 200 || json.Unmarshal(body, &entries) != nil {
			t.Fatalf("queue unavailable: %d %s", code, body)
		}
		result := map[string]queueEntry{}
		for _, entry := range entries {
			result[entry.ID] = entry
		}
		return result
	}
	rows := queueRows()
	var active int
	for _, entry := range rows {
		if entry.Status == "sending" {
			active++
		}
	}
	if active != 2 || rows[bulk.ID].Status != "sending" || rows[small.ID].Status != "sending" ||
		rows[bulk.ID].Progress == nil || rows[bulk.ID].Progress.TotalBytes != int64(len(strings.Repeat("bulk", 20000))) ||
		rows[small.ID].Progress == nil || rows[small.ID].Progress.TotalBytes != int64(len("held small")) {
		t.Fatalf("wrong bounded active progress: %v", rows)
	}
	for _, waiting := range []Job{samePin, largeText, otherBulk, realSmall} {
		if rows[waiting.ID].Status != "queued" || rows[waiting.ID].Progress != nil {
			t.Fatalf("waiting job unexpectedly active: %v", rows[waiting.ID])
		}
	}

	releaseSmall()
	deadline := time.Now().Add(12 * time.Second)
	for {
		rows = queueRows()
		if rows[realSmall.ID].Status == "complete" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("small message did not bypass blocked bulk: %v", rows)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if rows[bulk.ID].Status != "sending" || rows[samePin.ID].Status != "queued" ||
		rows[largeText.ID].Status != "queued" || rows[otherBulk.ID].Status != "queued" {
		t.Fatalf("auxiliary lane ran blocked or bulk work: %v", rows)
	}
	code, body := callControl(receiver, http.MethodGet, "/v1/inbox", nil)
	var inbox []Item
	if code != 200 || json.Unmarshal(body, &inbox) != nil || len(inbox) != 1 {
		t.Fatalf("expected only bypassed message: %d %s", code, body)
	}
	path := inbox[0].Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(receiver.dir, path)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "bypassed bulk" {
		t.Fatalf("wrong received message: %q %v", content, err)
	}
	post(t, sender, "/v1/queue", map[string]string{"id": bulk.ID, "action": "pause"}, 200)
	select {
	case <-bulkCancelled:
	case <-time.After(12 * time.Second):
		t.Fatal("pause did not cancel exact bulk worker")
	}
	rows = queueRows()
	if rows[bulk.ID].Status != "paused" || rows[bulk.ID].Progress != nil {
		t.Fatalf("bulk pause did not remain paused: %v", rows[bulk.ID])
	}
}
