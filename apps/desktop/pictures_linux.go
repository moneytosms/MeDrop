//go:build linux

package main

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func init() {
	platformWallpaperPath = linuxWallpaperPath
}

func linuxWallpaperPath() string {
	// Omarchy leaves the GNOME setting at a stale default, so its own link wins.
	if home, err := os.UserHomeDir(); err == nil {
		omarchy := filepath.Join(home, ".config", "omarchy", "current", "background")
		if info, err := os.Stat(omarchy); err == nil && info.Mode().IsRegular() {
			return omarchy
		}
	}
	keys := []string{"picture-uri", "picture-uri-dark"}
	if out, err := exec.Command("gsettings", "get", "org.gnome.desktop.interface", "color-scheme").Output(); err == nil {
		if strings.Contains(string(out), "prefer-dark") {
			keys = []string{"picture-uri-dark", "picture-uri"}
		}
	}
	for _, key := range keys {
		out, err := exec.Command("gsettings", "get", "org.gnome.desktop.background", key).Output()
		if err != nil {
			continue
		}
		if path := parseGSettingsFileURI(string(out)); path != "" {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

func parseGSettingsFileURI(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "'\"")
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "file://") {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "file" {
			return ""
		}
		return u.Path
	}
	if filepath.IsAbs(s) {
		return s
	}
	return ""
}
