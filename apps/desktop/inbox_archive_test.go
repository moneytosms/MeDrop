package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDesktopArchiveExactRestore(t *testing.T) {
	key := strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0"
	digest := strings.Repeat("c", 64)
	for _, scenario := range []string{"restore", "decline", "changed metadata", "changed digest", "disappeared", "wrong status", "wrong receipt", "invalid key"} {
		t.Run(scenario, func(t *testing.T) {
			var mu sync.Mutex
			item := desktopArchivedReceipt{Key: key, Digest: digest, Name: "a\nfile", Kind: "file", Sender: "peer", Size: 9007199254740993, Received: time.Now().UTC()}
			exists := true
			gets, posts := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Header.Get("Authorization") == "" {
					t.Error("missing local authentication")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/inbox/archived":
					gets++
					rows := []desktopArchivedReceipt{}
					if exists {
						rows = append(rows, item)
					}
					json.NewEncoder(w).Encode(rows)
				case "POST /v1/inbox/restore":
					posts++
					var q map[string]string
					if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["transfer_key"] != key || q["expected_digest"] != digest {
						t.Error("restoration did not bind exact receipt")
					}
					if scenario == "wrong status" {
						w.WriteHeader(202)
					}
					if scenario == "wrong receipt" {
						w.Write([]byte(`{"restored":true,"other":true}`))
						return
					}
					w.Write([]byte(`{"restored":true}`))
				default:
					t.Error("unexpected route or payload access")
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
			views, err := a.ArchivedInboxReceipts()
			if err != nil || len(views) != 1 || views[0].Size != "9007199254740993" || strings.Contains(views[0].Name, "\n") {
				t.Fatal("lossy or invalid receipt preview", err)
			}
			k := key
			if scenario == "invalid key" {
				k = "bad"
			}
			ok, err := a.restoreDesktopArchived(t.Context(), k, digest, func(n desktopArchivedReceipt) (bool, error) {
				msg := n.confirmation()
				for _, part := range []string{key, digest, "9007199254740993", "peer", "does not move, delete, read, verify"} {
					if !strings.Contains(msg, part) {
						t.Errorf("missing review metadata %q", part)
					}
				}
				mu.Lock()
				defer mu.Unlock()
				switch scenario {
				case "changed metadata":
					item.Name = "replacement"
				case "changed digest":
					item.Digest = strings.Repeat("d", 64)
				case "disappeared":
					exists = false
				}
				return scenario != "decline", nil
			})
			mu.Lock()
			defer mu.Unlock()
			switch scenario {
			case "restore":
				if err != nil || !ok || posts != 1 || gets != 3 {
					t.Fatalf("verified restore failed %v %v posts=%d gets=%d", ok, err, posts, gets)
				}
			case "decline":
				if err != nil || ok || posts != 0 {
					t.Fatal("decline wrote")
				}
			case "wrong status", "wrong receipt":
				if err == nil || ok || posts != 1 {
					t.Fatal("bad receipt accepted")
				}
			default:
				if err == nil || ok || posts != 0 {
					t.Fatalf("stale or invalid restore wrote: %v", err)
				}
			}
		})
	}
}
func TestArchivedInboxDisallowsPathAndMissingMetadata(t *testing.T) {
	item := map[string]any{"transfer_key": strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0", "digest": strings.Repeat("c", 64), "name": "fixture", "kind": "file", "sender": "peer", "size": 0, "received": time.Now().UTC()}
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		json.NewEncoder(w).Encode([]map[string]any{item})
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if _, err := a.ArchivedInboxReceipts(); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"size", "name", "sender", "received"} {
		mu.Lock()
		value := item[field]
		delete(item, field)
		mu.Unlock()
		if _, err := a.ArchivedInboxReceipts(); err == nil {
			t.Fatalf("accepted missing %s", field)
		}
		mu.Lock()
		item[field] = value
		mu.Unlock()
	}
	mu.Lock()
	item["path"] = "never expose"
	mu.Unlock()
	if _, err := a.ArchivedInboxReceipts(); err == nil {
		t.Fatal("accepted unexpected path")
	}
}
