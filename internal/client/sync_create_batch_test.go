package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPreparedCreateBatchStopsAtUncertainItem(t *testing.T) {
	var mu sync.Mutex
	seen := []int{}
	files := [][]byte{[]byte("file-one"), {}, []byte("file-three")}
	q := ReviewedCreateBatchRequest{Peer: "paired", Pin: strings.Repeat("a", 64), Grant: "folder", Revision: strings.Repeat("b", 64)}
	for i, data := range files {
		digest := sha256.Sum256(data)
		q.Items = append(q.Items, ReviewedCreateBatchItem{"file-" + strconv.Itoa(i), int64(len(data)), hex.EncodeToString(digest[:])})
	}
	token := strings.Repeat("c", 64)
	resultIDs := []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local" {
			t.Error("missing local auth")
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/sync/prepare-create-batch":
			var got ReviewedCreateBatchRequest
			if json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, q) {
				t.Errorf("prepare body = %+v", got)
			}
			json.NewEncoder(w).Encode(struct {
				ReviewedCreateBatchRequest
				Token   string    `json:"token"`
				Expires time.Time `json:"expires_at"`
				IDs     []string  `json:"result_ids"`
			}{q, token, time.Now().Add(time.Minute), resultIDs})
		case "PUT /v1/sync/apply-create-batch":
			i, err := strconv.Atoi(r.Header.Get("X-Sync-Create-Index"))
			if err != nil || i < 0 || i >= len(files) {
				t.Error("invalid index")
				w.WriteHeader(400)
				return
			}
			mu.Lock()
			seen = append(seen, i)
			mu.Unlock()
			raw, err := io.ReadAll(r.Body)
			if err != nil || string(raw) != string(files[i]) || r.ContentLength != int64(len(files[i])) ||
				r.Header.Get("X-Sync-Create-Token") != token {
				t.Errorf("bad apply request, item %d", i)
			}
			w.WriteHeader(http.StatusCreated)
			if i == 1 {
				io.WriteString(w, `{"created":false,"created":true}`)
			} else {
				io.WriteString(w, `{"created":true}`)
			}
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	dir := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "local"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := PrepareReviewedCreateBatch(context.Background(), dir, q)
	if err != nil || p.ResultID(1) != resultIDs[1] {
		t.Fatalf("prepare = %v, %v", p != nil, err)
	}
	result, err := p.Apply(context.Background(), files)
	if err == nil || result.Confirmed != 1 || !result.Uncertain {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	if _, err := p.Apply(context.Background(), files); err == nil {
		t.Fatal("review replay accepted")
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(seen, []int{0, 1}) {
		t.Fatalf("attempts = %v", seen)
	}
}

func TestStrictBatchObjectRejectsNullDuplicateAndUnexpectedFields(t *testing.T) {
	for _, wire := range []string{
		`{"created":false,"created":true}`, `{"created":null}`, `{"created":true,"extra":1}`,
		`{"Created":true}`, `{}`, `{"created":true}{}`,
	} {
		if _, ok := strictBatchObject([]byte(wire), "created"); ok {
			t.Fatalf("accepted %s", wire)
		}
	}
}
