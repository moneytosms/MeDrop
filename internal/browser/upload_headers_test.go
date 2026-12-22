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

func TestOnlyLiveUploadFormUsesSameOriginReferrer(t *testing.T) {
	const route = "/upload/fixture"
	const host = "127.0.0.1:43210"
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	mux := http.NewServeMux()
	registerUpload(mux, root, route, host, time.Now().Add(time.Minute))
	check := func(method, requestHost, origin, accept string, validBody bool, wantStatus int, wantPolicy string) *httptest.ResponseRecorder {
		t.Helper()
		var raw bytes.Buffer
		var contentType string
		if validBody {
			w := multipart.NewWriter(&raw)
			part, err := w.CreateFormFile("file", "sample.txt")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = part.Write([]byte("sample")); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			contentType = w.FormDataContentType()
		}
		r := httptest.NewRequest(method, "https://"+requestHost+route, &raw)
		if validBody {
			r.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, r)
		if got := res.Header().Get("Referrer-Policy"); res.Code != wantStatus || got != wantPolicy {
			t.Fatalf("%s host=%q origin=%q: got status %d, referrer policy %q; want %d, %q", method, requestHost, origin, res.Code, got, wantStatus, wantPolicy)
		}
		if res.Header().Get("X-Content-Type-Options") != "nosniff" || res.Header().Get("Cache-Control") != "no-store" ||
			!strings.Contains(res.Header().Get("Content-Security-Policy"), "default-src 'none'") ||
			!strings.Contains(res.Header().Get("Content-Security-Policy"), "form-action 'self'") {
			t.Fatal("upload response lost security headers")
		}
		return res
	}
	form := check(http.MethodGet, host, "", "", false, http.StatusOK, "same-origin")
	if !strings.Contains(form.Body.String(), "multipart/form-data") {
		t.Fatal("live form lost its same-origin native submission")
	}
	check(http.MethodHead, host, "", "", false, http.StatusMethodNotAllowed, "no-referrer")
	check(http.MethodGet, "other.invalid", "", "", false, http.StatusForbidden, "no-referrer")
	check(http.MethodPost, host, "null", "text/html", true, http.StatusForbidden, "no-referrer")
	check(http.MethodPost, host, "https://other.invalid", "text/html", true, http.StatusForbidden, "no-referrer")
	check(http.MethodPost, host, "https://"+host, "", false, http.StatusBadRequest, "no-referrer")
	check(http.MethodPost, host, "https://"+host, "text/html", false, http.StatusBadRequest, "no-referrer")
	check(http.MethodPost, host, "https://"+host, "", true, http.StatusCreated, "no-referrer")
	check(http.MethodPost, host, "https://"+host, "", true, http.StatusGone, "no-referrer")
	check(http.MethodGet, host, "", "text/html", false, http.StatusGone, "no-referrer")
}
