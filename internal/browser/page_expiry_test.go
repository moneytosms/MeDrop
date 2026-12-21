package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFilePageShowsActualSessionDeadline(t *testing.T) {
	file := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(time.Minute).Truncate(time.Second).UTC()
	ctx, stop := context.WithDeadline(t.Context(), expiry)
	defer stop()
	urls := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, file, func(url string) { urls <- url }) }()
	var url string
	select {
	case url = <-urls:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(4 * time.Second):
		t.Fatal("listener did not start")
	}
	res, err := (&http.Client{Timeout: 4 * time.Second}).Get(url + "?view=1")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(body), expiry.Format(time.RFC3339)) ||
		!strings.Contains(string(body), `href="?download=1"`) || strings.Contains(string(body), "<script>") {
		t.Fatalf("unexpected file page: %d", res.StatusCode)
	}
	stop()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("listener did not close")
	}
}

func TestLegacySharePagesDoNotInventExpiryOrChangeForm(t *testing.T) {
	deadline := time.Date(2027, time.January, 1, 15, 23, 40, 0, time.UTC)
	for _, mode := range []string{"unknown", "upload", "limited", "exhausted"} {
		t.Run(mode, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			switch mode {
			case "unknown":
				renderPage(w, false, "note.txt", 6, time.Time{})
			case "upload":
				renderPage(w, true, "", 0, deadline)
			case "limited":
				renderLimitedPage(w, r, "note.txt", 6, 1, deadline)
			case "exhausted":
				renderLimitedPage(w, r, "note.txt", 6, 0, deadline)
			}
			body := w.Body.String()
			if strings.Contains(body, "Expires at") != (mode != "unknown") || strings.Contains(body, deadline.Format(time.RFC3339)) != (mode != "unknown") {
				t.Fatal("wrong expiry disclosure")
			}
			if mode == "upload" && !strings.Contains(body, `method="post" enctype="multipart/form-data"`) {
				t.Fatal("no-JS upload form missing")
			}
			if mode == "exhausted" && w.Code != http.StatusGone {
				t.Fatalf("exhaustion status=%d", w.Code)
			}
			if strings.Contains(body, "<script>") != (mode == "upload") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "form-action 'self'") {
				t.Fatal("legacy page gained script or changed its form boundary")
			}
		})
	}
}
