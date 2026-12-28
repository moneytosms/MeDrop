package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRefreshAutostartTouchesOnlyItsOwnEntry(t *testing.T) {
	old := desktopGOOS
	defer func() { desktopGOOS = old }()
	desktopGOOS = "darwin"
	a := &App{state: filepath.Join(t.TempDir(), "state"), home: t.TempDir()}
	path, _ := autostartPath("darwin", a.home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	exe, args, err := a.autostartTarget()
	if err != nil {
		t.Fatal(err)
	}
	current, _ := renderLaunchAgent(exe, args)
	before, _ := renderLaunchAgent(exe, args[:len(args)-1]) // without --background
	other, _ := renderLaunchAgent("/Applications/Other.app/Contents/MacOS/MeDrop", args[:len(args)-1])
	for name, c := range map[string]struct{ had, want []byte }{"own": {before, current}, "other copy": {other, other}} {
		if err := os.WriteFile(path, c.had, 0600); err != nil {
			t.Fatal(err)
		}
		a.refreshAutostart()
		if got, err := os.ReadFile(path); err != nil || string(got) != string(c.want) {
			t.Fatalf("%s: %s %v", name, got, err)
		}
	}
}
