package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func makeCancelReq(method, path, body string, cert []byte) *http.Request {
	r := httptest.NewRequest(method, "https://local"+path, strings.NewReader(body))
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
	return r
}

func makeSmallPutReq(jobID, attempt string, content []byte, cert []byte) *http.Request {
	r := httptest.NewRequest(http.MethodPut, "https://local/peer/v1/"+jobID+"-0", bytes.NewReader(content))
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
	r.ContentLength = int64(len(content))
	r.Header.Set("X-File", hex.EncodeToString([]byte("note.txt")))
	r.Header.Set("X-Kind", "file")
	r.Header.Set("X-Total", strconv.Itoa(len(content)))
	r.Header.Set("X-Offset", "0")
	r.Header.Set("X-SHA256", fingerprint(content))
	if attempt != "" {
		r.Header.Set(sendAttemptHeader, attempt)
	}
	return r
}

func TestCancelEndpointScopingAndRetry(t *testing.T) {
	f := newTailFixture(t, false)
	otherCert := []byte("other peer fixture")
	f.to.mu.Lock()
	f.to.data.Peers["other"] = Peer{Name: "other", Fingerprint: fingerprint(otherCert)}
	f.to.mu.Unlock()

	jobID := strings.Repeat("1", 64)
	jobID2 := strings.Repeat("2", 64)
	attemptA := strings.Repeat("a", 64)
	attemptB := strings.Repeat("b", 64)
	payload := []byte("hello cancel")

	// Reject wrong method, query, unknown field, and malformed IDs.
	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{"get", http.MethodGet, peerCancelPath, `{"job":"` + jobID + `","attempt":"` + attemptA + `"}`, 404},
		{"query", http.MethodPost, peerCancelPath + "?x=1", `{"job":"` + jobID + `","attempt":"` + attemptA + `"}`, 404},
		{"unknown field", http.MethodPost, peerCancelPath, `{"job":"` + jobID + `","attempt":"` + attemptA + `","extra":1}`, 400},
		{"bad job", http.MethodPost, peerCancelPath, `{"job":"short","attempt":"` + attemptA + `"}`, 400},
		{"upper attempt", http.MethodPost, peerCancelPath, `{"job":"` + jobID + `","attempt":"` + strings.ToUpper(attemptA) + `"}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			f.to.receiveCancel(w, makeCancelReq(tc.method, tc.path, tc.body, f.cert), fingerprint(f.cert))
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d (%s)", w.Code, tc.want, w.Body.String())
			}
		})
	}

	// Cancel from another paired peer must not affect sender's transfer.
	w := httptest.NewRecorder()
	body := `{"job":"` + jobID + `","attempt":"` + attemptA + `"}`
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, body, otherCert), fingerprint(otherCert))
	if w.Code != http.StatusOK {
		t.Fatalf("other cancel: %d %s", w.Code, w.Body.String())
	}
	f.to.mu.Lock()
	if f.to.isTransferCancelledLocked(fingerprint(f.cert), jobID, attemptA) {
		f.to.mu.Unlock()
		t.Fatal("other peer cancelled sender's transfer")
	}
	f.to.mu.Unlock()

	// Cancel from the same paired peer blocks that exact attempt.
	w = httptest.NewRecorder()
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, body, f.cert), fingerprint(f.cert))
	if w.Code != http.StatusOK {
		t.Fatalf("sender cancel: %d %s", w.Code, w.Body.String())
	}
	put := httptest.NewRecorder()
	f.to.receive(put, makeSmallPutReq(jobID, attemptA, payload, f.cert))
	if put.Code != http.StatusRequestTimeout {
		t.Fatalf("cancelled attempt got %d, want 408", put.Code)
	}
	if len(f.to.data.Inbox) != 0 {
		t.Fatalf("cancelled transfer published %d items", len(f.to.data.Inbox))
	}

	// A retry of the same job uses a fresh attempt and succeeds.
	put = httptest.NewRecorder()
	f.to.receive(put, makeSmallPutReq(jobID, attemptB, payload, f.cert))
	if put.Code != http.StatusCreated {
		t.Fatalf("retried attempt got %d, want 201 (%s)", put.Code, put.Body.String())
	}

	// Older sender without X-Send-Attempt stays compatible.
	put = httptest.NewRecorder()
	f.to.receive(put, makeSmallPutReq(jobID2, "", payload, f.cert))
	if put.Code != http.StatusCreated {
		t.Fatalf("legacy sender got %d, want 201 (%s)", put.Code, put.Body.String())
	}

	// Expired entries no longer block.
	expiredAttempt := strings.Repeat("c", 64)
	f.to.mu.Lock()
	f.to.cancelledAttempts[cancelKey{pin: fingerprint(f.cert), job: jobID2, attempt: expiredAttempt}] = time.Now().Add(-time.Second)
	blocked := f.to.isTransferCancelledLocked(fingerprint(f.cert), jobID2, expiredAttempt)
	f.to.mu.Unlock()
	if blocked {
		t.Fatal("expired cancel entry still blocked transfer")
	}
}

func TestCancelPreventsPublishWithLiveContext(t *testing.T) {
	f := newTailFixture(t, false)
	jobID := strings.Repeat("3", 64)
	attempt := strings.Repeat("4", 64)
	payload := []byte("abcdef")

	pr, pw := io.Pipe()
	req := httptest.NewRequest(http.MethodPut, "https://local/peer/v1/"+jobID+"-0", pr)
	req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: f.cert}}}
	req.ContentLength = int64(len(payload))
	req.Header.Set("X-File", hex.EncodeToString([]byte("live.txt")))
	req.Header.Set("X-Kind", "file")
	req.Header.Set("X-Total", strconv.Itoa(len(payload)))
	req.Header.Set("X-Offset", "0")
	req.Header.Set("X-SHA256", fingerprint(payload))
	req.Header.Set(sendAttemptHeader, attempt)

	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.to.receive(rec, req)
	}()

	// Deliver all bytes except the last one while r.Context() stays live.
	if _, err := pw.Write(payload[:len(payload)-1]); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	body := `{"job":"` + jobID + `","attempt":"` + attempt + `"}`
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, body, f.cert), fingerprint(f.cert))
	if w.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	if _, err := pw.Write(payload[len(payload)-1:]); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	<-done

	if rec.Code == http.StatusOK || rec.Code == http.StatusCreated {
		t.Fatalf("cancelled transfer published with status %d", rec.Code)
	}
	if len(f.to.data.Inbox) != 0 {
		t.Fatalf("expected empty inbox, got %d items", len(f.to.data.Inbox))
	}
}

func TestCancelWithholdsFinalBytes(t *testing.T) {
	t.Run("tail digest", func(t *testing.T) {
		f := newTailFixture(t, false)
		ctx, cancel := context.WithCancel(context.Background())
		f.meddle = func(r *http.Request) *http.Response {
			if r.Method == http.MethodPut {
				// Consume content bytes, then cancel before the 32-byte digest is read.
				_, _ = io.CopyN(io.Discard, r.Body, int64(len(f.content)))
				cancel()
			}
			return nil
		}
		_, err := sendFile(ctx, &http.Client{Transport: f.wire}, Peer{Address: "receiver:1"}, f.job, 0, f.job.Files[0], newTransferProgress(f.job))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want context.Canceled, got %v", err)
		}
		f.wantReceived(t, 0)
	})
	t.Run("pre-hashed", func(t *testing.T) {
		f := newTailFixture(t, false)
		content := []byte("small prehashed body")
		src := filepath.Join(canonicalTempDir(t), "small.bin")
		if err := os.WriteFile(src, content, 0600); err != nil {
			t.Fatal(err)
		}
		f.job.Files = []File{{Path: src, Name: "small.bin", Size: int64(len(content))}}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := sendFile(ctx, &http.Client{Transport: f.wire}, Peer{Address: "receiver:1"}, f.job, 0, f.job.Files[0], newTransferProgress(f.job))
		if err == nil {
			t.Fatal("expected cancelled send to fail")
		}
		f.wantReceived(t, 0)
	})
}

func TestApplySendOutcomeRecordsCompleteAfterCancel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		initial  string
		sendErr  error
		wantStat string
	}{
		{"cancelled but delivered", "cancelled", nil, "complete"},
		{"paused but delivered", "paused", nil, "complete"},
		{"expired but delivered", "expired", nil, "complete"},
		{"cancelled and failed", "cancelled", context.Canceled, "cancelled"},
		{"already complete untouched", "complete", nil, "complete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &daemon{
				dir: t.TempDir(),
				data: db{
					Peers: map[string]Peer{"B": {Name: "B", Fingerprint: "pin-b", Address: "127.0.0.1:1"}},
					Queue: []Job{{
						ID:                "job-1",
						Peer:              "B",
						TargetFingerprint: "pin-b",
						Kind:              "file",
						Status:            tc.initial,
						Error:             "old",
						Files:             []File{{Name: "a.txt", Size: 5}},
					}},
				},
			}
			cleanupFixtureStore(t, d)
			j := d.data.Queue[0]
			p := d.data.Peers["B"]
			outcomes := []FileResult{{Name: "a.txt", Outcome: "published", StoredAs: "a.txt"}}
			d.mu.Lock()
			d.applySendOutcomeLocked(j, p, p.Address, outcomes, tc.sendErr, false)
			got := d.data.Queue[0]
			d.mu.Unlock()
			if got.Status != tc.wantStat {
				t.Fatalf("status got %q, want %q", got.Status, tc.wantStat)
			}
			if tc.wantStat == "complete" && tc.initial != "complete" {
				if got.Error != "" || len(got.Results) != 1 || got.Files[0].Outcome != "published" {
					t.Fatalf("unexpected completed job: %+v", got)
				}
			}
		})
	}
}
