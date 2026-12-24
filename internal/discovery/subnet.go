package discovery

import "net/netip"

// IPv4ScanHosts returns the usable private hosts in a LAN prefix. Wide
// networks are bounded to the local /24; narrower real prefixes stay intact.
func IPv4ScanHosts(prefix netip.Prefix, own netip.Addr) []netip.Addr {
	if !prefix.IsValid() || !prefix.Addr().Is4() || prefix.Bits() > 32 {
		return nil
	}
	prefix = prefix.Masked()
	own = own.Unmap()
	if !own.IsPrivate() || !prefix.Contains(own) {
		return nil
	}
	if prefix.Bits() < 24 {
		prefix = netip.PrefixFrom(own, 24).Masked()
	}
	if !prefix.Addr().IsPrivate() {
		return nil
	}
	out := make([]netip.Addr, 0, 254)
	for ip := prefix.Addr(); prefix.Contains(ip); ip = ip.Next() {
		if ip == prefix.Addr() || ip == lastIPv4(prefix) || ip == own || !ip.IsPrivate() {
			continue
		}
		out = append(out, ip)
	}
	return out
}

func lastIPv4(prefix netip.Prefix) netip.Addr {
	bits := prefix.Bits()
	host := uint32(1)<<(32-bits) - 1
	base := prefix.Addr().As4()
	n := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	n |= host
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}
