package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const shareMenuMarker = "MeDrop user share menu v1"
const shareMenuDefaultInstanceID = "9b859b72-7995-4c8a-9b8b-608a8ed43b0e"

func shareMenuInstanceID(state string) string {
	if state == defaultState() {
		return shareMenuDefaultInstanceID
	}
	hash := sha256.Sum256([]byte(filepath.Clean(state)))
	return shareMenuDefaultInstanceID + "-" + fmt.Sprintf("%x", hash[:4])
}

type ShareMenuStatus struct {
	Supported bool `json:"supported"`
	Installed bool `json:"installed"`
}

func shareMenuPaths(goos, home string) ([]string, error) {
	if home == "" || !filepath.IsAbs(home) {
		return nil, errors.New("cannot determine the user home directory")
	}
	switch goos {
	case "darwin":
		return []string{filepath.Join(home, "Library", "Services", "MeDrop.workflow")}, nil
	case "windows":
		return []string{filepath.Join(home, "AppData", "Roaming", "Microsoft", "Windows", "SendTo", "MeDrop.lnk")}, nil
	case "linux":
		base := os.Getenv("XDG_DATA_HOME")
		if base == "" || !filepath.IsAbs(base) {
			base = filepath.Join(home, ".local", "share")
		}
		return []string{
			filepath.Join(base, "nautilus", "scripts", "Send with MeDrop"),
			filepath.Join(base, "kio", "servicemenus", "medrop-share.desktop"),
			filepath.Join(base, "applications", "medrop-share.desktop"),
		}, nil
	default:
		return nil, errors.New("share menu is not supported on this platform")
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func renderNautilusScript(exe string) []byte {
	return []byte("#!/bin/sh\n# " + shareMenuMarker + "\nexec " + shellQuote(exe) + " --share-selection -- \"$@\"\n")
}

func renderKDEService(exe string) []byte {
	return []byte("# " + shareMenuMarker + "\n[Desktop Entry]\nType=Service\nX-KDE-ServiceTypes=KonqPopupMenu/Plugin\nMimeType=all/all;inode/directory;\nActions=shareWithMeDrop;\n\n[Desktop Action shareWithMeDrop]\nName=Send with MeDrop\nIcon=applications-internet\nExec=" + desktopExecArg(exe) + " --share-selection -- %F\n")
}

func renderShareOpenWith(exe string) []byte {
	return []byte("[Desktop Entry]\nType=Application\nName=MeDrop\nComment=" + shareMenuMarker + "\nExec=" + desktopExecArg(exe) + " --share-selection -- %F\nTerminal=false\nNoDisplay=true\nMimeType=application/octet-stream;inode/directory;\n")
}

func renderQuickAction(exe string) ([]byte, []byte) {
	// In the background, or Finder shows the action as running until MeDrop quits.
	script := shellQuote(exe) + " --share-selection -- \"$@\" >/dev/null 2>&1 &"
	bundle := []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n<!-- " + shareMenuMarker + " -->\n<plist version=\"1.0\"><dict><key>CFBundleIdentifier</key><string>com.medrop.sharemenu</string><key>CFBundleName</key><string>MeDrop</string><key>CFBundlePackageType</key><string>XFC!</string><key>CFBundleVersion</key><string>1</string><key>NSServices</key><array><dict><key>NSMenuItem</key><dict><key>default</key><string>Send with MeDrop</string></dict><key>NSMessage</key><string>runWorkflowAsService</string><key>NSSendFileTypes</key><array><string>public.item</string></array><key>NSRequiredContext</key><dict><key>NSApplicationIdentifier</key><string>com.apple.finder</string></dict></dict></array></dict></plist>\n")
	var workflow bytes.Buffer
	workflow.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n<!-- " + shareMenuMarker + " -->\n<plist version=\"1.0\"><dict><key>actions</key><array><dict><key>action</key><dict><key>AMAccepts</key><dict><key>Container</key><string>List</string><key>Optional</key><false/><key>Types</key><array><string>com.apple.cocoa.path</string></array></dict><key>AMProvides</key><dict><key>Container</key><string>List</string><key>Types</key><array><string>com.apple.cocoa.path</string></array></dict><key>ActionBundlePath</key><string>/System/Library/Automator/Run Shell Script.action</string><key>ActionName</key><string>Run Shell Script</string><key>ActionParameters</key><dict><key>COMMAND_STRING</key><string>")
	_ = xml.EscapeText(&workflow, []byte(script))
	workflow.WriteString("</string><key>inputMethod</key><integer>1</integer><key>shell</key><string>/bin/sh</string></dict><key>AMActionVersion</key><string>1.0</string><key>BundleIdentifier</key><string>com.apple.RunShellScript</string><key>Class Name</key><string>RunShellScript</string><key>InputUUID</key><string>EC5B3A9E-45D8-4D79-9062-F2061FD7A483</string><key>OutputUUID</key><string>9747CA1B-80A7-4F52-A891-C03C77A4A3A5</string><key>UUID</key><string>AB275690-84DF-4798-83DF-7A80B26EAA11</string></dict></dict></array><key>AMApplicationBuild</key><string>521.1</string><key>AMApplicationVersion</key><string>2.10</string><key>AMDocumentVersion</key><string>2</string><key>connectors</key><dict></dict><key>workflowMetaData</key><dict><key>serviceApplicationBundleID</key><string></string><key>serviceInputTypeIdentifier</key><string>com.apple.Automator.fileSystemObject</string><key>serviceOutputTypeIdentifier</key><string>com.apple.Automator.nothing</string><key>serviceProcessesInput</key><integer>0</integer><key>workflowTypeIdentifier</key><string>com.apple.Automator.servicesMenu</string></dict></dict></plist>\n")
	return bundle, workflow.Bytes()
}

func shareMenuOwned(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if info.IsDir() {
		bundle := path
		for _, name := range []string{filepath.Join("Contents", "Info.plist"), filepath.Join("Contents", "Resources", "document.wflow")} {
			path = filepath.Join(bundle, name)
			info, err = os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return false
			}
			b, err := os.ReadFile(path)
			if err != nil || !bytes.Contains(b, []byte(shareMenuMarker)) {
				return false
			}
		}
		return true
	}
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	b, err := os.ReadFile(path)
	return err == nil && bytes.Contains(b, []byte(shareMenuMarker))
}

func (a *App) shareMenuLocation() ([]string, error) {
	home, err := a.homeDir()
	if err != nil {
		return nil, errors.New("cannot determine the user home directory")
	}
	paths, err := shareMenuPaths(desktopGOOS, home)
	if err != nil {
		return nil, err
	}
	return paths, nil
}

func (a *App) GetShareMenu() (ShareMenuStatus, error) {
	if desktopGOOS != "darwin" && desktopGOOS != "windows" && desktopGOOS != "linux" {
		return ShareMenuStatus{}, nil
	}
	paths, err := a.shareMenuLocation()
	if err != nil {
		return ShareMenuStatus{}, err
	}
	out := ShareMenuStatus{Supported: true}
	if desktopGOOS == "windows" {
		if _, err := os.Lstat(paths[0]); os.IsNotExist(err) {
			return out, nil
		} else if err != nil {
			return out, errors.New("could not inspect the share menu")
		}
		exe, err := appRestartExecutable()
		if err != nil {
			return out, errors.New("cannot determine the desktop executable path")
		}
		if err := runWindowsShareMenu(paths[0], exe, "check"); err != nil {
			return out, errors.New("a file not created by this app exists in the SendTo folder")
		}
		out.Installed = true
		return out, nil
	}
	for _, path := range paths {
		if shareMenuOwned(path) {
			out.Installed = true
			continue
		}
		if _, err := os.Lstat(path); err == nil {
			return ShareMenuStatus{}, fmt.Errorf("a file not created by this app exists at %s", path)
		} else if !os.IsNotExist(err) {
			return ShareMenuStatus{}, errors.New("could not inspect the share menu")
		}
	}
	return out, nil
}

func (a *App) setShareMenu(on bool) error {
	paths, err := a.shareMenuLocation()
	if err != nil {
		return err
	}
	if !on {
		if desktopGOOS == "windows" {
			exe, err := appRestartExecutable()
			if err != nil {
				return errors.New("cannot determine the desktop executable path")
			}
			if _, err := os.Lstat(paths[0]); os.IsNotExist(err) {
				return nil
			}
			return runWindowsShareMenu(paths[0], exe, "remove")
		}
		for _, path := range paths {
			if _, err := os.Lstat(path); os.IsNotExist(err) {
				continue
			} else if err != nil || !shareMenuOwned(path) {
				return errors.New("refusing to remove a share menu entry not created by this app")
			}
		}
		for _, path := range paths {
			if filepath.Ext(path) == ".workflow" {
				_ = os.Remove(filepath.Join(path, "Contents", "Resources", "document.wflow"))
				_ = os.Remove(filepath.Join(path, "Contents", "Resources"))
				_ = os.Remove(filepath.Join(path, "Contents", "Info.plist"))
				_ = os.Remove(filepath.Join(path, "Contents"))
				err = os.Remove(path)
			} else {
				err = os.Remove(path)
			}
			if err != nil && !os.IsNotExist(err) {
				return errors.New("could not remove the share menu")
			}
		}
		return nil
	}
	exe, err := appRestartExecutable()
	if err != nil {
		return errors.New("cannot determine the desktop executable path")
	}
	if validAutostartTarget(exe, nil) != nil {
		return errors.New("invalid desktop executable path")
	}
	for _, path := range paths {
		if _, err := os.Lstat(path); err == nil && !shareMenuOwned(path) {
			return errors.New("refusing to replace an existing share menu entry not created by this app")
		} else if err != nil && !os.IsNotExist(err) {
			return errors.New("could not inspect the share menu")
		}
	}
	if desktopGOOS == "windows" {
		return runWindowsShareMenu(paths[0], exe, "install")
	}
	for i, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return errors.New("could not prepare the share menu folder")
		}
		if desktopGOOS == "darwin" {
			info, workflow := renderQuickAction(exe)
			if err := os.MkdirAll(filepath.Join(path, "Contents", "Resources"), 0700); err != nil {
				return errors.New("could not prepare the Quick Action")
			}
			if err := writeShareMenuFile(filepath.Join(path, "Contents", "Info.plist"), info, 0600); err != nil {
				return err
			}
			if err := writeShareMenuFile(filepath.Join(path, "Contents", "Resources", "document.wflow"), workflow, 0600); err != nil {
				return err
			}
		} else {
			var content []byte
			switch i {
			case 0:
				content = renderNautilusScript(exe)
			case 1:
				content = renderKDEService(exe)
			default:
				content = renderShareOpenWith(exe)
			}
			mode := os.FileMode(0600)
			if i == 0 || i == 1 {
				mode = 0700
			}
			if err := writeShareMenuFile(path, content, mode); err != nil {
				return err
			}
		}
	}
	return nil
}

const shareMenuShortcutPS = `$ErrorActionPreference = 'Stop'
$path = $env:DEVICE_SHARE_MENU_PATH
$target = $env:DEVICE_SHARE_MENU_TARGET
$shell = New-Object -ComObject WScript.Shell
if (Test-Path -LiteralPath $path) {
  $old = $shell.CreateShortcut($path)
  $oldLeaf = Split-Path -Leaf $old.TargetPath
  $ours = ($old.TargetPath -ieq $target -or $oldLeaf -ieq 'device-share-desktop.exe')
  if (-not $ours -or $old.Arguments -ne '--share-selection --' -or $old.Description -ne 'MeDrop user share menu v1') { throw 'existing shortcut is not ours' }
  if ($env:DEVICE_SHARE_MENU_ACTION -eq 'remove') { Remove-Item -LiteralPath $path -Force; exit }
  if ($env:DEVICE_SHARE_MENU_ACTION -eq 'check') { exit }
}
if ($env:DEVICE_SHARE_MENU_ACTION -eq 'remove' -or $env:DEVICE_SHARE_MENU_ACTION -eq 'check') { exit }
New-Item -ItemType Directory -Force -Path (Split-Path -Parent $path) | Out-Null
$shortcut = $shell.CreateShortcut($path)
$shortcut.TargetPath = $target
$shortcut.Arguments = '--share-selection --'
$shortcut.Description = 'MeDrop user share menu v1'
$shortcut.WorkingDirectory = (Split-Path -Parent $target)
$shortcut.Save()`

// shareMenuOffFile remembers that the person switched the menu entry off.
const shareMenuOffFile = "share-menu-off"

// startShareMenu adds the right-click entry unless it was switched off, and
// points an existing one at the current program. A separate --state profile
// only refreshes, so test runs leave the real menus alone.
func (a *App) startShareMenu() {
	status, err := a.GetShareMenu()
	if err != nil || !status.Supported {
		return
	}
	if !status.Installed {
		if a.state != defaultState() {
			return
		}
		if _, err := os.Lstat(filepath.Join(a.state, shareMenuOffFile)); !os.IsNotExist(err) {
			return
		}
	}
	_ = a.SetShareMenu(true)
}

// SetShareMenu is the switch in Settings.
func (a *App) SetShareMenu(on bool) error {
	if err := a.setShareMenu(on); err != nil || a.state == "" {
		return err
	}
	off := filepath.Join(a.state, shareMenuOffFile)
	if on {
		if err := os.Remove(off); err != nil && !os.IsNotExist(err) {
			return errors.New("could not save that change")
		}
		return nil
	}
	if err := os.MkdirAll(a.state, 0700); err != nil {
		return errors.New("could not save that change")
	}
	if err := os.WriteFile(off, nil, 0600); err != nil {
		return errors.New("could not save that change")
	}
	return nil
}

func runWindowsShareMenu(path, exe, action string) error {
	if err := autostartRunner(commandPlan{Name: "powershell.exe", Args: []string{"-NoProfile", "-NonInteractive", "-Command", shareMenuShortcutPS}, Env: []string{
		"DEVICE_SHARE_MENU_PATH=" + path, "DEVICE_SHARE_MENU_TARGET=" + exe,
		"DEVICE_SHARE_MENU_ACTION=" + action,
	}}); err != nil {
		return errors.New("could not manage the SendTo shortcut")
	}
	return nil
}

func writeShareMenuFile(path string, content []byte, mode os.FileMode) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("refusing to replace a non-regular share menu entry")
		}
		existing, readErr := os.ReadFile(path)
		if readErr != nil || !bytes.Contains(existing, []byte(shareMenuMarker)) {
			return errors.New("refusing to replace a share menu entry not created by this app")
		}
	} else if !os.IsNotExist(err) {
		return errors.New("could not inspect the share menu entry")
	}
	if err := os.WriteFile(path, content, mode); err != nil {
		return errors.New("could not write the share menu")
	}
	return nil
}
