package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestShareMenuRenderEscapesPathForEachFormat(t *testing.T) {
	exe := `/Applications/MeDrop's Build/MeDrop "Preview".app/Contents/MacOS/device-share-desktop`
	sh := renderNautilusScript(exe)
	if !strings.Contains(string(sh), `'/Applications/MeDrop'\''s Build/MeDrop "Preview".app/Contents/MacOS/device-share-desktop'`) {
		t.Fatalf("shell path was not quoted: %s", sh)
	}
	kde := string(renderKDEService(exe))
	if !strings.Contains(kde, `Exec="/Applications/MeDrop's Build/MeDrop \"Preview\".app/Contents/MacOS/device-share-desktop" --share-selection -- %F`) {
		t.Fatalf("desktop Exec path was not quoted: %s", kde)
	}
	plist, workflow := renderQuickAction(exe)
	if !strings.Contains(string(workflow), `MeDrop&#39;\&#39;&#39;s Build`) || !strings.Contains(string(workflow), "--share-selection --") {
		t.Fatalf("Quick Action script was not shell escaped: %s", workflow)
	}
	if runtime.GOOS == "darwin" {
		if !strings.Contains(string(plist), "<key>NSServices</key>") || !strings.Contains(string(plist), "runWorkflowAsService") || !strings.Contains(string(plist), "public.item") || !strings.Contains(string(plist), "com.apple.finder") {
			t.Fatalf("Finder service declaration missing: %s", plist)
		}
		for name, content := range map[string][]byte{"Info.plist": plist, "document.wflow": workflow} {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, content, 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("plutil", "-lint", path).CombinedOutput(); err != nil {
				t.Fatalf("plutil -lint %s: %v: %s", name, err, out)
			}
		}
		kde := string(renderKDEService(exe))
		if !strings.Contains(kde, "MimeType=all/all;inode/directory;\n") {
			t.Fatalf("Dolphin folder MIME missing: %s", kde)
		}
	}
}

func TestDarwinShareMenuRoundTripTemporaryHome(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	oldOS := desktopGOOS
	desktopGOOS = "darwin"
	defer func() { desktopGOOS = oldOS }()
	home := t.TempDir()
	a := &App{home: home}
	path := filepath.Join(home, "Library", "Services", "MeDrop.workflow")
	if err := a.SetShareMenu(true); err != nil {
		t.Fatal(err)
	}
	status, err := a.GetShareMenu()
	if err != nil || !status.Installed {
		t.Fatalf("installed: %#v %v", status, err)
	}
	if err := a.SetShareMenu(true); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if err := a.SetShareMenu(false); err != nil {
		t.Fatalf("remove: %v", err)
	}
	status, err = a.GetShareMenu()
	if err != nil || status.Installed {
		t.Fatalf("removed: %#v %v", status, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "Contents"), 0700); err != nil {
		t.Fatal(err)
	}
	foreign := []byte("foreign workflow")
	info := filepath.Join(path, "Contents", "Info.plist")
	if err := os.WriteFile(info, foreign, 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.SetShareMenu(true); err == nil {
		t.Fatal("expected foreign workflow refusal")
	}
	got, err := os.ReadFile(info)
	if err != nil || string(got) != string(foreign) {
		t.Fatalf("foreign workflow changed: %q, %v", got, err)
	}
}

func TestDarwinQuickActionRunsSelectionArguments(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	automator, err := exec.LookPath("automator")
	if err != nil {
		t.Skip("automator unavailable")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "MeDrop 'quoted' \"app\"")
	record := filepath.Join(dir, "arguments.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + shellQuote(record) + "\n"
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, workflow := renderQuickAction(exe)
	workflowPath := filepath.Join(dir, "Quick Action.workflow")
	if err := os.MkdirAll(filepath.Join(workflowPath, "Contents", "Resources"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workflowPath, "Contents", "Resources", "document.wflow"), workflow, 0600); err != nil {
		t.Fatal(err)
	}
	selection := filepath.Join(dir, "file 'quoted' \"selection\".txt")
	if err := os.WriteFile(selection, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(automator, "-i", selection, workflowPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("automator: %v: %s", err, out)
	}
	want := "--share-selection\n--\n" + selection + "\n"
	var got []byte
	for deadline := time.Now().Add(10 * time.Second); string(got) != want && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		got, _ = os.ReadFile(record)
	}
	if string(got) != want {
		t.Fatalf("script argv = %q, want %q", got, want)
	}
}

func TestShareMenuInstallAndRemoveUseTemporaryHome(t *testing.T) {
	oldOS := desktopGOOS
	defer func() { desktopGOOS = oldOS }()
	oldXDG, hadXDG := os.LookupEnv("XDG_DATA_HOME")
	defer func() {
		if hadXDG {
			_ = os.Setenv("XDG_DATA_HOME", oldXDG)
		} else {
			_ = os.Unsetenv("XDG_DATA_HOME")
		}
	}()
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg data")
	if err := os.Setenv("XDG_DATA_HOME", xdg); err != nil {
		t.Fatal(err)
	}
	desktopGOOS = "linux"
	a := &App{home: home}
	status, err := a.GetShareMenu()
	if err != nil || !status.Supported || status.Installed {
		t.Fatalf("initial status: %#v, %v", status, err)
	}
	if err := a.SetShareMenu(true); err != nil {
		t.Fatal(err)
	}
	status, err = a.GetShareMenu()
	if err != nil || !status.Installed {
		t.Fatalf("installed status: %#v, %v", status, err)
	}
	paths, _ := shareMenuPaths("linux", home)
	for _, path := range paths {
		if !shareMenuOwned(path) {
			t.Fatalf("not marked owned: %s", path)
		}
	}
	info, err := os.Stat(paths[1])
	if err != nil || info.Mode().Perm()&0100 == 0 {
		t.Fatalf("Dolphin entry is not executable: %#v %v", info, err)
	}
	kde, err := os.ReadFile(paths[1])
	if err != nil || !strings.Contains(string(kde), "MimeType=all/all;inode/directory;") {
		t.Fatalf("Dolphin folder MIME missing: %s %v", kde, err)
	}
	if err := a.SetShareMenu(false); err != nil {
		t.Fatal(err)
	}
	status, err = a.GetShareMenu()
	if err != nil || status.Installed {
		t.Fatalf("removed status: %#v, %v", status, err)
	}
}

func TestShareMenuRefusesExistingUserFile(t *testing.T) {
	oldOS := desktopGOOS
	defer func() { desktopGOOS = oldOS }()
	oldXDG, hadXDG := os.LookupEnv("XDG_DATA_HOME")
	defer func() {
		if hadXDG {
			_ = os.Setenv("XDG_DATA_HOME", oldXDG)
		} else {
			_ = os.Unsetenv("XDG_DATA_HOME")
		}
	}()
	home := t.TempDir()
	_ = os.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	desktopGOOS = "linux"
	paths, _ := shareMenuPaths("linux", home)
	if err := os.MkdirAll(filepath.Dir(paths[0]), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths[0], []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (&App{home: home}).SetShareMenu(true); err == nil {
		t.Fatal("expected refusal")
	}
	got, err := os.ReadFile(paths[0])
	if err != nil || string(got) != "keep me" {
		t.Fatalf("existing file changed: %q, %v", got, err)
	}
}

func TestSecondInstanceSelectionUsesShareSelectionParser(t *testing.T) {
	file := filepath.Join(t.TempDir(), "quoted selection.txt")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	paths, err := parseSecondInstanceSelection([]string{"--share-selection", "--", file})
	if err != nil || len(paths) != 1 || paths[0] != file {
		t.Fatalf("selection: %v, %v", paths, err)
	}
	if _, err := parseSecondInstanceSelection([]string{"--share-selection", "--", filepath.Join(filepath.Dir(file), "missing")}); err == nil {
		t.Fatal("expected same validation as first launch")
	}
}

func TestShareMenuInstanceIDIsolatedByState(t *testing.T) {
	defaultID := shareMenuInstanceID(defaultState())
	if defaultID != shareMenuDefaultInstanceID {
		t.Fatalf("default ID = %q", defaultID)
	}
	one := shareMenuInstanceID(filepath.Join("/tmp", "state one"))
	two := shareMenuInstanceID(filepath.Join("/tmp", "state two"))
	if one == two || one == defaultID || two == defaultID {
		t.Fatalf("IDs not isolated: %q %q %q", defaultID, one, two)
	}
}

func TestShareMenuStartRefreshesOwnedEntry(t *testing.T) {
	oldOS := desktopGOOS
	defer func() { desktopGOOS = oldOS }()
	oldXDG, hadXDG := os.LookupEnv("XDG_DATA_HOME")
	defer func() {
		if hadXDG {
			_ = os.Setenv("XDG_DATA_HOME", oldXDG)
		} else {
			_ = os.Unsetenv("XDG_DATA_HOME")
		}
	}()
	home := t.TempDir()
	_ = os.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	desktopGOOS = "linux"
	a := &App{home: home}
	paths, _ := shareMenuPaths("linux", home)
	a.startShareMenu()
	if _, err := os.Lstat(paths[0]); !os.IsNotExist(err) {
		t.Fatalf("created share menu when none existed: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(paths[0]), 0700); err != nil {
		t.Fatal(err)
	}
	oldEntry := "#!/bin/sh\n# " + shareMenuMarker + "\nexec '/old/device-share-desktop' --share-selection -- \"$@\"\n"
	if err := os.WriteFile(paths[0], []byte(oldEntry), 0700); err != nil {
		t.Fatal(err)
	}
	a.startShareMenu()
	exe, err := appRestartExecutable()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), shellQuote(exe)) || strings.Contains(string(got), "/old/device-share-desktop") {
		t.Fatalf("owned entry was not refreshed to %q: %s", exe, got)
	}
}

func TestShareMenuIsOnUntilSwitchedOff(t *testing.T) {
	old := desktopGOOS
	defer func() { desktopGOOS = old }()
	desktopGOOS = "darwin"
	t.Setenv("HOME", t.TempDir())
	a := &App{state: defaultState(), home: t.TempDir()}
	installed := func() bool {
		status, err := a.GetShareMenu()
		if err != nil {
			t.Fatal(err)
		}
		return status.Installed
	}
	a.startShareMenu()
	if !installed() {
		t.Fatal("not added by default")
	}
	if err := a.SetShareMenu(false); err != nil {
		t.Fatal(err)
	}
	a.startShareMenu()
	if installed() {
		t.Fatal("came back after being switched off")
	}
	other := &App{state: t.TempDir(), home: t.TempDir()}
	other.startShareMenu()
	if status, _ := other.GetShareMenu(); status.Installed {
		t.Fatal("a separate profile added an entry")
	}
}
