package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHiddenSendOptIn(t *testing.T) {
	src := t.TempDir()
	if err := os.Mkdir(filepath.Join(src, ".nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"visible", ".secret", ".nested/child"} {
		if err := os.WriteFile(filepath.Join(src, p), []byte("content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d := daemon{dir: t.TempDir(), data: db{Peers: map[string]Peer{"peer": {Name: "peer", Fingerprint: "test"}}}}
	cleanupFixtureStore(t, &d)
	submit := func(path string, hidden bool, want int) Job {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"peer": "peer", "paths": []string{path}, "include_hidden": hidden})
		r := httptest.NewRequest(http.MethodPost, "/v1/send", bytes.NewReader(b))
		w := httptest.NewRecorder()
		d.control(w, r, Peer{})
		if w.Code != want {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		var j Job
		if want == 202 {
			if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil {
				t.Fatal(err)
			}
		}
		return j
	}
	if got := submit(src, false, 202).Files; len(got) != 1 || got[0].Name != "visible" {
		t.Fatalf("default leaked hidden files: %v", got)
	}
	if got := submit(src, true, 202).Files; len(got) != 3 {
		t.Fatalf("explicit directory selection: %v", got)
	}
	if got := submit(filepath.Join(src, ".secret"), false, 202).Files; len(got) != 1 || got[0].Name != ".secret" {
		t.Fatalf("explicit hidden file: %v", got)
	}
	if err := os.Symlink(filepath.Join(src, "visible"), filepath.Join(src, ".link")); err == nil {
		if got := submit(src, true, 202); len(got.Files) != 3 || got.Skipped != 1 {
			t.Fatalf("link in a folder: %+v", got)
		}
	}
}
