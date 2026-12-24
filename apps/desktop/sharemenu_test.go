package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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
		for name, content := range map[string][]byte{"Info.plist": plist, "document.wflow": workflow} {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, content, 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("plutil", "-lint", path).CombinedOutput(); err != nil {
				t.Fatalf("plutil -lint %s: %v: %s", name, err, out)
			}
		}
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
