package discovery

import (
	"bufio"
	"io"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
)

const (
	announceMaxARPNeighbors = 32
	announceMaxARPBytes     = 512 << 10
	announceMaxARPLines     = 2048
)

// parseARPNeighbors reads Linux /proc/net/arp formatted rows and returns up to
// limit complete private IPv4 neighbor addresses matching iface and its subnet.
func parseARPNeighbors(r io.Reader, iface AnnounceInterface, limit int) []netip.Addr {
	if limit <= 0 {
		return nil
	}
	norm, ok := iface.normalized()
	if !ok || norm.Name == "" {
		return nil
	}
	scanner := bufio.NewScanner(io.LimitReader(r, announceMaxARPBytes))
	seen := map[netip.Addr]bool{}
	var out []netip.Addr
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		if lineNum > announceMaxARPLines {
			break
		}
		if lineNum == 1 {
			continue // header row
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 6 {
			continue
		}
		if fields[5] != norm.Name {
			continue
		}
		// Column 2 is ARP flags; 0x2 means ATF_COM (complete entry).
		flags, err := strconv.ParseUint(fields[2], 0, 32)
		if err != nil || flags&0x2 == 0 {
			continue
		}
		ip, err := netip.ParseAddr(fields[0])
		if err != nil {
			continue
		}
		ip = ip.Unmap()
		if !ip.Is4() || !ip.IsPrivate() || ip == norm.Addr || !norm.Prefix.Contains(ip) || norm.isNetworkOrBroadcast(ip) {
			continue
		}
		if seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
		if len(out) >= limit {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Less(out[j]) })
	return out
}

func readARPNeighborsFile(path string, iface AnnounceInterface) []netip.Addr {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	return parseARPNeighbors(f, iface, announceMaxARPNeighbors)
}
