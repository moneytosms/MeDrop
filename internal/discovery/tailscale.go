package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const maxMeshStatus = 2 << 20

// DefaultTailscalePeerPort is a hint; Tailscale does not announce app ports.
const DefaultTailscalePeerPort = 49821

// TailscaleInventory contains unverified endpoint hints, never paired identities.
type TailscaleInventory struct {
	Available  bool                 `json:"available"`
	Candidates []TailscaleCandidate `json:"candidates"`
	Message    string               `json:"message"`
}

// TailscaleCandidate groups a single device's suggested endpoints without
// publishing any Tailscale node keys or treating a device name as identity.
type TailscaleCandidate struct {
	Candidate
	AlternateAddresses []string `json:"alternate_addresses,omitempty"`
}

// TailscaleDevice is an unverified display entry from the local Tailscale CLI.
// Offline entries are included for status only and must not be dialed.
type TailscaleDevice struct {
	Name    string
	OS      string
	Online  bool
	Address string
	All     []string
}

// TailscaleSnapshot holds both online candidates and the full device list
// (including offline devices and OS) parsed from one CLI call.
type TailscaleSnapshot struct {
	Candidates []TailscaleCandidate
	Devices    []TailscaleDevice
}

// Tailscale asks the locally installed, user-selected CLI for its candidate
// addresses. It never makes them trusted or dials any candidate.
func Tailscale(ctx context.Context, port int) ([]Candidate, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("invalid peer port")
	}
	raw, err := tailscaleStatus(ctx)
	if err != nil {
		return nil, err
	}
	return parseTailscale(raw, port)
}

// TailscaleDevices collects one display entry per peer from the local CLI.
func TailscaleDevices(ctx context.Context, port int) ([]TailscaleCandidate, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("invalid peer port")
	}
	raw, err := tailscaleStatus(ctx)
	if err != nil {
		return nil, err
	}
	return parseTailscaleDevices(raw, port)
}

// TailscaleStatus collects online candidates and the full device list from one
// CLI call.
func TailscaleStatus(ctx context.Context, port int) (TailscaleSnapshot, error) {
	if port < 1 || port > 65535 {
		return TailscaleSnapshot{}, errors.New("invalid peer port")
	}
	raw, err := tailscaleStatus(ctx)
	if err != nil {
		return TailscaleSnapshot{}, err
	}
	return parseTailscaleSnapshot(raw, port)
}

func tailscaleStatus(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	binary, err := tailscaleBinary()
	if err != nil {
		return nil, errors.New("local Tailscale CLI unavailable")
	}
	c := exec.CommandContext(ctx, binary, "status", "--json")
	if runtime.GOOS == "darwin" {
		c.Env = append(os.Environ(), "TAILSCALE_BE_CLI=1")
	}
	c.WaitDelay = 200 * time.Millisecond
	b := limitedBuffer{left: maxMeshStatus}
	c.Stdout = &b
	c.Stderr = io.Discard
	if e := c.Run(); e != nil {
		return nil, errors.New("local Tailscale status unavailable or exceeded its limits")
	}
	return b.Bytes(), nil
}

// GUI-launched processes may not inherit the user's shell PATH. Look in
// conventional installed locations without shell expansion or starting a VPN.
func tailscaleBinary() (string, error) {
	return resolveTailscaleBinary(exec.LookPath, tailscaleInstalledPaths(runtime.GOOS, os.Getenv))
}

func resolveTailscaleBinary(lookup func(string) (string, error), installed []string) (string, error) {
	if path, err := lookup("tailscale"); err == nil {
		return path, nil
	} else if errors.Is(err, exec.ErrDot) {
		// Do not silently work around an unsafe working-directory executable.
		return "", err
	}
	for _, path := range installed {
		if resolved, err := lookup(path); err == nil {
			return resolved, nil
		}
	}
	return "", exec.ErrNotFound
}

func tailscaleInstalledPaths(platform string, getenv func(string) string) []string {
	switch platform {
	case "darwin":
		return []string{
			"/usr/local/bin/tailscale",
			"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
			"/opt/homebrew/bin/tailscale",
		}
	case "windows":
		var paths []string
		// ProgramW6432 also covers a 32-bit client on a 64-bit system.
		for _, key := range []string{"ProgramW6432", "ProgramFiles", "ProgramFiles(x86)"} {
			root := getenv(key)
			if !filepath.IsAbs(root) {
				continue
			}
			path := filepath.Join(root, "Tailscale", "tailscale.exe")
			if !containsPath(paths, path) {
				paths = append(paths, path)
			}
		}
		return paths
	default:
		return nil
	}
}

func containsPath(paths []string, path string) bool {
	for _, existing := range paths {
		if strings.EqualFold(existing, path) {
			return true
		}
	}
	return false
}

type limitedBuffer struct {
	bytes.Buffer
	left int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.left {
		return 0, errors.New("mesh status output too large")
	}
	b.left -= len(p)
	return b.Buffer.Write(p)
}
func parseTailscale(raw []byte, port int) ([]Candidate, error) {
	devices, err := parseTailscaleStatus(raw, port, false)
	if err != nil {
		return nil, err
	}
	out := []Candidate{}
	for _, device := range devices {
		out = append(out, device.Candidate)
		for _, address := range device.AlternateAddresses {
			out = append(out, Candidate{device.Name, address})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Address < out[j].Address
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 512 {
		out = out[:512]
	}
	return out, nil
}

func parseTailscaleDevices(raw []byte, port int) ([]TailscaleCandidate, error) {
	return parseTailscaleStatus(raw, port, true)
}

func parseTailscaleSnapshot(raw []byte, port int) (TailscaleSnapshot, error) {
	candidates, devices, err := parseTailscaleFull(raw, port, true)
	if err != nil {
		return TailscaleSnapshot{}, err
	}
	return TailscaleSnapshot{Candidates: candidates, Devices: devices}, nil
}

func parseTailscaleStatus(raw []byte, port int, boundedDeviceHints bool) ([]TailscaleCandidate, error) {
	candidates, _, err := parseTailscaleFull(raw, port, boundedDeviceHints)
	return candidates, err
}

func normalizeTailscaleOS(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || len(s) > 24 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return ""
		}
	}
	return s
}

func parseTailscaleFull(raw []byte, port int, boundedDeviceHints bool) ([]TailscaleCandidate, []TailscaleDevice, error) {
	if len(raw) > maxMeshStatus || port < 1 || port > 65535 {
		return nil, nil, errors.New("invalid mesh status or port")
	}
	var status struct {
		BackendState string
		Peer         map[string]struct {
			HostName     string
			OS           string
			Online       bool
			TailscaleIPs []string
		}
	}
	if json.Unmarshal(raw, &status) != nil || status.BackendState != "Running" {
		return nil, nil, errors.New("local mesh is not running or status is invalid")
	}
	out := []TailscaleCandidate{}
	devices := []TailscaleDevice{}
	seen := map[netip.Addr]bool{}
	seenDevices := map[netip.Addr]bool{}
	keys := make([]string, 0, len(status.Peer))
	for key := range status.Peer {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		peer := status.Peer[key]
		host := strings.TrimSpace(peer.HostName)
		displayHost := host
		if !cleanLabel(host) {
			host = "Mesh peer"
			if displayHost == "" {
				displayHost = "Device"
			} else {
				displayHost = DisplayLabel(displayHost)
			}
		}
		var devAddrs []netip.Addr
		for _, s := range peer.TailscaleIPs {
			a, e := netip.ParseAddr(s)
			if e != nil || a.Zone() != "" {
				continue
			}
			a = a.Unmap()
			if seenDevices[a] || !isMeshIP(a) {
				continue
			}
			seenDevices[a] = true
			devAddrs = append(devAddrs, a)
		}
		if len(devAddrs) > 0 {
			sort.Slice(devAddrs, func(i, j int) bool { return devAddrs[i].Less(devAddrs[j]) })
			all := make([]string, len(devAddrs))
			for i, a := range devAddrs {
				all[i] = netip.AddrPortFrom(a, uint16(port)).String()
			}
			devices = append(devices, TailscaleDevice{
				Name:    displayHost,
				OS:      normalizeTailscaleOS(peer.OS),
				Online:  peer.Online,
				Address: all[0],
				All:     all,
			})
		}
		if !peer.Online {
			continue
		}
		var addresses []netip.Addr
		for _, s := range peer.TailscaleIPs {
			a, e := netip.ParseAddr(s)
			if e != nil || a.Zone() != "" {
				continue
			}
			a = a.Unmap()
			if seen[a] || !isMeshIP(a) {
				continue
			}
			seen[a] = true
			addresses = append(addresses, a)
		}
		if len(addresses) == 0 {
			continue
		}
		sort.Slice(addresses, func(i, j int) bool { return addresses[i].Less(addresses[j]) })
		entry := TailscaleCandidate{Candidate: Candidate{host, netip.AddrPortFrom(addresses[0], uint16(port)).String()}}
		// More than two mesh addresses per device is unusual. Cap presentation
		// data separately to retain a bounded control response.
		if boundedDeviceHints && len(addresses) > 3 {
			addresses = addresses[:3]
		}
		for _, a := range addresses[1:] {
			entry.AlternateAddresses = append(entry.AlternateAddresses, netip.AddrPortFrom(a, uint16(port)).String())
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Address < out[j].Address
		}
		return out[i].Name < out[j].Name
	})
	if boundedDeviceHints && len(out) > 512 {
		out = out[:512]
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Online != devices[j].Online {
			return devices[i].Online
		}
		an, bn := strings.ToLower(devices[i].Name), strings.ToLower(devices[j].Name)
		if an != bn {
			return an < bn
		}
		return devices[i].Address < devices[j].Address
	})
	if boundedDeviceHints && len(devices) > 512 {
		devices = devices[:512]
	}
	return out, devices, nil
}

var tailscale4 = netip.MustParsePrefix("100.64.0.0/10")
var tailscale6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

func isMeshIP(a netip.Addr) bool { return tailscale4.Contains(a) || tailscale6.Contains(a) }
