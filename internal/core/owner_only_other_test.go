//go:build !windows

package core

import (
	"os"
	"testing"
)

func ownerOnly(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("others may open it: %v", info.Mode())
	}
}
