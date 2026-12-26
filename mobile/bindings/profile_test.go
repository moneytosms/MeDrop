package bindings

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newMockControlSession(t *testing.T, handler http.HandlerFunc) *Session {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	addr := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(dir, "control.addr"), []byte(addr), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control.token"), []byte("tok-test"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &Session{state: dir, ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

func TestProfileAndInboxClearBindings(t *testing.T) {
	pin := strings.Repeat("a", 64)
	jpeg := []byte{0xff, 0xd8, 0xff, 0xd9}
	var seen []string

	s := newMockControlSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		key := r.Method + " " + r.URL.RequestURI()
		seen = append(seen, key)
		switch key {
		case "POST /v1/self/name":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] != "My Pixel" {
				http.Error(w, "bad name", http.StatusBadRequest)
				return
			}
		case "PUT /v1/self/picture?source=wallpaper", "PUT /v1/self/picture?source=chosen":
			got, _ := io.ReadAll(r.Body)
			if !bytes.Equal(got, jpeg) {
				http.Error(w, "bad jpeg", http.StatusBadRequest)
				return
			}
		case "DELETE /v1/self/picture":
		case "POST /v1/self/picture-sharing":
			var body map[string]bool
			_ = json.NewDecoder(r.Body).Decode(&body)
			if !body["on"] {
				http.Error(w, "bad flag", http.StatusBadRequest)
				return
			}
		case "POST /v1/peers/label":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["peer"] != "Laptop" || body["fingerprint"] != pin || body["label"] != "Work Mac" {
				http.Error(w, "bad label", http.StatusBadRequest)
				return
			}
		case "PUT /v1/peers/picture?fingerprint=" + pin:
			got, _ := io.ReadAll(r.Body)
			if !bytes.Equal(got, jpeg) {
				http.Error(w, "bad peer jpeg", http.StatusBadRequest)
				return
			}
		case "DELETE /v1/peers/picture?fingerprint=" + pin:
		case "GET /v1/picture?fingerprint=" + pin:
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpeg)
			return
		case "GET /v1/picture":
			http.NotFound(w, r)
			return
		case "POST /v1/inbox/clear":
		default:
			http.Error(w, "unexpected: "+key, http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	})

	if err := s.SetSelfName("My Pixel"); err != nil {
		t.Fatalf("SetSelfName: %v", err)
	}
	if err := s.PutSelfPicture(jpeg, "bad"); err == nil {
		t.Fatal("expected bad source error")
	}
	if err := s.PutSelfPicture(nil, "wallpaper"); err == nil {
		t.Fatal("expected empty picture error")
	}
	if err := s.PutSelfPicture(jpeg, "wallpaper"); err != nil {
		t.Fatalf("PutSelfPicture wallpaper: %v", err)
	}
	if err := s.PutSelfPicture(jpeg, "chosen"); err != nil {
		t.Fatalf("PutSelfPicture chosen: %v", err)
	}
	if err := s.DeleteSelfPicture(); err != nil {
		t.Fatalf("DeleteSelfPicture: %v", err)
	}
	if err := s.SetPictureSharing(true); err != nil {
		t.Fatalf("SetPictureSharing: %v", err)
	}
	if err := s.SetPeerLabel("Laptop", "badpin", "Work Mac"); err == nil {
		t.Fatal("expected invalid pin error")
	}
	if err := s.SetPeerLabel("Laptop", pin, "Work Mac"); err != nil {
		t.Fatalf("SetPeerLabel: %v", err)
	}
	if err := s.PutPeerPicture("bad", jpeg); err == nil {
		t.Fatal("expected invalid pin error")
	}
	if err := s.PutPeerPicture(pin, jpeg); err != nil {
		t.Fatalf("PutPeerPicture: %v", err)
	}
	if err := s.DeletePeerPicture(pin); err != nil {
		t.Fatalf("DeletePeerPicture: %v", err)
	}
	got, err := s.GetPicture(pin)
	if err != nil || !bytes.Equal(got, jpeg) {
		t.Fatalf("GetPicture(pin): got=%x err=%v", got, err)
	}
	empty, err := s.GetPicture("")
	if err != nil || empty != nil {
		t.Fatalf("GetPicture(empty 404): got=%x err=%v", empty, err)
	}
	if err := s.ClearInbox(); err != nil {
		t.Fatalf("ClearInbox: %v", err)
	}
	if len(seen) != 11 {
		t.Fatalf("unexpected request count %d: %v", len(seen), seen)
	}
}
