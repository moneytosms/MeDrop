package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type approvalInput struct {
	change func()
	read   bool
}

func (r *approvalInput) Read(p []byte) (int, error) {
	if r.read {
		return 0, io.EOF
	}
	r.read = true
	r.change()
	return copy(p, []byte("y\n")), nil
}

func TestExplicitFileNoticeApprovalUploadsOnlySelectedBytes(t *testing.T) {
	id := strings.Repeat("I", 26)
	payload := []byte("a synthetic selected file")
	job := strings.Repeat("a", 64)
	var uploads atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing loopback auth")
		}
		switch r.URL.Path {
		case "/v1/clipboard/file-requests":
			if r.Method != "GET" {
				t.Error("unexpected notice request")
			}
			fmt.Fprintf(w, `[{"id":"%s","peer":"laptop","file_ref":{"name":"chosen.txt","size_bytes":%d},"expires":"%s"}]`, id, len(payload), time.Now().UTC().Add(time.Minute).Format(time.RFC3339))
		case "/v1/clipboard/file-requests/approve":
			uploads.Add(1)
			body, err := io.ReadAll(r.Body)
			if r.Method != "POST" || r.URL.RawQuery != "id="+id || r.Header.Get("Content-Type") != "application/octet-stream" ||
				r.ContentLength != int64(len(payload)) || err != nil || !bytes.Equal(body, payload) {
				t.Error("approved route did not receive only selected bytes and the notice ID")
			}
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"transfer_id":"%s"}`, job)
		default:
			t.Error("unexpected route")
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "chosen.txt")
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	request := func(in io.Reader) error {
		out.Reset()
		return clipApproveFileRequest(t.Context(), state, false, true, []string{id, path}, in, &out)
	}
	if err := request(strings.NewReader("n\n")); err != nil || !strings.Contains(out.String(), "No transfer queued.") || uploads.Load() != 0 {
		t.Fatal("decline should not upload")
	}
	if err := request(&approvalInput{change: func() {
		if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
			t.Error(err)
		}
	}}); err == nil || uploads.Load() != 0 {
		t.Fatal("a changed source was uploaded")
	}
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := request(&approvalInput{change: func() {
		info, e := os.Stat(path)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, bytes.Repeat([]byte("z"), len(payload)), 0600); e != nil {
			t.Fatal(e)
		}
		if e = os.Chtimes(path, info.ModTime(), info.ModTime()); e != nil {
			t.Fatal(e)
		}
	}}); err == nil || uploads.Load() != 0 {
		t.Fatal("same-size same-mtime edit was uploaded")
	}
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := request(strings.NewReader("y\n")); err != nil || uploads.Load() != 1 || !strings.Contains(out.String(), "Not yet delivered or saved") {
		t.Fatalf("incorrect explicit approval: %v %q", err, &out)
	}
}
