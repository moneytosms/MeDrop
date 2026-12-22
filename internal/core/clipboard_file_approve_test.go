package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileNoticeApprovalQueuesOneExplicitNativeTransfer(t *testing.T) {
	sender, recipient := startDaemonPair(t)
	payload := []byte("synthetic sender-selected bytes")
	ref := clipboardFileRef{Name: "approved.txt", SizeBytes: int64(len(payload))}
	post(t, sender, "/v1/clipboard/offer-file-ref", map[string]any{
		"peer": "B", "target_fingerprint": recipient.status.Fingerprint, "file_ref": ref,
	}, 200)
	var pulled clipboardReply
	raw := post(t, recipient, "/v1/clipboard/pull", map[string]any{"peer": "A", "accept_file_ref": true, "requestable_file_ref": true}, 200)
	if json.Unmarshal(raw, &pulled) != nil || pulled.FileRequest == nil {
		t.Fatal("missing ticket")
	}
	post(t, recipient, clipboardFileRequestsPath, map[string]string{"peer": "A", "target_fingerprint": sender.status.Fingerprint, "token": pulled.FileRequest.Token}, 200)
	code, raw := callControl(sender, http.MethodGet, clipboardFileRequestsPath, nil)
	var notices []clipboardFileRequestNotice
	if code != 200 || json.Unmarshal(raw, &notices) != nil || len(notices) != 1 {
		t.Fatal("missing pending notice")
	}
	if c, body := callControl(sender, http.MethodGet, "/v1/queue", nil); c != 200 || string(bytes.TrimSpace(body)) != "[]" {
		t.Fatal("notice already queued a file")
	}

	type result struct {
		code int
		body []byte
	}
	upload := func(id, typ string, data []byte) result {
		req, e := http.NewRequest(http.MethodPost, "http://"+sender.addr+clipboardFileRequestApprovePath+"?id="+id, bytes.NewReader(data))
		if e != nil {
			return result{}
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(sender.token))
		req.Header.Set("Content-Type", typ)
		client := http.Client{Timeout: 5 * time.Second}
		res, e := client.Do(req)
		if e != nil {
			return result{}
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return result{res.StatusCode, body}
	}
	id := notices[0].ID
	if got := upload(pulled.FileRequest.Token, "application/octet-stream", payload); got.code != 404 {
		t.Fatalf("peer ticket authorized local approval: %d", got.code)
	}
	if got := upload(id, "application/json", payload); got.code != 400 {
		t.Fatalf("wrong content type: %d", got.code)
	}
	if got := upload(id, "application/octet-stream", payload[:1]); got.code != 400 {
		t.Fatalf("wrong content length accepted: %d", got.code)
	}
	if got := upload(id+"&path=unexpected", "application/octet-stream", payload); got.code != 400 {
		t.Fatalf("path could be submitted: %d", got.code)
	}

	out := make(chan result, 2)
	for range 2 {
		go func() { out <- upload(id, "application/octet-stream", payload) }()
	}
	var transferID string
	for range 2 {
		got := <-out
		switch got.code {
		case http.StatusAccepted:
			if transferID != "" {
				t.Fatal("one notice queued twice")
			}
			var body map[string]string
			if json.Unmarshal(got.body, &body) != nil || len(body) != 1 || body["transfer_id"] == "" {
				t.Fatalf("unsafe receipt %q", got.body)
			}
			transferID = body["transfer_id"]
		case http.StatusNotFound, http.StatusConflict, http.StatusTooManyRequests:
		default:
			t.Fatalf("unexpected approval response %d: %s", got.code, got.body)
		}
	}
	if transferID == "" {
		t.Fatal("no transfer was queued")
	}
	if got := upload(id, "application/octet-stream", payload); got.code != 404 {
		t.Fatalf("consumed request was replayable: %d", got.code)
	}
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(30 * time.Millisecond) {
		code, raw := callControl(recipient, http.MethodGet, "/v1/inbox", nil)
		var inbox []Item
		if code != 200 || json.Unmarshal(raw, &inbox) != nil || len(inbox) == 0 {
			continue
		}
		if len(inbox) != 1 || inbox[0].Size != int64(len(payload)) {
			t.Fatalf("unexpected inbox %+v", inbox)
		}
		path := inbox[0].Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(recipient.dir, path)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatal("delivered bytes do not match explicitly approved bytes")
		}
		return
	}
	t.Fatal("approved native transfer did not reach the receiver")
}

func TestFileNoticeRevocationDiscardsPartiallyStagedApproval(t *testing.T) {
	sender, recipient := startDaemonPair(t)
	post(t, sender, "/v1/clipboard/offer-file-ref", map[string]any{
		"peer": "B", "target_fingerprint": recipient.status.Fingerprint, "file_ref": clipboardFileRef{Name: "revoked.txt", SizeBytes: 2},
	}, 200)
	var pulled clipboardReply
	raw := post(t, recipient, "/v1/clipboard/pull", map[string]any{"peer": "A", "accept_file_ref": true, "requestable_file_ref": true}, 200)
	if json.Unmarshal(raw, &pulled) != nil || pulled.FileRequest == nil {
		t.Fatal("missing ticket")
	}
	post(t, recipient, clipboardFileRequestsPath, map[string]string{"peer": "A", "target_fingerprint": sender.status.Fingerprint, "token": pulled.FileRequest.Token}, 200)
	_, raw = callControl(sender, http.MethodGet, clipboardFileRequestsPath, nil)
	var rows []clipboardFileRequestNotice
	if json.Unmarshal(raw, &rows) != nil || len(rows) != 1 {
		t.Fatal("missing notice")
	}
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	// The body intentionally remains open across two real SQLite writes.
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+sender.addr+clipboardFileRequestApprovePath+"?id="+rows[0].ID, in)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = 2
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(sender.token))
	req.Header.Set("Content-Type", "application/octet-stream")
	type approvalResult struct {
		status int
		err    error
	}
	done := make(chan approvalResult, 1)
	go func() {
		client := http.Client{}
		res, err := client.Do(req)
		if err != nil {
			_ = in.CloseWithError(err)
			done <- approvalResult{err: err}
			return
		}
		_ = res.Body.Close()
		done <- approvalResult{status: res.StatusCode}
	}()
	if _, err = out.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	waitForSpool := func(count int) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			entries, err := os.ReadDir(filepath.Join(sender.dir, ".stdin"))
			if err == nil && len(entries) == count {
				return
			}
		}
		t.Fatalf("spool did not reach %d entries", count)
	}
	waitForSpool(1)
	post(t, sender, "/v1/revoke", map[string]string{"name": "B"}, 200)
	post(t, sender, "/v1/peers", recipient.status, 200)
	if _, err = out.Write([]byte("b")); err != nil {
		t.Fatal(err)
	}
	_ = out.Close()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("approval request failed: %v", got.err)
		}
		if got.status != http.StatusConflict {
			t.Fatalf("revoked approval status = %d, want %d", got.status, http.StatusConflict)
		}
	case <-ctx.Done():
		t.Fatal("approval did not finish")
	}
	waitForSpool(0)
	if code, raw := callControl(sender, http.MethodGet, "/v1/queue", nil); code != 200 || string(bytes.TrimSpace(raw)) != "[]" {
		t.Fatal("revoked approval left a queued job")
	}
}
