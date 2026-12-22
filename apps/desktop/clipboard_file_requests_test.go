package main

import (
	"encoding/json"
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

func TestDesktopFileApprovalNeedsExplicitCurrentLocalSelection(t *testing.T) {
	for _, scenario := range []string{"approve", "decline", "picker canceled", "wrong name", "change notice", "change file", "replace same size", "rewrite same size", "replace identical bytes", "wrong response"} {
		t.Run(scenario, func(t *testing.T) {
			const id = "DCDEFGHIJKLMNOPQRSTUVWXYZP"
			const name = "sample.txt"
			const data = "fixture bytes"
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			expires := time.Now().Add(time.Minute).UTC()
			var gets, posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "" {
					t.Error("loopback request missing authorization")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/clipboard/file-requests":
					count := gets.Add(1)
					peer := "paired"
					if count > 1 && scenario == "change notice" {
						peer = "replacement"
					}
					_ = json.NewEncoder(w).Encode([]map[string]any{{
						"id": id, "peer": peer, "expires": expires, "file_ref": map[string]any{"name": name, "size_bytes": len(data)},
						"path": "never expose", "ticket": "never expose",
					}})
				case "POST /v1/clipboard/file-requests/approve":
					posts.Add(1)
					if r.URL.RawQuery != "id="+id || r.Header.Get("Content-Type") != "application/octet-stream" ||
						r.ContentLength != int64(len(data)) {
						t.Error("incorrect local approval routing or length")
					}
					content, err := io.ReadAll(r.Body)
					if err != nil || string(content) != data {
						t.Error("approval did not stream the selected bytes")
					}
					if scenario != "wrong response" {
						w.WriteHeader(http.StatusAccepted)
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"transfer_id": strings.Repeat("a", 64)})
				default:
					t.Error("unexpected daemon route")
				}
			}))
			defer server.Close()
			a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
			res, err := a.approveClipboardFileRequest(t.Context(), id, func() (string, error) {
				switch scenario {
				case "wrong name":
					return path + ".other", nil
				case "picker canceled":
					return "", nil
				default:
					return path, nil
				}
			}, func(v DesktopClipboardFileNotice) (bool, error) {
				if v.Peer != "paired" || v.FileRef.Name != name || v.FileRef.Size != int64(len(data)) {
					t.Error("native confirmation did not receive the exact notice")
				}
				switch scenario {
				case "replace same size", "replace identical bytes", "rewrite same size":
					before, e := os.Stat(path)
					if e != nil {
						t.Fatal(e)
					}
					changed := strings.Repeat("X", len(data))
					if scenario == "replace identical bytes" {
						changed = data
					}
					if scenario != "rewrite same size" {
						// Preserve old inode/handle to reliably prevent identity reuse.
						if e := os.Rename(path, path+".old"); e != nil {
							t.Fatal(e)
						}
					}
					if e := os.WriteFile(path, []byte(changed), 0600); e != nil {
						t.Fatal(e)
					}
					if e := os.Chtimes(path, before.ModTime(), before.ModTime()); e != nil {
						t.Fatal(e)
					}
				case "change file":
					if e := os.WriteFile(path, []byte("changed"), 0600); e != nil {
						t.Error(e)
					}
				}
				return scenario != "decline", nil
			})
			switch scenario {
			case "approve":
				if err != nil || !res.Queued || posts.Load() != 1 {
					t.Fatalf("explicit approval failed: %v", err)
				}
			case "decline", "picker canceled":
				if err != nil || res.Queued || posts.Load() != 0 {
					t.Fatal("declining uploaded a file")
				}
			case "wrong response":
				if err == nil || res.Queued || posts.Load() != 1 {
					t.Fatal("wrong response appeared queued")
				}
			default:
				if err == nil || res.Queued || posts.Load() != 0 {
					t.Fatal("invalid or stale choice uploaded a file")
				}
			}
		})
	}
}
