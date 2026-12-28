package core

import (
	"net/netip"
	"slices"
)

// The same two devices are often much faster over their Wi-Fi than through a
// tailnet, even when the tailnet connects them directly.

func meshRoute(route string) bool {
	ap, err := netip.ParseAddrPort(route)
	return err == nil && pairingMeshRange.Contains(ap.Addr().Unmap())
}

func lanRoute(route string) bool {
	ap, err := netip.ParseAddrPort(route)
	return err == nil && ap.Port() != 0 && ap.Addr().Unmap().Is4() && ap.Addr().Unmap().IsPrivate()
}

// lanOnly keeps a few Wi-Fi addresses out of a list, which may be a peer's.
func lanOnly(routes []string) []string {
	var out []string
	for _, r := range routes {
		if lanRoute(r) && len(out) < 4 && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// lanFirst moves a Wi-Fi address that answers ahead of a tailnet one. answering
// returns the first of the addresses that is the paired device, or "".
func lanFirst(routes []string, answering func([]string) string) []string {
	if len(routes) == 0 || !meshRoute(routes[0]) {
		return routes
	}
	near := lanOnly(routes)
	if len(near) == 0 {
		return routes
	}
	found := answering(near)
	if found == "" {
		return routes
	}
	return append([]string{found}, slices.DeleteFunc(slices.Clone(routes), func(r string) bool { return r == found })...)
}
