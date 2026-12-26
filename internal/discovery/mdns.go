package discovery

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hashicorp/mdns"
)

const Service = "_deviceshare._tcp"

// Candidate is unauthenticated display data, not an identity or a trust grant.
type Candidate struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// labelRune allows what people use in device names: Asha's Tab S9+ (2).
func labelRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || strings.ContainsRune(" -_'’()+&", r)
}

func cleanLabel(s string) bool {
	if len(s) < 1 || len(s) > 48 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !labelRune(r) {
			return false
		}
	}
	return strings.TrimSpace(s) == s
}

// DisplayLabel turns any device name into one that can be shown and announced.
func DisplayLabel(name string) string {
	name = strings.TrimSuffix(name, ".local")
	out := strings.Map(func(r rune) rune {
		switch {
		case labelRune(r):
			return r
		case !unicode.IsPrint(r):
			return -1
		}
		return ' '
	}, strings.ToValidUTF8(name, ""))
	out = strings.Join(strings.Fields(out), " ")
	for len(out) > 48 {
		_, n := utf8.DecodeLastRuneInString(out)
		out = strings.TrimSpace(out[:len(out)-n])
	}
	if !cleanLabel(out) {
		return "Device"
	}
	return out
}

func localAddress(a netip.Addr) bool { return a.IsValid() && a.Unmap().IsPrivate() }

// Link-local IPv6 is usable only with an explicitly selected local interface.
func scopedAddress(a netip.Addr, iface string) netip.Addr {
	if a.Is6() && a.IsLinkLocalUnicast() && iface != "" {
		return a.WithZone(iface)
	}
	return a
}

func Browse(ctx context.Context) ([]Candidate, error) { return BrowseOn(ctx, "") }

func BrowseOn(ctx context.Context, iface string) ([]Candidate, error) {
	lim, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	params := mdns.DefaultParams(Service)
	params.Timeout = 1200 * time.Millisecond
	params.Logger = log.New(io.Discard, "", 0)
	if iface != "" {
		var err error
		params.Interface, err = net.InterfaceByName(iface)
		if err != nil {
			return nil, err
		}
	}
	entries := make(chan *mdns.ServiceEntry, 128)
	params.Entries = entries
	err := mdns.QueryContext(lim, params)
	close(entries)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	found := make([]Candidate, 0, len(entries))
	seen := map[string]bool{}
	for e := range entries {
		if e == nil || !strings.HasSuffix(strings.ToLower(e.Name), "."+Service+".local.") {
			continue
		}
		label := ""
		for _, txt := range e.InfoFields {
			if strings.HasPrefix(txt, "label=") {
				label = unescapeTXT(strings.TrimPrefix(txt, "label="))
				break
			}
		}
		for _, ip := range []net.IP{e.AddrV4, e.AddrV6} {
			a, _ := netip.AddrFromSlice(ip)
			if a.Is6() && a.IsLinkLocalUnicast() &&
				(e.AddrV6IPAddr == nil || e.AddrV6IPAddr.Zone != iface) {
				continue
			}
			c, ok := candidate(label, scopedAddress(a, iface), e.Port)
			if ok && !seen[c.Address] {
				found = append(found, c)
				seen[c.Address] = true
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Name != found[j].Name {
			return found[i].Name < found[j].Name
		}
		return found[i].Address < found[j].Address
	})
	return found, nil
}

// unescapeTXT undoes how the DNS library shows a record: every byte outside
// plain ASCII arrives as \DDD, and quotes and backslashes with a backslash.
func unescapeTXT(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 10, 8); err == nil {
				out = append(out, byte(n))
				i += 3
				continue
			}
		}
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		out = append(out, s[i])
	}
	return string(out)
}

func candidate(label string, a netip.Addr, port int) (Candidate, bool) {
	if !cleanLabel(label) || !(localAddress(a) || (a.Is6() && a.IsLinkLocalUnicast() && a.Zone() != "")) || port < 1 || port > 65535 {
		return Candidate{}, false
	}
	return Candidate{label, net.JoinHostPort(a.Unmap().String(), strconv.Itoa(port))}, true
}

// Announce publishes only an explicitly selected private unicast endpoint on the selected interface.
func Announce(label, ipPort, iface string) (func() error, error) {
	endpoint, err := netip.ParseAddrPort(ipPort)
	a := endpoint.Addr()
	scopedLink := a.Is6() && a.IsLinkLocalUnicast() && a.Zone() == iface && iface != ""
	if err != nil || !cleanLabel(label) || !(scopedLink || (localAddress(a) && a.Zone() == "")) || endpoint.Port() == 0 || iface == "" {
		return nil, errors.New("expected a short label, exact private IP:port (IPv6 link-local requires %interface), and multicast interface")
	}
	nic, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, err
	}
	if nic.Flags&(net.FlagUp|net.FlagMulticast) != net.FlagUp|net.FlagMulticast {
		return nil, errors.New("interface must be up and multicast-capable")
	}
	addrs, err := nic.Addrs()
	if err != nil {
		return nil, err
	}
	assigned := false
	for _, addr := range addrs {
		p, e := netip.ParsePrefix(addr.String())
		if e == nil && p.Addr().Unmap() == a.WithZone("").Unmap() {
			assigned = true
			break
		}
	}
	if !assigned {
		return nil, errors.New("address is not assigned to the selected interface")
	}
	// An address-qualified .local host avoids collisions and exposing OS hostnames.
	instance := "DeviceShare-" + strconv.Itoa(int(endpoint.Port())) + "-" + strings.NewReplacer(".", "-", ":", "-").Replace(a.WithZone("").Unmap().String())
	if len(instance) > 63 {
		instance = instance[:63]
	}
	zone, err := mdns.NewMDNSService(instance, Service, "local", strings.ToLower(instance)+".local.", int(endpoint.Port()), []net.IP{net.IP(endpoint.Addr().Unmap().AsSlice())}, []string{"label=" + label})
	if err != nil {
		return nil, err
	}
	server, err := mdns.NewServer(&mdns.Config{Zone: zone, Iface: nic, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		return nil, err
	}
	return server.Shutdown, nil
}
