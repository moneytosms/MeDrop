package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os/exec"
	"sort"
	"strings"
	"time"
)

const maxMeshStatus = 2 << 20

// Tailscale asks the locally installed, user-selected CLI for its candidate
// addresses. It never makes them trusted or dials any candidate.
func Tailscale(ctx context.Context, port int) ([]Candidate, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("invalid peer port")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "tailscale", "status", "--json")
	c.WaitDelay = 200 * time.Millisecond
	b := limitedBuffer{left: maxMeshStatus}
	c.Stdout = &b
	c.Stderr = io.Discard
	if e := c.Run(); e != nil {
		return nil, errors.New("local Tailscale status unavailable or exceeded its limits")
	}
	return parseTailscale(b.Bytes(), port)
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
	if len(raw) > maxMeshStatus || port < 1 || port > 65535 {
		return nil, errors.New("invalid mesh status or port")
	}
	var status struct {
		BackendState string
		Peer         map[string]struct {
			HostName     string
			Online       bool
			TailscaleIPs []string
		}
	}
	if json.Unmarshal(raw, &status) != nil || status.BackendState != "Running" {
		return nil, errors.New("local mesh is not running or status is invalid")
	}
	out := []Candidate{}
	seen := map[netip.Addr]bool{}
	for _, peer := range status.Peer {
		if !peer.Online {
			continue
		}
		host := strings.TrimSpace(peer.HostName)
		if !cleanLabel(host) {
			host = "Mesh peer"
		}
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
			out = append(out, Candidate{host, netip.AddrPortFrom(a, uint16(port)).String()})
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

var tailscale4 = netip.MustParsePrefix("100.64.0.0/10")
var tailscale6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

func isMeshIP(a netip.Addr) bool { return tailscale4.Contains(a) || tailscale6.Contains(a) }
