package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowserShareRichLoopback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	file := filepath.Join(t.TempDir(), "example.txt")
	if err := os.WriteFile(file, []byte("file bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	r, w := io.Pipe()
	defer r.Close()
	finished := make(chan error, 1)
	go func() {
		finished <- browserShare(ctx, []string{"--text", "-", "--url", "https://example.org/docs", file},
			strings.NewReader("<b>literal</b> text"), w, io.Discard)
		_ = w.Close()
	}()
	reader := bufio.NewReader(r)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read share link: %v", err)
	}
	preview := strings.TrimSpace(line)
	u, err := url.Parse(preview)
	if err != nil || u.Scheme != "http" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
		t.Fatalf("require a loopback preview, got %q", preview)
	}
	get := func(path string) (string, http.Header) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "GET", path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("GET status %d: %v", res.StatusCode, err)
		}
		return string(b), res.Header
	}
	page, headers := get(preview)
	if !strings.Contains(page, "&lt;b&gt;literal&lt;/b&gt; text") ||
		!strings.Contains(page, "https://example.org/docs") || headers.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing literal text, link, or no-referrer")
	}
	body, _ := get(preview + "?download=1")
	if body != "file bytes" {
		t.Fatal("optional file changed")
	}
	cancel()
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestBrowserShareInvalidOptionsPublishNothing(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		input string
	}{
		{},
		{args: []string{"--url", "javascript:void(0)"}},
		{args: []string{"--text", "-"}, input: strings.Repeat("x", 65537)},
		{args: []string{"--text", "-"}},
		{args: []string{"--text", "hello", "--qr", "file.png"}},
		{args: []string{"--text", "hello", "file1", "file2"}},
	} {
		var out strings.Builder
		err := browserShare(context.Background(), tc.args, strings.NewReader(tc.input), &out, io.Discard)
		if err == nil || out.Len() != 0 {
			t.Errorf("%v: should fail without publishing a capability", tc.args)
		}
	}
}
