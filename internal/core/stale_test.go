package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplacedProgramIsStale(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared")
	if err := os.WriteFile(path, []byte("one"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := startedFrom(path, nil)
	if p.replaced() {
		t.Fatal("unchanged program reported as replaced")
	}
	if err := os.WriteFile(path, []byte("newer"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !p.replaced() {
		t.Fatal("new program not noticed")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if p.replaced() {
		t.Fatal("a removed program has nothing newer to start")
	}
}
