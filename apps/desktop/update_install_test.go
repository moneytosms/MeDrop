package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestUpdateTargetOnlyWhereItCanBeReplaced(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "MeDrop.app", "Contents", "MacOS", "MeDrop")
	if got, err := updateTargetFrom("darwin", exe, "", ""); err != nil || got != filepath.Join(dir, "MeDrop.app") {
		t.Fatal(got, err)
	}
	for _, bad := range []string{
		"/Volumes/MeDrop/MeDrop.app/Contents/MacOS/MeDrop",
		filepath.Join(dir, "missing", "MeDrop.app", "Contents", "MacOS", "MeDrop"),
		filepath.Join(dir, "build", "bin", "a", "medrop"),
	} {
		if got, err := updateTargetFrom("darwin", bad, "", ""); err == nil {
			t.Fatal(bad, got)
		}
	}
	if _, err := updateTargetFrom("linux", filepath.Join(dir, "medrop"), "", ""); err == nil {
		t.Fatal("a plain Linux copy was accepted")
	}
	if _, err := updateTargetFrom("windows", filepath.Join(dir, "MeDrop.exe"), "", ""); err == nil {
		t.Fatal("a portable Windows copy was accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, "uninstall.exe"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := updateTargetFrom("windows", filepath.Join(dir, "MeDrop.exe"), "", ""); err != nil || got != dir {
		t.Fatal(got, err)
	}
}

func TestUpdateWaitsForASend(t *testing.T) {
	if !sendingNow(json.RawMessage(`{"sending":[{"state":"done"},{"state":"sending"}]}`)) {
		t.Fatal("a running send was missed")
	}
	if sendingNow(json.RawMessage(`{"sending":[{"state":"waiting"}]}`)) {
		t.Fatal("a send to a device that is away blocks updates")
	}
}

func TestSwapInPutsTheOldOneBack(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	write := func(name string) {
		if err := os.WriteFile(at(name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string { raw, _ := os.ReadFile(at(name)); return string(raw) }
	write("app")
	if err := swapIn(at("app"), at("missing"), at("keep")); err == nil || read("app") != "app" {
		t.Fatal("old version lost", err)
	}
	write("fresh")
	if err := swapIn(at("app"), at("fresh"), at("keep")); err != nil || read("app") != "fresh" || read("keep") != "app" {
		t.Fatal("not swapped", err)
	}
}

func TestInstallAppImageReplacesOnlyWithAProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("AppImages are for Linux")
	}
	dir := t.TempDir()
	image, download := filepath.Join(dir, "MeDrop.AppImage"), filepath.Join(t.TempDir(), "new")
	put := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(image, "old")
	put(download, "<html>")
	if _, err := installAppImage(image, download); err == nil {
		t.Fatal("a web page was installed")
	}
	if raw, _ := os.ReadFile(image); string(raw) != "old" {
		t.Fatal("old version lost")
	}
	put(download, "\x7fELF new")
	if _, err := installAppImage(image, download); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(image)
	if raw, _ := os.ReadFile(image); err != nil || string(raw) != "\x7fELF new" || info.Mode().Perm() != 0755 {
		t.Fatal("not replaced", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatal("left something behind", left)
	}
}
