package core

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestClipboardFileRequestIsAnExplicitNoticeOnly(t *testing.T) {
	sender, recipient := startDaemonPair(t)
	call := func(d *testDaemon, method, path string, input any, want int) []byte {
		t.Helper()
		var raw []byte
		if input != nil {
			raw, _ = json.Marshal(input)
		}
		code, body := callControl(d, method, path, raw)
		if code != want {
			t.Fatalf("%s %s: got %d want %d (%s)", method, path, code, want, body)
		}
		return body
	}
	offer := func() {
		call(sender, http.MethodPost, "/v1/clipboard/offer-file-ref", map[string]any{"peer": "B", "target_fingerprint": recipient.status.Fingerprint, "file_ref": clipboardFileRef{Name: "not on disk.txt", SizeBytes: 42}}, 200)
	}
	pull := func(negotiate bool) clipboardReply {
		t.Helper()
		var reply clipboardReply
		raw := call(recipient, http.MethodPost, "/v1/clipboard/pull", map[string]any{"peer": "A", "accept_file_ref": true, "requestable_file_ref": negotiate}, 200)
		if err := json.Unmarshal(raw, &reply); err != nil || reply.FileRef == nil {
			t.Fatal("invalid test clipboard reference")
		}
		return reply
	}
	list := func() []clipboardFileRequestNotice {
		t.Helper()
		raw := call(sender, http.MethodGet, clipboardFileRequestsPath, nil, 200)
		var entries []clipboardFileRequestNotice
		if err := json.Unmarshal(raw, &entries); err != nil {
			t.Fatal(err)
		}
		return entries
	}
	offer()
	if p := pull(false); p.FileRequest != nil {
		t.Fatal("old pull received unnegotiated request ticket")
	}
	offer()
	p := pull(true)
	if p.FileRequest == nil || len(list()) > 0 {
		t.Fatal("negotiation must not create a visible request")
	}
	bad := map[string]string{"peer": "A", "target_fingerprint": strings.Repeat("0", 64), "token": p.FileRequest.Token}
	call(recipient, http.MethodPost, clipboardFileRequestsPath, bad, 409)
	ok := map[string]string{"peer": "A", "target_fingerprint": sender.status.Fingerprint, "token": p.FileRequest.Token}
	ok["path"] = "/not/authorized"
	call(recipient, http.MethodPost, clipboardFileRequestsPath, ok, 400)
	delete(ok, "path")
	if len(list()) != 0 {
		t.Fatal("a failed request created a notice")
	}
	call(recipient, http.MethodPost, clipboardFileRequestsPath, ok, 200)
	call(recipient, http.MethodPost, clipboardFileRequestsPath, ok, 200)
	entries := list()
	if len(entries) != 1 || entries[0].Peer != "B" || entries[0].FileRef != *p.FileRef || entries[0].ID == p.FileRequest.Token {
		t.Fatalf("unexpected notice: %#v", entries)
	}
	for _, d := range []*testDaemon{sender, recipient} {
		for _, path := range []string{"/v1/queue", "/v1/inbox"} {
			raw := call(d, http.MethodGet, path, nil, 200)
			var rows []json.RawMessage
			if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 0 {
				t.Fatalf("request changed %s", path)
			}
		}
	}
	offer()
	if p := pull(true); p.FileRequest != nil {
		t.Fatal("outstanding request slot was replaced")
	}
	call(sender, http.MethodDelete, clipboardFileRequestsPath, map[string]string{"id": entries[0].ID}, 200)
	call(recipient, http.MethodPost, clipboardFileRequestsPath, ok, 404)
	if len(list()) != 0 {
		t.Fatal("dismissed request reappeared")
	}
	offer()
	next := pull(true)
	if next.FileRequest == nil {
		t.Fatal("no replacement request ticket")
	}
	ok["token"] = next.FileRequest.Token
	call(sender, http.MethodPost, "/v1/revoke", map[string]string{"name": "B"}, 200)
	call(sender, http.MethodPost, "/v1/peers", recipient.status, 200)
	call(recipient, http.MethodPost, clipboardFileRequestsPath, ok, 404)

}
