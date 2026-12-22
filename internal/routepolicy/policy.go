package routepolicy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

var ErrBlocked = errors.New("native outbound destination blocked by CIDR policy")

// Policy is immutable for a daemon invocation. Its zero value
// preserves the original dial behavior. It applies to outbound native peer
// TCP connections, not DNS, incoming connections or compatibility adapters.
type Policy struct {
	allow []netip.Prefix
	block []netip.Prefix
}

func Parse(allow, block string) (Policy, error) {
	parse := func(raw string) ([]netip.Prefix, error) {
		if raw == "" {
			return nil, nil
		}
		if len(raw) > 8192 {
			return nil, errors.New("native route policy too large")
		}
		parts := strings.Split(raw, ",")
		if len(parts) > 64 {
			return nil, errors.New("native route policy supports at most 64 CIDRs per list")
		}
		result := make([]netip.Prefix, 0, len(parts))
		seen := map[netip.Prefix]bool{}
		for _, part := range parts {
			p, err := netip.ParsePrefix(strings.TrimSpace(part))
			if err != nil || p.Addr().Is4In6() {
				return nil, errors.New("invalid native route CIDR (use ordinary IPv4 or IPv6 notation)")
			}
			p = p.Masked()
			if !seen[p] {
				result = append(result, p)
				seen[p] = true
			}
		}
		return result, nil
	}
	a, err := parse(allow)
	if err != nil {
		return Policy{}, err
	}
	b, err := parse(block)
	if err != nil {
		return Policy{}, err
	}
	return Policy{allow: a, block: b}, nil
}

func (p Policy) active() bool { return len(p.allow) > 0 || len(p.block) > 0 }

func (p Policy) permits(address string) bool {
	if !p.active() {
		return true
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	} // ControlContext must supply a resolved numeric address.
	ip = ip.WithZone("").Unmap()
	// Unspecified addresses may acquire loopback semantics during connect, so
	// never permit them under an active policy. A native peer is unicast.
	if ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	for _, prefix := range p.block {
		if prefix.Contains(ip) {
			return false
		}
	}
	if len(p.allow) == 0 {
		return true
	}
	for _, prefix := range p.allow {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (p Policy) Dialer(timeout time.Duration) func(context.Context, string, string) (net.Conn, error) {
	d := &net.Dialer{Timeout: timeout}
	if p.active() {
		// net.Dialer resolves DNS, chooses a concrete sockaddr and invokes this
		// callback before each connect, including IPv4/IPv6 fallback attempts.
		// No second lookup, pre-resolution check or hostname-based exception.
		d.ControlContext = func(_ context.Context, network, address string, _ syscall.RawConn) error {
			if (network != "tcp4" && network != "tcp6") || !p.permits(address) {
				return ErrBlocked
			}
			return nil
		}
	}
	return d.DialContext
}

type View struct {
	Active bool           `json:"active"`
	Allow  []netip.Prefix `json:"allow_cidrs"`
	Block  []netip.Prefix `json:"block_cidrs"`
}

func (p Policy) View() View {
	return View{Active: p.active(), Allow: append([]netip.Prefix{}, p.allow...), Block: append([]netip.Prefix{}, p.block...)}
}
