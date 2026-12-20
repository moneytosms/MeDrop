package compat

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEndpoint(t *testing.T) {
	u, h, p, e := endpoint("ssh://user@box/backups/one")
	if e != nil || u != "user" || h != "box" || p != "/backups/one" {
		t.Fatalf("%q %q %q %v", u, h, p, e)
	}
	for _, s := range []string{"ssh://-o@host/file", "ssh://u@-host/file", "ssh://u@host/a/../b", "ssh://u@host/a%3Bb", "ssh://u@host/x%20y", "ssh://u:secret@host/file", "ssh://u@host/file?q=1", "ssh://u@host:23/file"} {
		if _, _, _, e := endpoint(s); e == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

// Verify the adapter passes paths as distinct argv and never opts out of host-key checking.
func TestArguments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX test shell")
	}
	bins := t.TempDir()
	for _, bin := range []string{"scp", "rsync"} {
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bins, bin), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bins)
	src := filepath.Join(t.TempDir(), "name with spaces")
	var out bytes.Buffer
	dst := "ssh://tester@box/upload"
	if err := SCP(context.Background(), src, dst, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "StrictHostKeyChecking=yes\n--\n"+src+"\n"+"tester@box:/upload\n") {
		t.Fatalf("unexpected argv: %q", out.String())
	}
	out.Reset()
	if err := Rsync(context.Background(), src, dst, true, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--dry-run\n--\n"+src+"/\n"+"tester@box:/upload\n") || strings.Contains(out.String(), "--delete") {
		t.Fatalf("unexpected argv: %q", out.String())
	}
}
