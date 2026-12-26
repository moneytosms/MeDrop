package core

import (
	"os"
	"path/filepath"
	"testing"
)

// The engines here look for Tailscale devices. Give them a tailscale that
// fails, so a test never talks to the real devices of whoever runs it.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "no-tailscale")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tailscale"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		panic(err)
	}
	_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
