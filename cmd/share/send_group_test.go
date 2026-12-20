package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGroupReportsPartialPinnedReceipts(t *testing.T) {
	state := t.TempDir()
	pin := strings.Repeat("a", 64)
	sends := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/peer-book" && r.URL.Query().Get("resolve") == "Home" {
			json.NewEncoder(w).Encode([]map[string]string{{"name": "one", "fingerprint": pin}, {"name": "two", "fingerprint": pin}})
			return
		}
		var req struct {
			Peer string
			Pin  string `json:"target_fingerprint"`
		}
		if r.URL.Path != "/v1/send" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Pin != pin {
			http.Error(w, "invalid request", 400)
			return
		}
		sends++
		if req.Peer == "two" {
			http.Error(w, "peer changed", 409)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id": "job-one"})
	}))
	defer server.Close()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "test"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := sendGroup(context.Background(), state, []string{"Home", "x"}, &out); err == nil {
		t.Fatal("no confirmation rejected expected")
	}
	if err := sendGroup(context.Background(), state, []string{"--yes", "Home", "x"}, &out); err == nil {
		t.Fatal("partial send must report nonzero")
	}
	var receipt struct {
		Queued  int
		Total   int
		Results []struct {
			Queued bool
			JobID  string `json:"job_id"`
		}
	}
	if err := json.Unmarshal(out.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if sends != 2 || receipt.Queued != 1 || receipt.Total != 2 || len(receipt.Results) != 2 || receipt.Results[0].JobID != "job-one" || receipt.Results[1].Queued {
		t.Fatalf("unexpected result: %s", out.String())
	}
}
