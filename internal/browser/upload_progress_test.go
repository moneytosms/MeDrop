package browser

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUploadProgressScriptIsLimitedToTheNativeForm(t *testing.T) {
	upload := httptest.NewRecorder()
	renderPage(upload, true, "", 0, time.Time{})
	sum := sha256.Sum256([]byte(uploadProgressJS))
	policy := upload.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "script-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") ||
		!strings.Contains(policy, "form-action 'self'") || strings.Contains(policy, "unsafe-inline") {
		t.Fatal("upload script lacks a narrow CSP hash")
	}
	body := upload.Body.String()
	for _, want := range []string{`method="post" enctype="multipart/form-data"`, `name="file" type="file" required`, `role="status"`, "<script>" + uploadProgressJS + "</script>"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, state := range []string{"received", "used", "busy", "storage", "invalid", "too-large-or-interrupted"} {
		result := httptest.NewRecorder()
		renderUploadResult(result, time.Time{}, 400, state)
		if strings.Contains(result.Header().Get("Content-Security-Policy"), "script-src") || strings.Contains(result.Body.String(), uploadProgressJS) {
			t.Fatalf("unexpected upload script after %s", state)
		}
	}
}
