package core

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestClipboardFileReferenceExplicitRealPeers(t *testing.T) {
	sender, receiver := startDaemonPair(t)
	post := func(d *testDaemon, path string, input any, want int) []byte {
		t.Helper()
		b, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		code, body := callControl(d, http.MethodPost, path, b)
		if code != want {
			t.Fatalf("%s returned %d, want %d: %s", path, code, want, body)
		}
		return body
	}
	ref := clipboardFileRef{Name: "uncreated synthetic file.txt", SizeBytes: 12345678}
	post(receiver, "/v1/config", map[string]any{"clipboard": map[string]any{"history_enabled": true}}, 200)
	offer := func(pin string, payload any, want int) []byte {
		return post(sender, "/v1/clipboard/offer-file-ref", map[string]any{"peer": "B", "target_fingerprint": pin, "file_ref": payload}, want)
	}
	pin := receiver.status.Fingerprint
	offer("", ref, 409)
	offer(strings.Repeat("0", 64), ref, 409)
	receipt := offer(pin, ref, 200)
	offer(pin, map[string]any{"name": ref.Name, "size_bytes": 4, "path": "/source/no-read"}, 400)
	offer(pin, clipboardFileRef{Name: "../hidden", SizeBytes: 4}, 400)
	offer(pin, clipboardFileRef{Name: "valid.txt", SizeBytes: -1}, 400)
	pull := func(accept bool, want int) []byte {
		return post(receiver, "/v1/clipboard/pull", map[string]any{"peer": "A", "accept_file_ref": accept}, want)
	}
	pull(false, 404)
	post(receiver, "/v1/config", map[string]any{"clipboard": map[string]int{"max_payload_bytes": 16}}, 200)
	pull(true, 404)
	post(receiver, "/v1/config", map[string]any{"clipboard": map[string]int{"max_payload_bytes": 65536}}, 200)
	var reply clipboardReply
	if err := json.Unmarshal(pull(true, 200), &reply); err != nil || !validPulledFileRef(reply, true, 65536) || *reply.FileRef != ref {
		t.Fatal("valid reference did not survive explicit metadata pull")
	}
	var offerInfo struct {
		Digest string `json:"digest"`
	}
	if err := json.Unmarshal(receipt, &offerInfo); err != nil || offerInfo.Digest != reply.Digest {
		t.Fatal("metadata digest did not match the offer")
	}
	pull(true, 404)
	code, history := callControl(receiver, http.MethodGet, "/v1/clipboard/history", nil)
	var list clipboardHistoryList
	if code != 200 || json.Unmarshal(history, &list) != nil || !list.Enabled || len(list.Entries) != 0 {
		t.Fatal("file reference should never be recorded in clipboard history")
	}
	if code, _ := callControl(receiver, http.MethodGet, "/v1/inbox", nil); code != 200 {
		t.Fatal("inbox status unavailable")
	}
	offer(pin, ref, 200)
	raw := []byte(`{"peer":"A","accept_file_ref":true}`)
	codes := make(chan int, 2)
	for range 2 {
		go func() { code, _ := callControl(receiver, http.MethodPost, "/v1/clipboard/pull", raw); codes <- code }()
	}
	a, b := <-codes, <-codes
	if !(a == 200 && b == 404 || a == 404 && b == 200) {
		t.Fatalf("concurrent pulls: %d, %d", a, b)
	}
}

func TestClipboardFileReferenceVerifiesOnlyCanonicalMetadata(t *testing.T) {
	for _, name := range []string{"", "a/b", "a\\b", "NUL.txt", "file.txt ", "x\u202e.txt"} {
		if _, ok := describeClipboardFileRef(clipboardFileRef{Name: name}); ok {
			t.Errorf("accepted invalid display name %q", name)
		}
	}
	ref := clipboardFileRef{Name: "zero bytes.txt"}
	meta, ok := describeClipboardFileRef(ref)
	if !ok {
		t.Fatal("zero-byte reference should be possible")
	}
	reply := clipboardReply{FileRef: &ref, Metadata: meta}
	if !validPulledFileRef(reply, true, 1024) || validPulledFileRef(reply, false, 1024) || validPulledClipboard(reply, true, 1024) {
		t.Fatal("dedicated file-reference opt-in was not enforced")
	}
	reply.Text = "unexpected clipboard text"
	if validPulledFileRef(reply, true, 1024) {
		t.Fatal("mixed payload accepted")
	}
	reply.Text = ""
	ref.SizeBytes = 1
	if validPulledFileRef(reply, true, 1024) {
		t.Fatal("tampered reference accepted")
	}
}
