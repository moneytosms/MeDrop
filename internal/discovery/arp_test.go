package discovery

import (
	"bytes"
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseARPNeighborsAndLimits(t *testing.T) {
	iface := AnnounceInterface{
		Name:   "wlp2s0",
		Index:  4,
		Addr:   netip.MustParseAddr("10.42.0.1"),
		Prefix: netip.MustParsePrefix("10.42.0.0/24"),
	}

	// Garbage, incomplete, wrong iface, wrong subnet, public, own, network, broadcast, IPv6, duplicate.
	raw := strings.Join([]string{
		"IP address       HW type     Flags       HW address            Mask     Device",
		"not an arp line",
		"10.42.0.10",
		"10.42.0.11       0x1         0x0         aa:bb:cc:dd:ee:11     *        wlp2s0", // incomplete
		"10.42.0.12       0x1         nothex      aa:bb:cc:dd:ee:12     *        wlp2s0", // bad flags
		"10.42.0.13       0x1         0x2         aa:bb:cc:dd:ee:13     *        eth0",   // wrong iface
		"192.168.1.14     0x1         0x2         aa:bb:cc:dd:ee:14     *        wlp2s0", // wrong subnet
		"8.8.8.8          0x1         0x2         aa:bb:cc:dd:ee:15     *        wlp2s0", // public IP
		"10.42.0.1        0x1         0x2         aa:bb:cc:dd:ee:01     *        wlp2s0", // own IP
		"10.42.0.0        0x1         0x2         aa:bb:cc:dd:ee:00     *        wlp2s0", // network addr
		"10.42.0.255      0x1         0x2         aa:bb:cc:dd:ee:ff     *        wlp2s0", // broadcast addr
		"fe80::1          0x1         0x2         aa:bb:cc:dd:ee:fe     *        wlp2s0", // IPv6
		"10.42.0.20       0x1         0x2         aa:bb:cc:dd:ee:20     *        wlp2s0", // valid
		"10.42.0.20       0x1         0x2         aa:bb:cc:dd:ee:20     *        wlp2s0", // duplicate
		"10.42.0.30       0x1         0x6         aa:bb:cc:dd:ee:30     *        wlp2s0", // complete + perm
	}, "\n")
	got := parseARPNeighbors(strings.NewReader(raw), iface, announceMaxARPNeighbors)
	if len(got) != 2 || got[0] != netip.MustParseAddr("10.42.0.20") || got[1] != netip.MustParseAddr("10.42.0.30") {
		t.Fatalf("unexpected ARP neighbors: %v", got)
	}

	// 1000 valid entries across /16 -> capped at 32.
	wide := AnnounceInterface{
		Name:   "wlp2s0",
		Index:  4,
		Addr:   netip.MustParseAddr("10.42.0.1"),
		Prefix: netip.MustParsePrefix("10.42.0.0/16"),
	}
	var many strings.Builder
	many.WriteString("IP address       HW type     Flags       HW address            Mask     Device\n")
	for i := 2; i < 1002; i++ {
		fmt.Fprintf(&many, "10.42.%d.%d 0x1 0x2 aa:bb:cc:dd:ee:ff * wlp2s0\n", (i/250)+1, (i%250)+1)
	}
	capped := parseARPNeighbors(strings.NewReader(many.String()), wide, announceMaxARPNeighbors)
	if len(capped) != announceMaxARPNeighbors {
		t.Fatalf("1000 entries yielded %d neighbors, want cap %d", len(capped), announceMaxARPNeighbors)
	}

	// Missing file returns nil without error or panic.
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if got := readARPNeighborsFile(missing, iface); len(got) != 0 {
		t.Fatalf("missing file returned %v", got)
	}
}

func TestAnnouncerARPNeighborsAndHiddenOff(t *testing.T) {
	clock := newFakeClock()
	tr := newFakeTransport()
	peerIP := netip.MustParseAddr("10.42.0.55")
	ann, err := StartAnnouncer(t.Context(), AnnounceOptions{
		Transport: tr,
		Now:       clock.Now,
		Jitter:    func() time.Duration { return 0 },
		Neighbors: func(AnnounceInterface) []netip.Addr {
			return []netip.Addr{
				peerIP,
				netip.MustParseAddr("10.42.0.55"),  // duplicate
				netip.MustParseAddr("192.168.9.9"), // wrong subnet
				netip.MustParseAddr("8.8.8.8"),     // public
				netip.MustParseAddr("10.42.0.1"),   // own IP
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ann.Stop()

	ann.SetInterfaces([]AnnounceInterface{{
		Name:   "wlp2s0",
		Index:  4,
		Addr:   netip.MustParseAddr("10.42.0.1"),
		Prefix: netip.MustParsePrefix("10.42.0.0/24"),
	}})
	// Hidden (off/mine) must send nothing that names this device over unicast either.
	ann.SetState(AnnounceState{Advertise: false, Name: "SecretMac", Device: "computer", Port: 49821})
	ann.NoteWindowOpen()
	ann.step()

	sent := tr.takeSent()
	unicastCount := 0
	for _, s := range sent {
		if bytes.Contains(s.data, []byte("SecretMac")) {
			t.Fatalf("hidden packet leaked device name to %v", s.to)
		}
		pkt, ok := DecodeAnnounce(s.data)
		if !ok || pkt.Kind != announceKindHello || pkt.Port != 0 || pkt.Name != "" || pkt.Device != "" {
			t.Fatalf("unexpected hidden packet to %v: %+v ok=%v", s.to, pkt, ok)
		}
		if s.to.Addr() == peerIP {
			unicastCount++
		}
	}
	if unicastCount != 1 {
		t.Fatalf("expected exactly 1 unicast hello to ARP neighbor, got %d (total %d)", unicastCount, len(sent))
	}
}
