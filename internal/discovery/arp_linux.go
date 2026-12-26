//go:build linux

package discovery

import "net/netip"

const linuxARPTablePath = "/proc/net/arp"

func systemARPNeighbors(iface AnnounceInterface) []netip.Addr {
	return readARPNeighborsFile(linuxARPTablePath, iface)
}
