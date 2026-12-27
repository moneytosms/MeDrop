//go:build darwin

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDarwinVideoThumbnailUsesSafeNameTempDirAndTimeout(t *testing.T) {
	dir := t.TempDir()
	evilName := "-p; $(touch " + filepath.Join(dir, "pwned") + ") bad'name.mp4"
	videoPath := filepath.Join(dir, evilName)
	if err := os.WriteFile(videoPath, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(videoPath)
	if err != nil {
		t.Fatal(err)
	}
	wantPNG := makeTestPNG(t, 200, 100)
	pngFile := filepath.Join(dir, "sample.png")
	if err := os.WriteFile(pngFile, wantPNG, 0600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "marker")
	fake := filepath.Join(dir, "fake-qlmanage")
	script := `#!/bin/sh
out=""
in=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    *) in="$1"; shift ;;
  esac
done
printf '%s\n%s\n' "$out" "$(basename "$in")" > "$MEDROP_TEST_MARKER"
case "$MEDROP_TEST_MODE" in
  sleep) exec /bin/sleep 5 ;;
  empty) exit 0 ;;
  symlink) ln -s "$MEDROP_TEST_PNG" "$out/$(basename "$in").png" ;;
  *) cp "$MEDROP_TEST_PNG" "$out/$(basename "$in").png" ;;
esac
`
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	old := qlmanagePath
	qlmanagePath = fake
	defer func() { qlmanagePath = old }()
	t.Setenv("MEDROP_TEST_PNG", pngFile)
	t.Setenv("MEDROP_TEST_MARKER", marker)

	readMarker := func(t *testing.T) (outDir, base string) {
		t.Helper()
		raw, err := os.ReadFile(marker)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 2 {
			t.Fatalf("unexpected marker: %q", string(raw))
		}
		return lines[0], lines[1]
	}

	// Success: safe input name, valid PNG returned, temp dir removed, no shell injection.
	t.Setenv("MEDROP_TEST_MODE", "ok")
	got, err := darwinVideoThumbnail(context.Background(), videoPath, ".mp4", info)
	if err != nil || !bytes.Equal(got, wantPNG) {
		t.Fatalf("expected png output, got len=%d err=%v", len(got), err)
	}
	outDir, base := readMarker(t)
	if base != "input.mp4" {
		t.Fatalf("untrusted filename leaked to qlmanage: %q", base)
	}
	if _, err := os.Stat(filepath.Dir(outDir)); !os.IsNotExist(err) {
		t.Fatalf("temp dir not removed: %s", filepath.Dir(outDir))
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); !os.IsNotExist(err) {
		t.Fatal("untrusted filename executed")
	}
	if encoded := encodeThumbnail(bytes.NewReader(got)); !strings.HasPrefix(encoded, "data:image/jpeg;base64,") {
		t.Fatalf("expected jpeg data url, got %.40q", encoded)
	}

	// Empty output, symlink output, and timeout all fail and remove temp dir.
	for _, mode := range []string{"empty", "symlink", "sleep"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MEDROP_TEST_MODE", mode)
			_ = os.Remove(marker)
			ctx := context.Background()
			if mode == "sleep" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			if _, err := darwinVideoThumbnail(ctx, videoPath, ".mp4", info); err == nil {
				t.Fatalf("%s: expected error", mode)
			}
			outDir, _ := readMarker(t)
			if _, err := os.Stat(filepath.Dir(outDir)); !os.IsNotExist(err) {
				t.Fatalf("%s: temp dir not removed: %s", mode, filepath.Dir(outDir))
			}
		})
	}

	// Unsupported extension rejected before launching anything.
	_ = os.Remove(marker)
	if _, err := darwinVideoThumbnail(context.Background(), videoPath, ".avi", info); err == nil {
		t.Fatal("expected error for unsupported extension")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("qlmanage invoked for unsupported extension")
	}
}
