package discovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTailscaleCandidatesAreHints(t *testing.T) {
	candidates, err := parseTailscale([]byte(`{"BackendState":"Running","Peer":{
  "first":{"HostName":"Laptop","Online":true,"TailscaleIPs":["100.64.23.9","fd7a:115c:a1e0::9","8.8.8.8","127.0.0.1"]},
  "offline":{"HostName":"Other","Online":false,"TailscaleIPs":["100.65.0.23"]}}}`), 41999)
	if err != nil || len(candidates) != 2 || candidates[0].Address != "100.64.23.9:41999" || candidates[1].Address != "[fd7a:115c:a1e0::9]:41999" {
		t.Fatalf("candidates=%v err=%v", candidates, err)
	}
}

func TestInventoryMaximumResponseAndLegacyAddressSelection(t *testing.T) {
	var raw strings.Builder
	raw.WriteString(`{"BackendState":"Running","Peer":{`)
	for i := 0; i < 520; i++ {
		if i != 0 {
			raw.WriteByte(',')
		}
		fmt.Fprintf(&raw, `"%03d":{"HostName":"%s","Online":true,"TailscaleIPs":["fd7a:115c:a1e0:1111:2222:3333:4444:%x","fd7a:115c:a1e0:2111:2222:3333:4444:%x","fd7a:115c:a1e0:3111:2222:3333:4444:%x"]}`,
			i, strings.Repeat("n", 48), i+0x1000, i+0x1000, i+0x1000)
	}
	raw.WriteString(`}}`)
	got, err := parseTailscaleDevices([]byte(raw.String()), 65535)
	if err != nil || len(got) != 512 {
		t.Fatalf("inventory size %d: %v", len(got), err)
	}
	for _, c := range got {
		if len(c.AlternateAddresses) != 2 {
			t.Fatal("lost alternate addresses")
		}
	}
	body, err := json.Marshal(TailscaleInventory{Available: true, Candidates: got})
	if err != nil || len(body) > 256<<10 {
		t.Fatalf("inventory exceeds bounded client: %d, %v", len(body), err)
	}
	single := []byte(`{"BackendState":"Running","Peer":{"p":{"HostName":"Laptop","Online":true,"TailscaleIPs":["100.64.0.1","100.64.0.2","100.64.0.3","100.64.0.4"]}}}`)
	flat, err := parseTailscale(single, 49821)
	if err != nil || len(flat) != 4 {
		t.Fatalf("legacy flattened list changed: %+v %v", flat, err)
	}
}

func TestTailscaleInstalledBinaryFallback(t *testing.T) {
	installed := tailscaleInstalledPaths("darwin", func(string) string { return "" })
	if !slices.Contains(installed, "/opt/homebrew/bin/tailscale") {
		t.Fatal("Apple Silicon Homebrew path missing")
	}
	var tried []string
	got, err := resolveTailscaleBinary(func(path string) (string, error) {
		tried = append(tried, path)
		if path == "/opt/homebrew/bin/tailscale" {
			return path, nil
		}
		return "", exec.ErrNotFound
	}, installed)
	if err != nil || got != "/opt/homebrew/bin/tailscale" || len(tried) != 4 || tried[0] != "tailscale" {
		t.Fatalf("got %q; attempted %v; err %v", got, tried, err)
	}
	tried = nil
	_, err = resolveTailscaleBinary(func(path string) (string, error) {
		tried = append(tried, path)
		return "./tailscale", exec.ErrDot
	}, installed)
	if !errors.Is(err, exec.ErrDot) || len(tried) != 1 {
		t.Fatalf("unsafe relative CLI: %v %v", tried, err)
	}
	got, err = resolveTailscaleBinary(func(path string) (string, error) {
		return "/known/path/tailscale", nil
	}, installed)
	if err != nil || got != "/known/path/tailscale" {
		t.Fatalf("PATH preference: %s %v", got, err)
	}
}

func TestTailscaleWindowsProgramFilesFallback(t *testing.T) {
	// Build paths using the host separator for portable execution; on a Windows
	// runner these are actual drive-absolute names, not POSIX approximations.
	first := filepath.Join(t.TempDir(), "Program Files")
	second := filepath.Join(t.TempDir(), "Program Files (x86)")
	env := map[string]string{
		"ProgramW6432":      first,
		"ProgramFiles":      first,
		"ProgramFiles(x86)": second,
	}
	got := tailscaleInstalledPaths("windows", func(key string) string { return env[key] })
	want := []string{filepath.Join(first, "Tailscale", "tailscale.exe"), filepath.Join(second, "Tailscale", "tailscale.exe")}
	if !slices.Equal(got, want) {
		t.Fatalf("installed paths %v, want %v", got, want)
	}
	got = tailscaleInstalledPaths("windows", func(string) string { return "relative" })
	if len(got) != 0 {
		t.Fatalf("relative program files accepted: %v", got)
	}
}

func TestParseTailscaleSnapshotIncludesOfflineAndOS(t *testing.T) {
	raw := []byte(`{"BackendState":"Running","Peer":{
		"z-off":{"HostName":"Old iPad","OS":"iOS","Online":false,"TailscaleIPs":["100.64.0.10"]},
		"a-off":{"HostName":"Android Phone","OS":"android","Online":false,"TailscaleIPs":["100.64.0.11"]},
		"b-on":{"HostName":"Work's MacBook","OS":"macOS","Online":true,"TailscaleIPs":["100.64.0.12","fd7a:115c:a1e0::12"]},
		"a-on":{"HostName":"alpha","OS":"linux","Online":true,"TailscaleIPs":["100.64.0.13"]},
		"bad-os":{"HostName":"weird","OS":"bad/os name!","Online":true,"TailscaleIPs":["100.64.0.14"]}
	}}`)
	snap, err := parseTailscaleSnapshot(raw, 49821)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Candidates) != 3 {
		t.Fatalf("expected 3 online candidates, got %+v", snap.Candidates)
	}
	if len(snap.Devices) != 5 {
		t.Fatalf("expected 5 devices including offline, got %+v", snap.Devices)
	}
	// Online first, then by lowercased name.
	wantOrder := []struct {
		name   string
		os     string
		online bool
	}{
		{"alpha", "linux", true},
		{"weird", "", true},
		{"Work's MacBook", "macos", true},
		{"Android Phone", "android", false},
		{"Old iPad", "ios", false},
	}
	for i, w := range wantOrder {
		d := snap.Devices[i]
		if d.Name != w.name || d.OS != w.os || d.Online != w.online {
			t.Fatalf("device[%d] = %+v, want %+v", i, d, w)
		}
	}
	// Existing parseTailscaleDevices stays online-only.
	onlyOnline, err := parseTailscaleDevices(raw, 49821)
	if err != nil || len(onlyOnline) != 3 {
		t.Fatalf("parseTailscaleDevices changed: %+v err=%v", onlyOnline, err)
	}
}
