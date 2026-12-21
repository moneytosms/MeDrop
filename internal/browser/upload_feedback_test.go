package browser

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBrowserUploadFeedbackKeepsUsedLinkClosed(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	mux := http.NewServeMux()
	registerUpload(mux, dir, "/upload/fixture", "localhost", time.Now().Add(time.Minute))
	form := httptest.NewRequest(http.MethodGet, "http://localhost/upload/fixture", nil)
	form.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, form)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `method="post"`) {
		t.Fatal("no-JS form unavailable")
	}
	send := func(accept string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		part, e := w.CreateFormFile("file", "selected.txt")
		if e != nil {
			t.Fatal(e)
		}
		_, _ = part.Write([]byte("selected bytes"))
		if e = w.Close(); e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest(http.MethodPost, "https://localhost/upload/fixture", &body)
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("Content-Type", w.FormDataContentType())
		r.Header.Set("Accept", accept)
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, r)
		return out
	}
	created := send("text/html, application/xhtml+xml")
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), "<h1>File received</h1>") ||
		strings.Contains(created.Body.String(), "<form") || strings.Contains(created.Body.String(), "<script") ||
		created.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal("browser receipt did not reflect one completed upload")
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, form)
	if w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "Upload link already used") || strings.Contains(w.Body.String(), "<form") {
		t.Fatal("used browser link still offers upload")
	}
	plain := send("text/html;q=0, text/plain")
	if plain.Code != http.StatusGone || plain.Body.String() != "upload already used\n" {
		t.Fatal("plain upload error changed")
	}
}
