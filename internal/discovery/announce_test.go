package discovery

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type sentPacket struct {
	data    []byte
	to      netip.AddrPort
	ifIndex int
	src     netip.Addr
}

type fakeTransport struct {
	mu     sync.Mutex
	sent   []sentPacket
	joined []int
	left   []int
	closed bool
	in     chan struct {
		data []byte
		from netip.AddrPort
		meta AnnouncePacketMeta
	}
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{
		in: make(chan struct {
			data []byte
			from netip.AddrPort
			meta AnnouncePacketMeta
		}, 128),
	}
}

func (t *fakeTransport) ReadFrom(buf []byte) (int, netip.AddrPort, AnnouncePacketMeta, error) {
	msg, ok := <-t.in
	if !ok {
		return 0, netip.AddrPort{}, AnnouncePacketMeta{}, context.Canceled
	}
	n := copy(buf, msg.data)
	return n, msg.from, msg.meta, nil
}

func (t *fakeTransport) WriteTo(p []byte, to netip.AddrPort, ifIndex int, src netip.Addr) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	cp := make([]byte, len(p))
	copy(cp, p)
	t.sent = append(t.sent, sentPacket{data: cp, to: to, ifIndex: ifIndex, src: src})
	return nil
}

func (t *fakeTransport) JoinGroup(ifIndex int, _ string, _ netip.Addr) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.joined = append(t.joined, ifIndex)
	return nil
}

func (t *fakeTransport) LeaveGroup(ifIndex int, _ string, _ netip.Addr) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.left = append(t.left, ifIndex)
	return nil
}

func (t *fakeTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.closed = true
		close(t.in)
	}
	return nil
}

func (t *fakeTransport) takeSent() []sentPacket {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := t.sent
	t.sent = nil
	return out
}

func newTestAnnouncer(t *testing.T, clock *fakeClock, tr *fakeTransport, onEvent func(AnnounceEvent)) *Announcer {
	t.Helper()
	ann, err := StartAnnouncer(t.Context(), AnnounceOptions{
		Transport: tr,
		Now:       clock.Now,
		Jitter:    func() time.Duration { return 25 * time.Millisecond },
		OnEvent:   onEvent,
	})
	if err != nil {
		t.Fatalf("StartAnnouncer: %v", err)
	}
	t.Cleanup(ann.Stop)
	return ann
}

func TestEncodeDecodeAnnounceAndNoAmplification(t *testing.T) {
	id := [announceIDLen]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}

	// Visible hello is padded to 64 bytes minimum.
	hello, err := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "computer", ID: id, Name: "Work Mac"})
	if err != nil || len(hello) != announceMinHelloLen {
		t.Fatalf("hello len=%d err=%v", len(hello), err)
	}
	dec, ok := DecodeAnnounce(hello)
	if !ok || dec.Kind != announceKindHello || dec.Port != 49821 || dec.Device != "computer" || dec.Name != "Work Mac" || dec.ID != id {
		t.Fatalf("decode hello: %+v ok=%v", dec, ok)
	}

	// Browse-only hello carries no name, device, or port, and is still padded.
	browse, err := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 0, Device: "phone", ID: id, Name: "Secret Name"})
	if err != nil || len(browse) != announceMinHelloLen {
		t.Fatalf("browse hello len=%d err=%v", len(browse), err)
	}
	if bytes.Contains(browse, []byte("Secret")) {
		t.Fatal("browse-only hello leaked display name")
	}
	dec, ok = DecodeAnnounce(browse)
	if !ok || dec.Port != 0 || dec.Name != "" || dec.Device != "" {
		t.Fatalf("decode browse hello: %+v ok=%v", dec, ok)
	}

	// Max-length reply (48-byte label -> 74 bytes) is <= 2x padded hello (64 bytes).
	maxLabel := strings.Repeat("a", announceMaxLabelLen)
	here, err := EncodeAnnounce(AnnouncePacket{Kind: announceKindHere, Port: 49821, Device: "tablet", ID: id, Name: maxLabel})
	if err != nil || len(here) != announceHeaderLen+announceMaxLabelLen || len(here) > 2*len(browse) {
		t.Fatalf("here len=%d browse len=%d err=%v", len(here), len(browse), err)
	}
	dec, ok = DecodeAnnounce(here)
	if !ok || dec.Kind != announceKindHere || dec.Name != maxLabel || dec.Device != "tablet" {
		t.Fatalf("decode max here: %+v ok=%v", dec, ok)
	}

	// Bye packet strips port, device, and name.
	bye, err := EncodeAnnounce(AnnouncePacket{Kind: announceKindBye, Port: 49821, Device: "phone", ID: id, Name: "Leaked"})
	if err != nil || len(bye) != announceHeaderLen || bytes.Contains(bye, []byte("Leaked")) {
		t.Fatalf("bye len=%d err=%v", len(bye), err)
	}
	dec, ok = DecodeAnnounce(bye)
	if !ok || dec.Kind != announceKindBye || dec.Port != 0 || dec.Name != "" {
		t.Fatalf("decode bye: %+v ok=%v", dec, ok)
	}

	// Reject malformed / oversize / smuggled packets.
	badTrailing := append([]byte(nil), browse...)
	badTrailing[len(badTrailing)-1] = 0x42
	badMagic := append([]byte(nil), hello...)
	badMagic[0] = 'X'
	badVersion := append([]byte(nil), hello...)
	badVersion[4] = 99
	badKind := append([]byte(nil), hello...)
	badKind[5] = 9
	badDevice := append([]byte(nil), hello...)
	badDevice[8] = 9
	badHerePort := append([]byte(nil), bye...)
	badHerePort[5] = announceKindHere
	badByePort := append([]byte(nil), bye...)
	badByePort[6] = 1
	badCtrlName := append([]byte(nil), hello...)
	badCtrlName[announceHeaderLen] = 0x07
	for i, raw := range [][]byte{
		nil,
		hello[:10],
		make([]byte, announceMaxPacket+1),
		badTrailing,
		badMagic,
		badVersion,
		badKind,
		badDevice,
		badHerePort,
		badByePort,
		badCtrlName,
	} {
		if _, ok := DecodeAnnounce(raw); ok {
			t.Fatalf("case %d: accepted invalid packet", i)
		}
	}
}

func TestAnnouncerBurstRepeatGoodbyeAndExpiry(t *testing.T) {
	clock := newFakeClock()
	tr := newFakeTransport()
	var evMu sync.Mutex
	var events []AnnounceEvent
	ann := newTestAnnouncer(t, clock, tr, func(ev AnnounceEvent) {
		evMu.Lock()
		events = append(events, ev)
		evMu.Unlock()
	})
	takeEvents := func() []AnnounceEvent {
		evMu.Lock()
		defer evMu.Unlock()
		out := events
		events = nil
		return out
	}

	iface := AnnounceInterface{
		Name:   "wlan0",
		Index:  5,
		Addr:   netip.MustParseAddr("192.168.1.10"),
		Prefix: netip.MustParsePrefix("192.168.1.0/24"),
	}
	ann.SetInterfaces([]AnnounceInterface{iface})
	ann.SetState(AnnounceState{Advertise: true, Name: "Desk", Device: "computer", Port: 49821})

	// Burst sends at 0, 100, 500, 2000 ms on both multicast and subnet broadcast.
	for i, delay := range []time.Duration{0, 100 * time.Millisecond, 400 * time.Millisecond, 1500 * time.Millisecond} {
		clock.Advance(delay)
		ann.step()
		sent := tr.takeSent()
		if len(sent) != 2 {
			t.Fatalf("burst step %d: got %d packets, want 2 (multicast + broadcast)", i, len(sent))
		}
		if sent[0].to.Addr() != announceGroupAddr || sent[1].to.Addr() != netip.MustParseAddr("192.168.1.255") {
			t.Fatalf("burst step %d: unexpected destinations %v %v", i, sent[0].to, sent[1].to)
		}
	}

	// No window open -> no steady-state repeat after burst finishes.
	clock.Advance(5 * time.Second)
	ann.step()
	if got := tr.takeSent(); len(got) != 0 {
		t.Fatalf("repeated while window closed: %d packets", len(got))
	}

	// Open window -> immediate burst + repeat every 3s.
	ann.NoteWindowOpen()
	ann.step()
	if got := tr.takeSent(); len(got) != 2 {
		t.Fatalf("window open did not send immediately: %d", len(got))
	}
	clock.Advance(100 * time.Millisecond)
	ann.step()
	_ = tr.takeSent()
	clock.Advance(400 * time.Millisecond)
	ann.step()
	_ = tr.takeSent()
	clock.Advance(1500 * time.Millisecond)
	ann.step()
	_ = tr.takeSent()
	clock.Advance(1000 * time.Millisecond) // 3s since window open
	ann.step()
	if got := tr.takeSent(); len(got) != 2 {
		t.Fatalf("steady-state 3s repeat missing: %d", len(got))
	}

	// Receive hello from peer -> candidate added + unicast reply queued with jitter.
	peerID := [announceIDLen]byte{9, 9, 9}
	peerHello, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "phone", ID: peerID, Name: "Phone"})
	peerAddr := netip.MustParseAddrPort("192.168.1.20:49822")
	meta := AnnouncePacketMeta{HasMeta: true, IfIndex: 5, TTL: 255, Dst: announceGroupAddr}
	ann.handlePacket(peerHello, peerAddr, meta)
	if evs := takeEvents(); len(evs) != 1 || evs[0].Kind != AnnounceAdded || evs[0].Candidate.Address != "192.168.1.20:49821" {
		t.Fatalf("unexpected events on hello: %+v", evs)
	}

	// Reply is NOT sent before jitter (25ms), IS sent at 25ms by unicast.
	ann.step()
	if got := tr.takeSent(); len(got) != 0 {
		t.Fatalf("reply sent before jitter: %d", len(got))
	}
	clock.Advance(25 * time.Millisecond)
	ann.step()
	sent := tr.takeSent()
	if len(sent) != 1 || sent[0].to != peerAddr {
		t.Fatalf("expected 1 unicast reply to %v, got %+v", peerAddr, sent)
	}
	replyPkt, ok := DecodeAnnounce(sent[0].data)
	if !ok || replyPkt.Kind != announceKindHere || replyPkt.Name != "Desk" || replyPkt.Port != 49821 {
		t.Fatalf("bad reply packet: %+v ok=%v", replyPkt, ok)
	}

	// Spoofed bye from another IP or wrong ID must NOT remove Phone.
	byeRightID, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindBye, ID: peerID})
	ann.handlePacket(byeRightID, netip.MustParseAddrPort("192.168.1.99:49822"), meta)
	wrongIDBye, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindBye, ID: [announceIDLen]byte{8, 8, 8}})
	ann.handlePacket(wrongIDBye, peerAddr, meta)
	if len(ann.Candidates()) != 1 {
		t.Fatal("spoofed bye removed real candidate")
	}

	// Valid bye from matching IP + ID removes immediately.
	ann.handlePacket(byeRightID, peerAddr, meta)
	if len(ann.Candidates()) != 0 {
		t.Fatal("valid bye did not remove candidate")
	}
	if evs := takeEvents(); len(evs) != 1 || evs[0].Kind != AnnounceRemoved {
		t.Fatalf("expected removed event, got %+v", evs)
	}

	// Re-add and verify silent expiry at 9s.
	ann.handlePacket(peerHello, peerAddr, meta)
	_ = takeEvents()
	clock.Advance(8 * time.Second)
	ann.step()
	if len(ann.Candidates()) != 1 {
		t.Fatal("candidate expired too early at 8s")
	}
	clock.Advance(1 * time.Second)
	ann.step()
	if len(ann.Candidates()) != 0 {
		t.Fatal("candidate did not expire at 9s")
	}
	if evs := takeEvents(); len(evs) != 1 || evs[0].Kind != AnnounceRemoved {
		t.Fatalf("expected expiry removed event, got %+v", evs)
	}

	// Turning advertising off sends goodbye and drops queued replies immediately.
	ann.handlePacket(peerHello, peerAddr, meta) // queues a reply at +25ms
	_ = tr.takeSent()
	ann.SetState(AnnounceState{Advertise: false})
	byes := tr.takeSent()
	if len(byes) != 2 {
		t.Fatalf("expected 2 bye packets on off, got %d", len(byes))
	}
	for _, b := range byes {
		pkt, ok := DecodeAnnounce(b.data)
		if !ok || pkt.Kind != announceKindBye {
			t.Fatalf("expected bye packet, got %+v ok=%v", pkt, ok)
		}
	}
	clock.Advance(50 * time.Millisecond)
	ann.step()
	if got := tr.takeSent(); len(got) != 0 {
		t.Fatalf("queued reply leaked after turning advertising off: %d", len(got))
	}
}

func TestAnnouncerBrowseOnlyWhileOff(t *testing.T) {
	clock := newFakeClock()
	tr := newFakeTransport()
	ann := newTestAnnouncer(t, clock, tr, nil)
	ann.SetInterfaces([]AnnounceInterface{{
		Name:   "wlan0",
		Index:  3,
		Addr:   netip.MustParseAddr("10.0.0.2"),
		Prefix: netip.MustParsePrefix("10.0.0.0/24"),
	}})
	ann.SetState(AnnounceState{Advertise: false})
	ann.NoteWindowOpen()
	ann.step()
	sent := tr.takeSent()
	if len(sent) != 2 {
		t.Fatalf("browse-only window open sent %d packets, want 2", len(sent))
	}
	pkt, ok := DecodeAnnounce(sent[0].data)
	if !ok || pkt.Kind != announceKindHello || pkt.Port != 0 || pkt.Name != "" || pkt.Device != "" {
		t.Fatalf("browse-only leaked fields: %+v ok=%v", pkt, ok)
	}

	// Incoming hello must NOT receive a unicast reply (burst hello packets with port=0 are fine).
	peerHello, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "computer", ID: [announceIDLen]byte{7}, Name: "Host"})
	ann.handlePacket(peerHello, netip.MustParseAddrPort("10.0.0.5:49822"), AnnouncePacketMeta{HasMeta: true, IfIndex: 3, TTL: 255, Dst: announceGroupAddr})
	clock.Advance(100 * time.Millisecond)
	ann.step()
	for _, s := range tr.takeSent() {
		pkt, ok := DecodeAnnounce(s.data)
		if !ok || pkt.Kind == announceKindHere || pkt.Port != 0 || pkt.Name != "" || s.to.Addr() == netip.MustParseAddr("10.0.0.5") {
			t.Fatalf("browse-only answered incoming hello or leaked fields: to=%v pkt=%+v", s.to, pkt)
		}
	}
	if len(ann.Candidates()) != 1 {
		t.Fatal("browse-only did not record visible peer")
	}
}

func TestAnnouncerFailurePaths(t *testing.T) {
	clock := newFakeClock()
	tr := newFakeTransport()
	ann := newTestAnnouncer(t, clock, tr, nil)
	if1 := AnnounceInterface{Name: "wlan0", Index: 1, Addr: netip.MustParseAddr("192.168.1.10"), Prefix: netip.MustParsePrefix("192.168.1.0/24")}
	if2 := AnnounceInterface{Name: "bridge100", Index: 2, Addr: netip.MustParseAddr("192.168.2.1"), Prefix: netip.MustParsePrefix("192.168.2.0/24")}
	ann.SetInterfaces([]AnnounceInterface{if1, if2})
	ann.SetState(AnnounceState{Advertise: true, Name: "MacBook Pro", Device: "computer", Port: 49821})
	ann.step()
	_ = tr.takeSent()

	// Spoofed sources, wrong interface, wrong TTL, wrong dst, own packet.
	hello, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "phone", ID: [announceIDLen]byte{2}, Name: "Peer"})
	ownHello, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "computer", ID: ann.ID(), Name: "Self"})
	here, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHere, Port: 49821, Device: "phone", ID: [announceIDLen]byte{3}, Name: "Here"})

	badCases := []struct {
		raw  []byte
		from string
		meta AnnouncePacketMeta
	}{
		{ownHello, "192.168.1.20:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}},
		{hello, "192.168.1.10:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}},             // own IP
		{hello, "192.168.9.20:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}},             // wrong subnet
		{hello, "8.8.8.8:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}},                  // public IP
		{hello, "192.168.1.0:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}},              // network addr
		{hello, "192.168.1.255:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}},            // broadcast addr
		{hello, "192.168.1.20:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 2, TTL: 255, Dst: announceGroupAddr}},             // wrong ifIndex
		{hello, "192.168.1.20:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 254, Dst: announceGroupAddr}},             // routed TTL
		{here, "192.168.1.20:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}},              // here to multicast
		{make([]byte, 513), "192.168.1.20:49822", AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}}, // oversize
	}
	for i, tc := range badCases {
		ann.handlePacket(tc.raw, netip.MustParseAddrPort(tc.from), tc.meta)
		if len(ann.Candidates()) != 0 {
			t.Fatalf("bad case %d (%s) was accepted", i, tc.from)
		}
	}

	// Anti-amplification: unpadded 26-byte hello gets NO reply when reply > 52 bytes.
	ann.SetState(AnnounceState{Advertise: true, Name: strings.Repeat("Z", 40), Device: "computer", Port: 49821})
	ann.step()
	_ = tr.takeSent()
	shortQuery := make([]byte, announceHeaderLen)
	copy(shortQuery[0:4], announceMagic)
	shortQuery[4] = announceVersion
	shortQuery[5] = announceKindHello
	shortQuery[9] = 0xaa
	shortSrc := netip.MustParseAddrPort("192.168.1.30:49822")
	ann.handlePacket(shortQuery, shortSrc, AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr})
	clock.Advance(100 * time.Millisecond)
	ann.step()
	for _, s := range tr.takeSent() {
		if s.to == shortSrc {
			t.Fatalf("amplified reply sent to short query: %d bytes", len(s.data))
		}
	}

	// Duplicate names coexist across distinct IDs/IPs.
	p1, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "computer", ID: [announceIDLen]byte{11}, Name: "MacBook"})
	p2, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "computer", ID: [announceIDLen]byte{12}, Name: "MacBook"})
	ann.handlePacket(p1, netip.MustParseAddrPort("192.168.1.40:49822"), AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr})
	ann.handlePacket(p2, netip.MustParseAddrPort("192.168.2.40:49822"), AnnouncePacketMeta{HasMeta: true, IfIndex: 2, TTL: 255, Dst: announceGroupAddr})
	if got := ann.Candidates(); len(got) != 2 {
		t.Fatalf("duplicate names collapsed: %+v", got)
	}

	// Removing one interface drops only its candidates and sends bye on it.
	clock.Advance(2 * time.Second)
	ann.step()
	_ = tr.takeSent()
	ann.SetInterfaces([]AnnounceInterface{if1})
	if got := ann.Candidates(); len(got) != 1 || got[0].Address != "192.168.1.40:49821" {
		t.Fatalf("wrong candidates after removing bridge100: %+v", got)
	}
	byes := tr.takeSent()
	if len(byes) != 2 || byes[0].ifIndex != 2 {
		t.Fatalf("expected bye on removed interface 2, got %+v", byes)
	}

	// Rate limit per source (max 4 replies/sec) and global (max 32 replies/sec).
	clock.Advance(2 * time.Second)
	ann.step()
	_ = tr.takeSent()
	floodAddr := netip.MustParseAddrPort("192.168.1.50:49822")
	for range 20 {
		ann.handlePacket(hello, floodAddr, AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr})
	}
	clock.Advance(100 * time.Millisecond)
	ann.step()
	if got := tr.takeSent(); len(got) != announceMaxPerSrcSec {
		t.Fatalf("per-source flood sent %d replies, want %d", len(got), announceMaxPerSrcSec)
	}

	// Multicast unavailable skips multicast group join/sends, keeps broadcast.
	ann.SetMulticastAvailable(false)
	ann.NoteWindowOpen()
	ann.step()
	sent := tr.takeSent()
	if len(sent) != 1 || sent[0].to.Addr() != netip.MustParseAddr("192.168.1.255") {
		t.Fatalf("multicast=false should send broadcast only, got %+v", sent)
	}

	// Interface vanishing mid-burst drops queued reply safely.
	ann.handlePacket(hello, netip.MustParseAddrPort("192.168.1.60:49822"), AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr})
	ann.SetInterfaces(nil)
	clock.Advance(100 * time.Millisecond)
	ann.step()
	sent = tr.takeSent()
	for _, s := range sent {
		if s.to.Addr() == netip.MustParseAddr("192.168.1.60") {
			t.Fatal("sent queued reply after interface vanished")
		}
	}

	// Candidate map cap (64 entries).
	ann.SetInterfaces([]AnnounceInterface{if1})
	for i := 100; i < 200; i++ {
		pkt, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "phone", ID: [announceIDLen]byte{byte(i)}, Name: "Spam"})
		src := netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 168, 1, byte(i)}), 49822)
		ann.handlePacket(pkt, src, AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr})
	}
	if len(ann.Candidates()) > announceMaxCandidates {
		t.Fatalf("candidate table exceeded cap: %d", len(ann.Candidates()))
	}
}

func TestAnnouncerFloodFromOneSourceLimitedAndHonestDeviceAppears(t *testing.T) {
	clock := newFakeClock()
	tr := newFakeTransport()
	var evMu sync.Mutex
	var events []AnnounceEvent
	ann := newTestAnnouncer(t, clock, tr, func(ev AnnounceEvent) {
		evMu.Lock()
		events = append(events, ev)
		evMu.Unlock()
	})
	if1 := AnnounceInterface{Name: "wlan0", Index: 1, Addr: netip.MustParseAddr("192.168.1.10"), Prefix: netip.MustParsePrefix("192.168.1.0/24")}
	ann.SetInterfaces([]AnnounceInterface{if1})
	ann.SetState(AnnounceState{Advertise: true, Name: "Desk", Device: "computer", Port: 49821})
	ann.step()
	_ = tr.takeSent()

	// Flood 100 packets from one source changing both port and ID every time.
	meta := AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: announceGroupAddr}
	attackerIP := netip.MustParseAddr("192.168.1.77")
	for i := range 100 {
		var id [announceIDLen]byte
		id[0] = byte(i + 1)
		id[1] = 0x55
		pkt, _ := EncodeAnnounce(AnnouncePacket{
			Kind:   announceKindHello,
			Port:   uint16(40000 + i),
			Device: "phone",
			ID:     id,
			Name:   "Flooder",
		})
		ann.handlePacket(pkt, netip.AddrPortFrom(attackerIP, uint16(50000+i)), meta)
	}
	// Verify per-source candidate cap and packet/reply caps.
	attackerCands := 0
	for _, c := range ann.Candidates() {
		if strings.HasPrefix(c.Address, "192.168.1.77:") {
			attackerCands++
		}
	}
	if attackerCands != announceMaxPerSrcCand {
		t.Fatalf("attacker filled %d candidates, want cap %d", attackerCands, announceMaxPerSrcCand)
	}
	evMu.Lock()
	attackerEvents := len(events)
	evMu.Unlock()
	if attackerEvents != announceMaxPerSrcCand {
		t.Fatalf("attacker generated %d events, want %d", attackerEvents, announceMaxPerSrcCand)
	}
	clock.Advance(100 * time.Millisecond)
	ann.step()
	attackerReplies := 0
	for _, s := range tr.takeSent() {
		if s.to.Addr() == attackerIP {
			attackerReplies++
		}
	}
	if attackerReplies != announceMaxPerSrcSec {
		t.Fatalf("attacker got %d replies, want %d", attackerReplies, announceMaxPerSrcSec)
	}

	// Verify per-source packet cap still admits a full multicast + broadcast burst (6 packets in 1s).
	honestBurstIP := netip.MustParseAddr("192.168.1.88")
	var honestID [announceIDLen]byte
	honestID[0] = 0x99
	honestPkt, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49821, Device: "computer", ID: honestID, Name: "Honest"})
	for range 6 {
		ann.handlePacket(honestPkt, netip.AddrPortFrom(honestBurstIP, 49822), meta)
	}
	foundHonest := false
	for _, c := range ann.Candidates() {
		if c.Address == "192.168.1.88:49821" && c.Name == "Honest" {
			foundHonest = true
		}
	}
	if !foundHonest {
		t.Fatal("honest device was blocked by attacker flood")
	}
	clock.Advance(100 * time.Millisecond)
	ann.step()
	honestReplies := 0
	for _, s := range tr.takeSent() {
		if s.to.Addr() == honestBurstIP {
			honestReplies++
		}
	}
	if honestReplies == 0 {
		t.Fatal("honest device did not receive a unicast reply")
	}
}

func TestLookupMulticastInterfaceFallback(t *testing.T) {
	// High synthetic index unlikely to exist: must still return fallback struct for Android.
	nic := lookupMulticastInterface(999999, "fakewlan0")
	if nic == nil || nic.Index != 999999 || nic.Name != "fakewlan0" {
		t.Fatalf("expected fallback interface, got %+v", nic)
	}
	if got := lookupMulticastInterface(0, "nonexistent-medrop-nic"); got != nil {
		t.Fatalf("expected nil for zero index + missing name, got %+v", got)
	}
}

func TestAnnouncerRealLoopbackUDP(t *testing.T) {
	// Proves real unix UDP sockets on loopback (separate test port, never 49821/49822).
	trA, err := openAnnounceTransport(0, true)
	if err != nil {
		t.Fatalf("openAnnounceTransport A: %v", err)
	}
	trB, err := openAnnounceTransport(0, true)
	if err != nil {
		trA.Close()
		t.Fatalf("openAnnounceTransport B: %v", err)
	}
	portA := trA.(*unixAnnounceTransport).conn.LocalAddr().(*net.UDPAddr).Port
	portB := trB.(*unixAnnounceTransport).conn.LocalAddr().(*net.UDPAddr).Port

	var wg sync.WaitGroup
	wg.Add(1)
	done := make(chan AnnounceEvent, 4)
	annA, err := StartAnnouncer(t.Context(), AnnounceOptions{
		Port:          portA,
		Transport:     trA,
		AllowLoopback: true,
		OnEvent: func(ev AnnounceEvent) {
			done <- ev
			if ev.Kind == AnnounceAdded {
				wg.Done()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer annA.Stop()
	annB, err := StartAnnouncer(t.Context(), AnnounceOptions{
		Port:          portB,
		Transport:     trB,
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer annB.Stop()

	lo := []AnnounceInterface{{Name: "lo0", Index: 0, Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8")}}
	annA.SetInterfaces(lo)
	annB.SetInterfaces(lo)
	annA.SetState(AnnounceState{Advertise: true, Name: "Alpha", Device: "computer", Port: 49901})
	annB.SetState(AnnounceState{Advertise: true, Name: "Beta", Device: "phone", Port: 49902})

	start := time.Now()
	hello, _ := EncodeAnnounce(AnnouncePacket{Kind: announceKindHello, Port: 49902, Device: "phone", ID: annB.ID(), Name: "Beta"})
	if err := trB.WriteTo(hello, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(portA)), 0, netip.MustParseAddr("127.0.0.1")); err != nil {
		t.Fatalf("WriteTo real UDP: %v", err)
	}

	select {
	case ev := <-done:
		if ev.Kind != AnnounceAdded || ev.Candidate.Name != "Beta" || ev.Candidate.Address != "127.0.0.1:49902" {
			t.Fatalf("unexpected real UDP event: %+v", ev)
		}
		t.Logf("real loopback UDP hello->event took %v", time.Since(start))
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for real loopback UDP announcement")
	}
}
