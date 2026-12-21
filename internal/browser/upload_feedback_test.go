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
		created.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("browser receipt did not reflect one completed upload")
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, form)
	if w.Code != http.StatusGone || w.Header().Get("Referrer-Policy") != "no-referrer" || !strings.Contains(w.Body.String(), "Upload link already used") || strings.Contains(w.Body.String(), "<form") {
		t.Fatal("used browser link still offers upload")
	}
	plain := send("text/html;q=0, text/plain")
	if plain.Code != http.StatusGone || plain.Body.String() != "upload already used\n" {
		t.Fatal("plain upload error changed")
	}
}

func TestBrowserUploadFailureFeedbackDoesNotConsumeLink(t *testing.T) {
	const host = "localhost"
	const path = "/upload/fixture"
	const deadline = "2026-12-22T00:17:32Z"
	expires, err := time.Parse(time.RFC3339, deadline)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name        string
		heading     string
		plain       string
		contentType string
		body        string
		status      int
		closeRoot   bool
		canReturn   bool
	}{
		{"malformed selection", "Choose one file", "invalid upload\n", "text/plain", "private marker", 400, false, true},
		{"interrupted upload", "File not received", "upload too large or interrupted\n", "multipart/form-data; boundary=checkfixture", "--checkfixture\r\nContent-Disposition: form-data; name=\"file\"; filename=\"private-name.txt\"\r\n\r\nprivate marker", 413, false, true},
		{"unavailable destination", "Upload could not be confirmed", "cannot save upload\n", "multipart/form-data; boundary=checkfixture", "--checkfixture\r\nContent-Disposition: form-data; name=\"file\"; filename=\"private-name.txt\"\r\n\r\nprivate marker\r\n--checkfixture--\r\n", 500, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			folder := t.TempDir()
			dir, err := os.OpenRoot(folder)
			if err != nil {
				t.Fatal(err)
			}
			if tt.closeRoot {
				if err := dir.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				defer dir.Close()
			}

			mux := http.NewServeMux()
			registerUpload(mux, dir, path, host, expires)
			post := func(accept string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, "https://"+host+path, strings.NewReader(tt.body))
				req.Header.Set("Origin", "https://"+host)
				req.Header.Set("Accept", accept)
				req.Header.Set("Content-Type", tt.contentType)
				res := httptest.NewRecorder()
				mux.ServeHTTP(res, req)
				return res
			}
			html := post("text/html, */*;q=0.8")
			body := html.Body.String()
			if html.Code != tt.status || !strings.Contains(body, "<h1>"+tt.heading+"</h1>") ||
				!strings.Contains(body, deadline) || strings.Contains(body, "<script") ||
				strings.Contains(body, "<form") || strings.Contains(body, "File received") ||
				strings.Contains(body, "private marker") || strings.Contains(body, "private-name.txt") ||
				strings.Contains(body, path) || strings.Contains(body, `href="?"`) != tt.canReturn {
				t.Fatalf("unexpected browser upload feedback (status %d)", html.Code)
			}
			for header, value := range map[string]string{
				"Cache-Control": "no-store", "Referrer-Policy": "no-referrer",
				"X-Content-Type-Options": "nosniff", "Content-Type": "text/html; charset=utf-8",
			} {
				if html.Header().Get(header) != value {
					t.Errorf("wrong %s header", header)
				}
			}
			if csp := html.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self'") || strings.Contains(csp, "script-src") {
				t.Errorf("unexpected CSP: %s", csp)
			}
			plain := post("text/html;q=0, text/plain")
			if plain.Code != tt.status || plain.Body.String() != tt.plain {
				t.Fatalf("legacy error changed (status %d): %q", plain.Code, plain.Body.String())
			}

			get := httptest.NewRecorder()
			mux.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "https://"+host+path+"?", nil))
			if get.Code != http.StatusOK || get.Header().Get("Referrer-Policy") != "same-origin" || !strings.Contains(get.Body.String(), `method="post"`) {
				t.Fatal("a failed request closed the upload capability")
			}
			entries, err := os.ReadDir(folder)
			if err != nil || len(entries) != 0 {
				t.Fatal("failed requests left saved or staged files")
			}
		})
	}
}
