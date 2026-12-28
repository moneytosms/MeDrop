package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewerRelease(t *testing.T) {
	tag := "v1.10.0"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tag == "" {
			http.Error(w, "busy", http.StatusTooManyRequests)
			return
		}
		http.Redirect(w, r, releaseTagPath+tag, http.StatusFound)
	}))
	defer server.Close()
	old := latestReleaseURL
	latestReleaseURL = server.URL
	defer func() { latestReleaseURL = old }()
	for current, want := range map[string]string{"1.6.0": "1.10.0", "v1.9.9": "1.10.0", "1.10.0": "", "2.0.0": "", "0.1.0-dev": ""} {
		if got, err := newerRelease(context.Background(), current); err != nil || got != want {
			t.Fatalf("%s: %q %v, want %q", current, got, err, want)
		}
	}
	tag = "nightly"
	if got, err := newerRelease(context.Background(), "1.6.0"); err != nil || got != "" {
		t.Fatalf("odd tag offered: %q %v", got, err)
	}
	tag = ""
	if got, err := newerRelease(context.Background(), "1.6.0"); err == nil {
		t.Fatalf("a refused check passed for an answer: %q", got)
	}
}
