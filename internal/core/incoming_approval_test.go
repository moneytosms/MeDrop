package core

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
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

func TestIncomingApprovalPairedExactMetadata(t *testing.T) {
	a, b := startDaemonPair(t)
	cert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if len(raw) != 1 || fingerprint(raw[0]) != b.status.Fingerprint {
			t.Error("unexpected peer certificate")
			return io.ErrUnexpectedEOF
		}
		return nil
	}}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	id := strings.Repeat("a", 64) + "-0"
	payload := []byte("reviewed content")
	probe := func(method, key, name string, data []byte, want int, kinds ...string) http.Header {
		t.Helper()
		kind := "file"
		if len(kinds) > 0 {
			kind = kinds[0]
		}
		var body io.Reader
		if method == http.MethodPut {
			body = bytes.NewReader(data)
		}
		req, e := http.NewRequest(method, peerURL(b.status.Address, "/peer/v1/"+key), body)
		if e != nil {
			t.Fatal(e)
		}
		digest := sha256.Sum256(data)
		req.Header.Set("X-SHA256", hex.EncodeToString(digest[:]))
		req.Header.Set("X-Kind", kind)
		req.Header.Set("X-File", hex.EncodeToString([]byte(name)))
		req.Header.Set("X-Total", strconv.Itoa(len(data)))
		if method == http.MethodPut {
			req.Header.Set("X-Offset", "0")
		}
		resp, e := c.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s %s got %d want %d", method, key, resp.StatusCode, want)
		}
		return resp.Header
	}
	rows := func() []incomingNotice {
		t.Helper()
		code, raw := callControl(b, "GET", "/v1/incoming", nil)
		var r []incomingNotice
		if code != 200 || json.Unmarshal(raw, &r) != nil {
			t.Fatalf("incoming rows %d %s", code, raw)
		}
		return r
	}
	decision := func(n incomingNotice, action string, want int) {
		t.Helper()
		post(t, b, "/v1/incoming/decision", map[string]string{"id": n.ID, "action": action}, want)
	}
	noStaging := func() {
		t.Helper()
		files, e := os.ReadDir(filepath.Join(b.dir, ".partial"))
		if e != nil || len(files) != 0 {
			t.Fatalf("unapproved data staged: %v %v", files, e)
		}
	}
	probe(http.MethodHead, id, "note.txt", payload, 200) // compatible default
	if len(rows()) != 0 {
		t.Fatal("automatic mode recorded notice")
	}
	post(t, b, "/v1/config", map[string]any{"receiving": map[string]bool{"require_approval": true}}, 200)
	probe(http.MethodPut, id, "note.txt", payload, 425)
	if len(rows()) != 0 {
		t.Fatal("PUT registered notice")
	}
	noStaging()
	probe(http.MethodHead, id, "note.txt", payload, 425)
	r := rows()
	if len(r) != 1 || r[0].Peer != "A" || r[0].Fingerprint != a.status.Fingerprint || r[0].Name != "note.txt" || r[0].Size != int64(len(payload)) || r[0].State != "pending" {
		t.Fatalf("bad notice %+v", r)
	}
	first := r[0]
	probe(http.MethodHead, id, "note.txt", payload, 425)
	if len(rows()) != 1 || rows()[0].ID != first.ID {
		t.Fatal("duplicate notice")
	}
	probe(http.MethodPut, id, "note.txt", payload, 425)
	noStaging()
	decision(first, "approve", 200)
	decision(first, "approve", 409)
	probe(http.MethodPut, id, "different.txt", payload, 409)
	probe(http.MethodPut, id, "note.txt", []byte("changed"), 409)
	probe(http.MethodHead, id, "note.txt", payload, 409, "text")
	noStaging()
	probe(http.MethodHead, id, "note.txt", payload, 200)
	probe(http.MethodPut, id, "note.txt", payload, 201)
	if len(rows()) != 0 {
		t.Fatal("completed approval retained")
	}
	if h := probe(http.MethodHead, id, "note.txt", payload, 200); h.Get("X-Complete") != "1" {
		t.Fatal("completed retry wasn't recognized")
	}
	code, raw := callControl(b, "GET", "/v1/inbox", nil)
	var inbox []Item
	if code != 200 || json.Unmarshal(raw, &inbox) != nil || len(inbox) != 1 {
		t.Fatalf("bad inbox %d %s", code, raw)
	}
	got, e := os.ReadFile(filepath.Join(b.dir, inbox[0].Path))
	if e != nil || !bytes.Equal(got, payload) {
		t.Fatal("wrong approved bytes")
	}

	second := strings.Repeat("b", 64) + "-0"
	probe(http.MethodHead, second, "declined.txt", payload, 425)
	n := rows()[0]
	decision(n, "approve", 200)
	decision(n, "decline", 200)
	probe(http.MethodPut, second, "declined.txt", payload, 403)
	noStaging()
	decision(n, "approve", 409)
	post(t, b, "/v1/config", map[string]any{"receiving": map[string]bool{"preserve_times": true}}, 200)
	if len(rows()) != 0 {
		t.Fatal("config change retained notice")
	}
	decision(n, "approve", 409)
	probe(http.MethodHead, second, "declined.txt", payload, 425)
	n = rows()[0]
	decision(n, "approve", 200)
	post(t, b, "/v1/revoke", map[string]string{"name": "A", "fingerprint": a.status.Fingerprint}, 200)
	if len(rows()) != 0 {
		t.Fatal("revocation retained approval")
	}
	post(t, b, "/v1/peers", a.status, 200)
	decision(n, "approve", 409)
	probe(http.MethodPut, second, "declined.txt", payload, 425)
	noStaging()
}

func TestIncomingApprovalLeaseAndCapacity(t *testing.T) {
	pin := strings.Repeat("a", 64)
	d := daemon{data: db{Peers: map[string]Peer{"A": {Name: "A", Fingerprint: pin}}, Config: DaemonConfig{Receiving: ReceivingSettings{RequireApproval: true}}}}
	for i := 0; i < incomingNoticePeerLimit; i++ {
		if d.incomingApprovals == nil {
			d.incomingApprovals = map[string]incomingNotice{}
		}
		key := strconv.Itoa(i)
		d.incomingApprovals[key] = incomingNotice{ID: key, Peer: "A", Fingerprint: pin, Kind: "file", Expires: time.Now().Add(time.Minute), State: "pending"}
	}
	now := time.Now()
	d.sweepIncomingApprovalsLocked(now)
	if len(d.incomingApprovals) != incomingNoticePeerLimit {
		t.Fatal("live notices pruned")
	}
	d.sweepIncomingApprovalsLocked(now.Add(2 * time.Minute))
	if len(d.incomingApprovals) != 0 {
		t.Fatal("expired notices retained")
	}
}

func TestIncomingApprovalBoundedAndRevokedRead(t *testing.T) {
	pin := strings.Repeat("a", 64)
	d := daemon{data: db{Peers: map[string]Peer{"A": {Name: "A", Fingerprint: pin}}, Config: DaemonConfig{Receiving: ReceivingSettings{RequireApproval: true}}}}
	settings := d.receiveSettingsLocked("A", pin)
	notice := incomingNotice{Peer: "A", Fingerprint: pin, Kind: "file", Name: "test.txt", Digest: pin, Size: 1, ConflictPolicy: "reject"}
	req := httptest.NewRequest(http.MethodHead, "/", nil)
	for i := 0; i < incomingNoticePeerLimit; i++ {
		notice.TransferKey = strconv.Itoa(i)
		w := httptest.NewRecorder()
		if _, ok := d.incomingGateLocked(w, req, notice, settings); ok || w.Code != 425 {
			t.Fatal("unexpected pre-approval")
		}
	}
	notice.TransferKey = "excess"
	w := httptest.NewRecorder()
	if _, ok := d.incomingGateLocked(w, req, notice, settings); ok || w.Code != 429 || len(d.incomingApprovals) != incomingNoticePeerLimit {
		t.Fatal("peer capacity bypassed")
	}
	notice.TransferKey = "0"
	current := d.incomingApprovals["0"]
	current.State = "approved"
	d.incomingApprovals["0"] = current
	w = httptest.NewRecorder()
	gate, ok := d.incomingGateLocked(w, req, notice, settings)
	if !ok {
		t.Fatal("approved gate denied")
	}
	started, release := make(chan struct{}), make(chan struct{})
	src := readerFunc(func(buf []byte) (int, error) { close(started); <-release; buf[0] = 'x'; return 1, nil })
	result := make(chan error, 1)
	go func() {
		r := approvedIncomingReader{Reader: src, d: &d, gate: gate, notice: notice}
		n, e := r.Read(make([]byte, 1))
		if n != 0 || e == nil {
			result <- io.ErrUnexpectedEOF
			return
		}
		result <- nil
	}()
	<-started
	d.mu.Lock()
	current.State = "declined"
	d.incomingApprovals["0"] = current
	d.mu.Unlock()
	close(release)
	if err := <-result; err != nil {
		t.Fatal("revoked read leaked bytes", err)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
