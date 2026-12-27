package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

func makePutWithFiles(jobID string, index, totalFiles int, attempt string, content []byte, cert []byte) *http.Request {
	r := httptest.NewRequest(http.MethodPut, "https://local/peer/v1/"+jobID+"-"+strconv.Itoa(index), bytes.NewReader(content))
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
	r.ContentLength = int64(len(content))
	r.Header.Set("X-File", hex.EncodeToString([]byte(fmt.Sprintf("file-%d.txt", index))))
	r.Header.Set("X-Kind", "file")
	r.Header.Set("X-Total", strconv.Itoa(len(content)))
	r.Header.Set("X-Offset", "0")
	r.Header.Set("X-SHA256", fingerprint(content))
	if totalFiles > 0 {
		r.Header.Set("X-Job-Files", strconv.Itoa(totalFiles))
		r.Header.Set("X-Job-Bytes", strconv.Itoa(totalFiles*len(content)))
	}
	if attempt != "" {
		r.Header.Set(sendAttemptHeader, attempt)
	}
	return r
}

func decodeCancelReply(t *testing.T, w *httptest.ResponseRecorder) cancelResponse {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("cancel status %d, want 200 (%s)", w.Code, w.Body.String())
	}
	var resp cancelResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid cancel response %q: %v", w.Body.String(), err)
	}
	return resp
}

func TestCancelAfterPublishReportsDelivered(t *testing.T) {
	f := newTailFixture(t, false)
	otherCert := []byte("other peer fixture")
	f.to.mu.Lock()
	f.to.data.Peers["other"] = Peer{Name: "other", Fingerprint: fingerprint(otherCert)}
	f.to.mu.Unlock()

	jobID := strings.Repeat("5", 64)
	attempt := strings.Repeat("6", 64)
	otherAttempt := strings.Repeat("7", 64)
	payload := []byte("already saved")

	put := httptest.NewRecorder()
	f.to.receive(put, makePutWithFiles(jobID, 0, 1, attempt, payload, f.cert))
	if put.Code != http.StatusCreated {
		t.Fatalf("put got %d, want 201 (%s)", put.Code, put.Body.String())
	}

	// Same peer, job, and attempt gets delivered=true twice and keeps the file.
	body := `{"job":"` + jobID + `","attempt":"` + attempt + `"}`
	for range 2 {
		w := httptest.NewRecorder()
		f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, body, f.cert), fingerprint(f.cert))
		resp := decodeCancelReply(t, w)
		if !resp.Delivered || resp.Job != jobID || resp.Attempt != attempt || resp.Files != 1 {
			t.Fatalf("unexpected cancel reply: %+v", resp)
		}
	}
	if len(f.to.data.Inbox) != 1 {
		t.Fatalf("inbox has %d items, want 1", len(f.to.data.Inbox))
	}
	if !f.to.storedItemAvailable(f.to.data.Inbox[0], int64(len(payload))) {
		t.Fatal("saved file was removed after late cancel")
	}

	// Another peer must not see delivery.
	w := httptest.NewRecorder()
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, body, otherCert), fingerprint(otherCert))
	if resp := decodeCancelReply(t, w); resp.Delivered {
		t.Fatalf("other peer got delivered=true: %+v", resp)
	}

	// Different attempt must not see delivery.
	otherBody := `{"job":"` + jobID + `","attempt":"` + otherAttempt + `"}`
	w = httptest.NewRecorder()
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, otherBody, f.cert), fingerprint(f.cert))
	if resp := decodeCancelReply(t, w); resp.Delivered {
		t.Fatalf("other attempt got delivered=true: %+v", resp)
	}

	// Expired published entry no longer reports delivered.
	key := cancelKey{pin: fingerprint(f.cert), job: jobID, attempt: attempt}
	f.to.mu.Lock()
	entry := f.to.publishedAttempts[key]
	entry.expires = time.Now().Add(-time.Second)
	f.to.publishedAttempts[key] = entry
	f.to.mu.Unlock()
	w = httptest.NewRecorder()
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, body, f.cert), fingerprint(f.cert))
	if resp := decodeCancelReply(t, w); resp.Delivered {
		t.Fatalf("expired entry got delivered=true: %+v", resp)
	}
}

func TestCancelMultiFileOnlyDeliveredWhenComplete(t *testing.T) {
	f := newTailFixture(t, false)
	jobID := strings.Repeat("8", 64)
	jobID2 := strings.Repeat("9", 64)
	attemptA := strings.Repeat("a", 64)
	attemptB := strings.Repeat("b", 64)
	attemptC := strings.Repeat("c", 64)
	payload := []byte("part")

	// Publish only file 0 of 2; cancel must report not delivered and block file 1.
	put := httptest.NewRecorder()
	f.to.receive(put, makePutWithFiles(jobID, 0, 2, attemptA, payload, f.cert))
	if put.Code != http.StatusCreated {
		t.Fatalf("file 0 put got %d, want 201 (%s)", put.Code, put.Body.String())
	}
	w := httptest.NewRecorder()
	bodyA := `{"job":"` + jobID + `","attempt":"` + attemptA + `"}`
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, bodyA, f.cert), fingerprint(f.cert))
	if resp := decodeCancelReply(t, w); resp.Delivered {
		t.Fatalf("partial multi-file transfer reported delivered: %+v", resp)
	}
	put = httptest.NewRecorder()
	f.to.receive(put, makePutWithFiles(jobID, 1, 2, attemptA, payload, f.cert))
	if put.Code != http.StatusRequestTimeout {
		t.Fatalf("cancelled second file got %d, want 408", put.Code)
	}
	if len(f.to.data.Inbox) != 1 {
		t.Fatalf("expected 1 saved file kept, got %d", len(f.to.data.Inbox))
	}

	// Retry with attemptB: file 0 hits existing receipt (200 complete), file 1 publishes (201).
	put = httptest.NewRecorder()
	f.to.receive(put, makePutWithFiles(jobID, 0, 2, attemptB, payload, f.cert))
	if put.Code != http.StatusOK || put.Header().Get("X-Complete") != "1" {
		t.Fatalf("file 0 retry got %d (X-Complete=%q)", put.Code, put.Header().Get("X-Complete"))
	}
	put = httptest.NewRecorder()
	f.to.receive(put, makePutWithFiles(jobID, 1, 2, attemptB, payload, f.cert))
	if put.Code != http.StatusCreated {
		t.Fatalf("file 1 retry got %d, want 201 (%s)", put.Code, put.Body.String())
	}
	w = httptest.NewRecorder()
	bodyB := `{"job":"` + jobID + `","attempt":"` + attemptB + `"}`
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, bodyB, f.cert), fingerprint(f.cert))
	if resp := decodeCancelReply(t, w); !resp.Delivered || resp.Files != 2 {
		t.Fatalf("complete multi-file transfer reply: %+v", resp)
	}

	// Conflicting X-Job-Files fails closed.
	put = httptest.NewRecorder()
	f.to.receive(put, makePutWithFiles(jobID2, 0, 2, attemptC, payload, f.cert))
	if put.Code != http.StatusCreated {
		t.Fatalf("job2 file 0 got %d", put.Code)
	}
	put = httptest.NewRecorder()
	f.to.receive(put, makePutWithFiles(jobID2, 1, 3, attemptC, payload, f.cert))
	if put.Code != http.StatusCreated {
		t.Fatalf("job2 file 1 got %d", put.Code)
	}
	w = httptest.NewRecorder()
	bodyC := `{"job":"` + jobID2 + `","attempt":"` + attemptC + `"}`
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, bodyC, f.cert), fingerprint(f.cert))
	if resp := decodeCancelReply(t, w); resp.Delivered {
		t.Fatalf("conflicting file count reported delivered: %+v", resp)
	}
}

func TestCancelAfterBundlePublishReportsDelivered(t *testing.T) {
	f := newBundleFixture(t, false)
	f.job.sendAttempt = strings.Repeat("e", 64)
	if got, err := f.sendAll(); err != nil || len(got) != len(f.want) {
		t.Fatalf("%d of %d files taken: %v", len(got), len(f.want), err)
	}
	w := httptest.NewRecorder()
	body := `{"job":"` + f.job.ID + `","attempt":"` + f.job.sendAttempt + `"}`
	f.to.receiveCancel(w, makeCancelReq(http.MethodPost, peerCancelPath, body, f.cert), fingerprint(f.cert))
	resp := decodeCancelReply(t, w)
	if !resp.Delivered || resp.Files != len(f.want) {
		t.Fatalf("bundle cancel reply: %+v, want delivered with %d files", resp, len(f.want))
	}
	f.wantAllBut(t)
}

func TestCancelPublishedTrackingBounded(t *testing.T) {
	f := newTailFixture(t, false)
	d := f.to
	pinA := fingerprint(f.cert)
	now := time.Now()
	d.mu.Lock()
	var firstAttempt, lastAttempt string
	for i := range maxCancelledPerPeer + 5 {
		job := strings.Repeat("a", 64)
		attempt := strings.Repeat("0", 60) + fmt.Sprintf("%04x", i)
		if i == 0 {
			firstAttempt = attempt
		}
		lastAttempt = attempt
		d.recordPublishedAttemptLocked(pinA, job, attempt, 0, 1, now.Add(time.Duration(i)*time.Millisecond))
	}
	if len(d.publishedAttempts) != maxCancelledPerPeer {
		d.mu.Unlock()
		t.Fatalf("per-peer published count = %d, want %d", len(d.publishedAttempts), maxCancelledPerPeer)
	}
	if ok, _ := d.deliveredAttemptLocked(cancelKey{pin: pinA, job: strings.Repeat("a", 64), attempt: firstAttempt}, now.Add(time.Second)); ok {
		d.mu.Unlock()
		t.Fatal("oldest per-peer entry should have been evicted")
	}
	if ok, files := d.deliveredAttemptLocked(cancelKey{pin: pinA, job: strings.Repeat("a", 64), attempt: lastAttempt}, now.Add(time.Second)); !ok || files != 1 {
		d.mu.Unlock()
		t.Fatalf("newest per-peer entry missing: ok=%v files=%d", ok, files)
	}
	d.publishedAttempts = nil
	for i := range maxCancelledTotal + 10 {
		pin := strings.Repeat("1", 60) + fmt.Sprintf("%04x", i)
		job := strings.Repeat("b", 64)
		attempt := strings.Repeat("c", 64)
		d.recordPublishedAttemptLocked(pin, job, attempt, 0, 1, now.Add(time.Duration(i)*time.Millisecond))
	}
	gotTotal := len(d.publishedAttempts)
	d.mu.Unlock()
	if gotTotal != maxCancelledTotal {
		t.Fatalf("total published count = %d, want %d", gotTotal, maxCancelledTotal)
	}
}

func TestParseCancelResponseUntrusted(t *testing.T) {
	jobID := strings.Repeat("1", 64)
	attempt := strings.Repeat("2", 64)
	valid := `{"job":"` + jobID + `","attempt":"` + attempt + `","delivered":true,"files":2}`
	for _, tc := range []struct {
		name  string
		body  string
		want  bool
		files int
	}{
		{"empty legacy 200", "", false, 0},
		{"oversized", strings.Repeat(" ", maxCancelResponseBytes+1) + valid, false, 0},
		{"unknown field", `{"job":"` + jobID + `","attempt":"` + attempt + `","delivered":true,"files":1,"extra":1}`, false, 0},
		{"trailing garbage", valid + `{}`, false, 0},
		{"wrong job", `{"job":"` + strings.Repeat("3", 64) + `","attempt":"` + attempt + `","delivered":true,"files":2}`, false, 0},
		{"wrong attempt", `{"job":"` + jobID + `","attempt":"` + strings.Repeat("4", 64) + `","delivered":true,"files":2}`, false, 0},
		{"not delivered", `{"job":"` + jobID + `","attempt":"` + attempt + `","delivered":false,"files":2}`, false, 0},
		{"zero files", `{"job":"` + jobID + `","attempt":"` + attempt + `","delivered":true,"files":0}`, false, 0},
		{"too many files", `{"job":"` + jobID + `","attempt":"` + attempt + `","delivered":true,"files":` + strconv.Itoa(maxJobFiles+1) + `}`, false, 0},
		{"valid", valid, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, ok := parseCancelResponse(strings.NewReader(tc.body), jobID, attempt)
			if ok != tc.want || files != tc.files {
				t.Fatalf("got (%d, %v), want (%d, %v)", files, ok, tc.files, tc.want)
			}
		})
	}
}

func TestMarkCancelledJobDeliveredGuardsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	tmpText := filepath.Join(dir, "out-text")
	if err := os.WriteFile(tmpText, []byte("hi"), 0600); err != nil {
		t.Fatal(err)
	}
	pin := strings.Repeat("a", 64)
	otherPin := strings.Repeat("b", 64)
	jobID := strings.Repeat("1", 64)
	attempt := strings.Repeat("2", 64)
	otherAttempt := strings.Repeat("3", 64)

	d := &daemon{
		dir: dir,
		data: db{
			Peers: map[string]Peer{"B": {Name: "B", Fingerprint: pin, Address: "127.0.0.1:1"}},
			Queue: []Job{{
				ID:                jobID,
				sendAttempt:       attempt,
				Peer:              "B",
				TargetFingerprint: pin,
				Kind:              "text",
				Status:            "cancelled",
				Files:             []File{{Path: tmpText, Name: "text.txt", Size: 2}},
			}},
		},
	}
	cleanupFixtureStore(t, d)

	// Mismatched peer, attempt, file count, and missing job do nothing.
	d.markCancelledJobDelivered(otherPin, jobID, attempt, 1)
	d.markCancelledJobDelivered(pin, jobID, otherAttempt, 1)
	d.markCancelledJobDelivered(pin, jobID, attempt, 2)
	d.markCancelledJobDelivered(pin, strings.Repeat("9", 64), attempt, 1)
	if d.data.Queue[0].Status != "cancelled" {
		t.Fatalf("mismatched reply changed job to %q", d.data.Queue[0].Status)
	}

	// Non-cancelled statuses stay unchanged.
	for _, st := range []string{"queued", "paused", "failed", "complete"} {
		d.mu.Lock()
		d.data.Queue[0].Status = st
		d.mu.Unlock()
		d.markCancelledJobDelivered(pin, jobID, attempt, 1)
		if d.data.Queue[0].Status != st {
			t.Fatalf("status %q changed to %q", st, d.data.Queue[0].Status)
		}
	}

	// Matching cancelled job becomes complete with "Already delivered" and persists.
	d.mu.Lock()
	d.data.Queue[0].Status = "cancelled"
	d.mu.Unlock()
	d.markCancelledJobDelivered(pin, jobID, attempt, 1)
	got := d.data.Queue[0]
	if got.Status != "complete" || got.Error != alreadyDeliveredMessage {
		t.Fatalf("got status=%q error=%q, want complete / %q", got.Status, got.Error, alreadyDeliveredMessage)
	}
	if _, err := os.Stat(tmpText); !os.IsNotExist(err) {
		t.Fatalf("expected temp text file removed, err=%v", err)
	}
	reloaded, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	loaded, err := reloaded.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Queue) != 1 || loaded.Queue[0].Status != "complete" || loaded.Queue[0].Error != alreadyDeliveredMessage {
		t.Fatalf("persisted queue mismatch: %+v", loaded.Queue)
	}
}
