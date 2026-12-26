//go:build !linux

package discovery

import "net/netip"

func systemARPNeighbors(_ AnnounceInterface) []netip.Addr {
	return nil
}
