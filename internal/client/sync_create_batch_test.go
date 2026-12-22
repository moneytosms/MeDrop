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

func TestPreparedBatchDismissAndApplyExcludeEachOther(t *testing.T) {
	for _, winner := range []string{"dismiss", "apply", "older-daemon"} {
		t.Run(winner, func(t *testing.T) {
			token := strings.Repeat("c", 64)
			payload := []byte("reviewed")
			digest := sha256.Sum256(payload)
			items := []ReviewedCreateBatchItem{{Name: "one", Size: int64(len(payload)), Digest: hex.EncodeToString(digest[:])}, {Name: "two", Size: int64(len(payload)), Digest: hex.EncodeToString(digest[:])}}
			entered, release := make(chan struct{}), make(chan struct{})
			var mu sync.Mutex
			var requests []string
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.Method)
				count := len(requests)
				mu.Unlock()
				if r.Header.Get("Authorization") != "Bearer local" || len(r.Header.Values("X-Sync-Create-Token")) != 1 || r.Header.Get("X-Sync-Create-Token") != token || r.URL.RawQuery != "" {
					t.Error("invalid authenticated request")
				}
				if count == 1 {
					close(entered)
					<-release
				}
				if r.Method == http.MethodDelete {
					if r.URL.Path != "/v1/sync/prepare-create-batch" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.Header.Get("Content-Type") != "" || len(r.Header.Values("X-Sync-Create-Index")) != 0 {
						t.Error("invalid dismissal framing")
					}
					if winner == "older-daemon" {
						w.WriteHeader(http.StatusMethodNotAllowed)
					} else {
						w.WriteHeader(http.StatusNoContent)
					}
				} else if r.Method == http.MethodPut {
					if r.URL.Path != "/v1/sync/apply-create-batch" ||
						r.ContentLength != int64(len(payload)) || len(r.TransferEncoding) != 0 ||
						r.Header.Get("Content-Type") != "application/octet-stream" ||
						len(r.Header.Values("X-Sync-Create-Index")) != 1 ||
						r.Header.Get("X-Sync-Create-Index") != strconv.Itoa(count-1) {
						t.Error("invalid apply framing")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					// A real create receiver consumes and verifies the entire
					// reviewed body before acknowledging it. Do not send an early
					// success while the transport may still be uploading/closing
					// its body, particularly on slower Windows runners.
					body, err := io.ReadAll(io.LimitReader(r.Body, int64(len(payload)+1)))
					if err != nil || string(body) != string(payload) {
						t.Errorf("invalid reviewed body: size %d, err %v", len(body), err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusCreated)
					if _, err := io.WriteString(w, `{"created":true}`); err != nil {
						t.Errorf("write apply acknowledgment: %v", err)
					}
				} else {
					t.Error("unexpected request")
					w.WriteHeader(400)
				}
			}))
			defer s.Close()
			state := t.TempDir()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "local"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p := &PreparedCreateBatch{state: state, token: token, selection: items, expires: time.Now().Add(time.Minute)}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if winner == "apply" {
					result, err := p.Apply(t.Context(), [][]byte{payload, payload})
					if err != nil || result.Confirmed != 2 {
						t.Errorf("apply failed: result=%+v err=%v", result, err)
					}
				} else {
					p.Dismiss(t.Context())
				}
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("no request")
			}
			if winner == "apply" {
				p.Dismiss(t.Context())
			} else if _, err := p.Apply(t.Context(), [][]byte{payload, payload}); err == nil {
				t.Error("dismissed review applied")
			}
			close(release)
			<-done
			p.Dismiss(t.Context())
			if _, err := p.Apply(t.Context(), [][]byte{payload, payload}); err == nil {
				t.Error("repeat apply accepted")
			}
			mu.Lock()
			defer mu.Unlock()
			want := []string{http.MethodDelete}
			if winner == "apply" {
				want = []string{http.MethodPut, http.MethodPut}
			}
			if !reflect.DeepEqual(requests, want) {
				t.Fatalf("requests %v; want %v", requests, want)
			}
		})
	}
}
