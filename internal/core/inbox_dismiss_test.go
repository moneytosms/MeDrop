package core

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestInboxDismissExactDurableReceipt(t *testing.T) {
	sender, recipient := startDaemonPair(t)
	payload := []byte("synthetic saved bytes")
	file := filepath.Join(t.TempDir(), "receipt.txt")
	if err := os.WriteFile(file, payload, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		post(t, sender, "/v1/send", map[string]any{"peer": "B", "paths": []string{file}}, http.StatusAccepted)
	}
	var items []Item
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		code, raw := callControl(recipient, "GET", "/v1/inbox", nil)
		if code == 200 && json.Unmarshal(raw, &items) == nil && len(items) == 2 {
			break
		}
	}
	if len(items) != 2 {
		t.Fatal("did not receive both files")
	}
	target, other := items[0], items[1]
	request := map[string]string{"transfer_key": target.TransferKey, "expected_digest": target.Digest}
	body, _ := json.Marshal(request)
	badRequest := map[string]string{"transfer_key": target.TransferKey, "expected_digest": strings.Repeat("f", 64)}
	post(t, recipient, "/v1/inbox/dismiss", badRequest, http.StatusConflict)
	for _, bad := range [][]byte{
		[]byte(`{}`),
		append(append([]byte{}, body...), []byte(`{}`)...),
		[]byte(`{"transfer_key":"x","expected_digest":"x","path":"/"}`),
		[]byte(`{"transfer_key":"x","transfer_key":"y","expected_digest":"x"}`),
		bytes.Repeat([]byte(" "), 1025),
	} {
		if code, _ := callControl(recipient, "POST", "/v1/inbox/dismiss", bad); code != 400 {
			t.Fatalf("invalid dismissal accepted: %d", code)
		}
	}
	if code, _ := callControl(recipient, "POST", "/v1/inbox/dismiss?path=/", body); code != 400 {
		t.Fatal("query accepted")
	}
	unauthorized := *recipient
	unauthorized.token = "invalid"
	if code, _ := callControl(&unauthorized, "POST", "/v1/inbox/dismiss", body); code != 401 && code != 403 {
		t.Fatalf("authorization result %d", code)
	}
	for range 2 {
		code, raw := callControl(recipient, "POST", "/v1/inbox/dismiss", body)
		if code != 200 || string(bytes.TrimSpace(raw)) != `{"dismissed":true}` {
			t.Fatalf("unexpected dismissal %d %s", code, raw)
		}
	}
	code, raw := callControl(recipient, "GET", "/v1/inbox", nil)
	items = nil
	if code != 200 || json.Unmarshal(raw, &items) != nil || len(items) != 1 || items[0].TransferKey != other.TransferKey {
		t.Fatalf("unrelated item changed: %d %s", code, raw)
	}
	for _, row := range []Item{other, target} {
		got, err := os.ReadFile(filepath.Join(recipient.dir, row.Path))
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("saved file changed: %v", err)
		}
	}
	// The completed receipt is intentionally retained, including on disk. A
	// retransmission probing the old transfer must confirm the existing file,
	// rather than publishing again or reappearing in the visible inbox.
	cert, err := identity(sender.dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if err := validCert(raw); err != nil {
			return err
		}
		if fingerprint(raw[0]) != recipient.status.Fingerprint {
			return fmt.Errorf("unexpected test recipient")
		}
		return nil
	}}}
	defer tr.CloseIdleConnections()
	id := strings.TrimPrefix(target.TransferKey, sender.status.Fingerprint+"-")
	req, err := http.NewRequest("HEAD", "https://"+recipient.status.Address+"/peer/v1/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-File", hex.EncodeToString([]byte(target.Name)))
	req.Header.Set("X-SHA256", target.Digest)
	req.Header.Set("X-Kind", target.Kind)
	req.Header.Set("X-Total", strconv.FormatInt(target.Size, 10))
	resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("X-Complete") != "1" {
		t.Fatalf("dismissed receipt no longer recognizes duplicate: %d", resp.StatusCode)
	}
	// Open a separate store to inspect committed data without sharing d.data.
	store, err := openStore(recipient.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := store.load()
	if err != nil || len(db.Inbox) != 2 {
		t.Fatalf("durable ledger %d: %v", len(db.Inbox), err)
	}
	for _, row := range db.Inbox {
		if row.Dismissed != (row.TransferKey == target.TransferKey) {
			t.Fatal("wrong durable dismissal")
		}
	}
}
