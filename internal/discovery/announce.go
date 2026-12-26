package discovery

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	mrand "math/rand/v2"
	"net/netip"
	"slices"
	"sort"
	"sync"
	"time"
	"unicode/utf8"
)

// Fixed link-local discovery endpoint for the fast UDP announce protocol.
// 224.0.0.237 is in the RFC 5771 Local Network Control Block (224.0.0.0/24),
// never forwarded by routers, and avoids mDNS (.251), LLMNR (.252), pfsync
// (.240), and LocalSend (.167). UDP 49822 sits next to TCP peer port 49821.
const (
	AnnounceGroup = "224.0.0.237"
	AnnouncePort  = 49822
)

var announceGroupAddr = netip.MustParseAddr(AnnounceGroup)

const (
	announceMagic           = "DSA1"
	announceVersion         = 1
	announceKindHello       = 1 // "I am here, who else?" (port>0) or "who else?" (port=0)
	announceKindHere        = 2 // unicast answer
	announceKindBye         = 3 // goodbye
	announceHeaderLen       = 26
	announceMinHelloLen     = 64 // padded so max 74-byte reply is always <= 2x query
	announceMaxPacket       = 512
	announceMaxLabelLen     = 48
	announceIDLen           = 16
	announceMaxCandidates   = 64
	announceMaxPerSrcCand   = 4
	announceMaxReplies      = 32
	announceMaxReadsSec     = 512
	announceMaxPktPerSrcSec = 16 // accommodates a burst over multicast + broadcast
	announceMaxRepliesSec   = 32
	announceMaxPerSrcSec    = 4
	announceMaxSrcBuckets   = 512
)

const (
	announceCandidateTTL    = 9 * time.Second
	announceRepeatInterval  = 3 * time.Second
	announceWindowActiveTTL = 12 * time.Second
	announceMaxJitter       = 100 * time.Millisecond
)

var announceBurstDelays = []time.Duration{
	0,
	100 * time.Millisecond,
	500 * time.Millisecond,
	2000 * time.Millisecond,
}

// AnnouncePacket carries only discovery hints. No certificate pin, key, or
// OS hostname is ever included.
type AnnouncePacket struct {
	Version uint8
	Kind    uint8
	Port    uint16
	Device  string // "", "computer", "phone", "tablet"
	ID      [announceIDLen]byte
	Name    string
}

func encodeDeviceKind(kind string) (uint8, bool) {
	switch kind {
	case "":
		return 0, true
	case "computer":
		return 1, true
	case "phone":
		return 2, true
	case "tablet":
		return 3, true
	default:
		return 0, false
	}
}

func decodeDeviceKind(b uint8) (string, bool) {
	switch b {
	case 0:
		return "", true
	case 1:
		return "computer", true
	case 2:
		return "phone", true
	case 3:
		return "tablet", true
	default:
		return "", false
	}
}

// EncodeAnnounce serializes an announce packet in compact binary format.
// Hello packets are zero-padded to at least announceMinHelloLen bytes so that
// a responder's maximum reply (74 bytes) never amplifies more than ~1.16x.
func EncodeAnnounce(p AnnouncePacket) ([]byte, error) {
	if p.Version == 0 {
		p.Version = announceVersion
	}
	if p.Version != announceVersion {
		return nil, errors.New("unsupported announce version")
	}
	switch p.Kind {
	case announceKindHello:
	case announceKindHere:
		if p.Port == 0 {
			return nil, errors.New("here packet requires a port")
		}
	case announceKindBye:
		p.Port = 0
		p.Device = ""
		p.Name = ""
	default:
		return nil, errors.New("invalid announce kind")
	}
	if p.Port == 0 {
		p.Device = ""
		p.Name = ""
	} else {
		p.Name = DisplayLabel(p.Name)
		if !cleanLabel(p.Name) || len(p.Name) > announceMaxLabelLen {
			return nil, errors.New("invalid announce label")
		}
	}
	devByte, ok := encodeDeviceKind(p.Device)
	if !ok {
		devByte = 0
	}
	rawLen := announceHeaderLen + len(p.Name)
	if p.Kind == announceKindHello && rawLen < announceMinHelloLen {
		rawLen = announceMinHelloLen
	}
	if rawLen > announceMaxPacket {
		return nil, errors.New("announce packet exceeds maximum size")
	}
	buf := make([]byte, rawLen)
	copy(buf[0:4], announceMagic)
	buf[4] = p.Version
	buf[5] = p.Kind
	binary.BigEndian.PutUint16(buf[6:8], p.Port)
	buf[8] = devByte
	copy(buf[9:25], p.ID[:])
	buf[25] = uint8(len(p.Name))
	copy(buf[announceHeaderLen:], p.Name)
	return buf, nil
}

// DecodeAnnounce strictly validates an untrusted announce packet.
func DecodeAnnounce(raw []byte) (AnnouncePacket, bool) {
	var zero AnnouncePacket
	if len(raw) < announceHeaderLen || len(raw) > announceMaxPacket {
		return zero, false
	}
	if string(raw[0:4]) != announceMagic || raw[4] != announceVersion {
		return zero, false
	}
	kind := raw[5]
	if kind != announceKindHello && kind != announceKindHere && kind != announceKindBye {
		return zero, false
	}
	port := binary.BigEndian.Uint16(raw[6:8])
	dev, ok := decodeDeviceKind(raw[8])
	if !ok {
		return zero, false
	}
	nameLen := int(raw[25])
	if nameLen > announceMaxLabelLen || announceHeaderLen+nameLen > len(raw) {
		return zero, false
	}
	// Reject non-zero trailing padding so callers cannot smuggle hidden data.
	for _, b := range raw[announceHeaderLen+nameLen:] {
		if b != 0 {
			return zero, false
		}
	}
	var name string
	if port == 0 {
		if dev != "" || nameLen != 0 {
			return zero, false
		}
	} else {
		if kind == announceKindBye {
			return zero, false
		}
		nameBytes := raw[announceHeaderLen : announceHeaderLen+nameLen]
		if !utf8.Valid(nameBytes) {
			return zero, false
		}
		name = string(nameBytes)
		if !cleanLabel(name) {
			return zero, false
		}
	}
	if kind == announceKindHere && port == 0 {
		return zero, false
	}
	var p AnnouncePacket
	p.Version = announceVersion
	p.Kind = kind
	p.Port = port
	p.Device = dev
	copy(p.ID[:], raw[9:25])
	p.Name = name
	return p, true
}

// AnnounceInterface describes one active private IPv4 LAN interface.
// Index may be 0 when the host OS does not expose interface indices (Android).
type AnnounceInterface struct {
	Name   string
	Index  int
	Addr   netip.Addr
	Prefix netip.Prefix
}

func (a AnnounceInterface) normalized() (AnnounceInterface, bool) {
	addr := a.Addr.Unmap()
	prefix := a.Prefix.Masked()
	if !addr.Is4() || !prefix.IsValid() || !prefix.Addr().Is4() || prefix.Bits() < 1 || !prefix.Contains(addr) {
		return AnnounceInterface{}, false
	}
	a.Addr = addr
	a.Prefix = prefix
	return a, true
}

func (a AnnounceInterface) broadcastAddr() (netip.Addr, bool) {
	if a.Prefix.Bits() >= 31 {
		return netip.Addr{}, false
	}
	return lastIPv4(a.Prefix), true
}

func (a AnnounceInterface) isNetworkOrBroadcast(ip netip.Addr) bool {
	if a.Prefix.Bits() >= 31 {
		return false
	}
	return ip == a.Prefix.Addr() || ip == lastIPv4(a.Prefix)
}

// AnnouncePacketMeta carries per-packet IPv4 ingress metadata when available.
type AnnouncePacketMeta struct {
	IfIndex int
	TTL     int
	Dst     netip.Addr
	HasMeta bool
}

// AnnounceTransport abstracts UDP multicast/broadcast/unicast sockets so the
// protocol can be tested deterministically with fake networks.
type AnnounceTransport interface {
	ReadFrom(buf []byte) (n int, from netip.AddrPort, meta AnnouncePacketMeta, err error)
	WriteTo(p []byte, to netip.AddrPort, ifIndex int, src netip.Addr) error
	JoinGroup(ifIndex int, name string, group netip.Addr) error
	LeaveGroup(ifIndex int, name string, group netip.Addr) error
	Close() error
}

// AnnounceEventKind reports changes to the live candidate table.
type AnnounceEventKind string

const (
	AnnounceAdded   AnnounceEventKind = "added"
	AnnounceUpdated AnnounceEventKind = "updated"
	AnnounceRemoved AnnounceEventKind = "removed"
)

// AnnounceEvent notifies callers immediately when a candidate arrives, moves,
// says goodbye, or expires.
type AnnounceEvent struct {
	Kind      AnnounceEventKind
	Candidate Candidate
	OldAddr   string
}

// AnnounceOptions configures an Announcer.
type AnnounceOptions struct {
	Port          int
	Group         netip.Addr
	Transport     AnnounceTransport
	AllowLoopback bool // tests only: allows 127.x.x.x sources and same-IP peers
	Multicast     *bool
	Now           func() time.Time
	Jitter        func() time.Duration
	Neighbors     func(AnnounceInterface) []netip.Addr // optional override; defaults to Linux /proc/net/arp
	OnEvent       func(AnnounceEvent)
}

// AnnounceState is the current advertising state of the local device.
type AnnounceState struct {
	Advertise bool // true only when visibility is "everyone"
	Name      string
	Device    string
	Port      uint16
}

type announceEntry struct {
	candidate Candidate
	source    netip.Addr
	id        [announceIDLen]byte
	lastSeen  time.Time
}

type scheduledReply struct {
	at      time.Time
	to      netip.AddrPort
	ifIndex int
	src     netip.Addr
	payload []byte
}

type rateBucket struct {
	pktWindow   time.Time
	pktCount    int
	replyWindow time.Time
	replyCount  int
}

// Announcer runs the fast UDP multicast + subnet broadcast discovery protocol.
// Candidates are unverified display hints only.
type Announcer struct {
	port          int
	group         netip.Addr
	transport     AnnounceTransport
	allowLoopback bool
	now           func() time.Time
	jitter        func() time.Duration
	neighbors     func(AnnounceInterface) []netip.Addr
	onEvent       func(AnnounceEvent)
	id            [announceIDLen]byte

	stepMu       sync.Mutex // one step at a time, so what is due was sent when it returns
	mu           sync.Mutex
	closed       bool
	multicastOn  bool
	state        AnnounceState
	interfaces   []AnnounceInterface
	joined       map[int]string // ifIndex -> name
	windowUntil  time.Time
	burstPending []time.Time
	nextRepeat   time.Time
	candidates   map[string]announceEntry // sourceIP + "\x00" + id
	replies      []scheduledReply
	readWindow   time.Time
	readCount    int
	replyWindow  time.Time
	replyCount   int
	srcLimits    map[netip.Addr]rateBucket
	wakeCh       chan struct{}

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	once   sync.Once
}

// StartAnnouncer starts the fast announce protocol on UDP AnnouncePort using
// the platform socket implementation (unless opts.Transport is provided).
// Failure to open a socket is returned so callers can fall back to DNS-SD/scan.
func StartAnnouncer(ctx context.Context, opts AnnounceOptions) (*Announcer, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	port := opts.Port
	if port == 0 {
		port = AnnouncePort
	}
	if port < 1 || port > 65535 {
		return nil, errors.New("invalid announce port")
	}
	group := opts.Group
	if !group.IsValid() {
		group = announceGroupAddr
	}
	if !group.Is4() || !group.IsMulticast() {
		return nil, errors.New("invalid announce multicast group")
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	jitterFn := opts.Jitter
	if jitterFn == nil {
		jitterFn = func() time.Duration {
			return time.Duration(mrand.Int64N(int64(announceMaxJitter) + 1))
		}
	}
	mcOn := true
	if opts.Multicast != nil {
		mcOn = *opts.Multicast
	}
	neighborsFn := opts.Neighbors
	if neighborsFn == nil {
		neighborsFn = systemARPNeighbors
	}
	tr := opts.Transport
	if tr == nil {
		var err error
		tr, err = openAnnounceTransport(port, opts.AllowLoopback)
		if err != nil {
			return nil, err
		}
	}
	var id [announceIDLen]byte
	_, _ = rand.Read(id[:])

	runCtx, cancel := context.WithCancel(ctx)
	a := &Announcer{
		port:          port,
		group:         group,
		transport:     tr,
		allowLoopback: opts.AllowLoopback,
		now:           nowFn,
		jitter:        jitterFn,
		neighbors:     neighborsFn,
		onEvent:       opts.OnEvent,
		id:            id,
		multicastOn:   mcOn,
		joined:        map[int]string{},
		candidates:    map[string]announceEntry{},
		srcLimits:     map[netip.Addr]rateBucket{},
		wakeCh:        make(chan struct{}, 1),
		ctx:           runCtx,
		cancel:        cancel,
	}
	a.wg.Add(2)
	go a.readLoop()
	go a.timerLoop()
	return a, nil
}

// ID returns this announcer's random per-start identifier.
func (a *Announcer) ID() [announceIDLen]byte {
	return a.id
}

func (a *Announcer) signal() {
	select {
	case a.wakeCh <- struct{}{}:
	default:
	}
}

// SetMulticastAvailable tells the announcer whether OS multicast (e.g. Android
// MulticastLock) is currently available. When false, multicast joins and sends
// are skipped while subnet broadcast and unicast replies continue working.
func (a *Announcer) SetMulticastAvailable(available bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.closed || a.multicastOn == available {
		a.mu.Unlock()
		return
	}
	a.multicastOn = available
	ifaces := slices.Clone(a.interfaces)
	joined := make(map[int]string, len(a.joined))
	for k, v := range a.joined {
		joined[k] = v
	}
	a.joined = map[int]string{}
	a.mu.Unlock()

	if !available {
		for idx, name := range joined {
			_ = a.transport.LeaveGroup(idx, name, a.group)
		}
		return
	}
	newJoined := map[int]string{}
	for _, iface := range ifaces {
		if iface.Index > 0 {
			if err := a.transport.JoinGroup(iface.Index, iface.Name, a.group); err == nil {
				newJoined[iface.Index] = iface.Name
			}
		}
	}
	a.mu.Lock()
	if !a.closed && a.multicastOn {
		a.joined = newJoined
	}
	a.mu.Unlock()
}

// SetState updates whether this device is visible ("everyone") and its hint
// fields. Turning advertising off immediately sends a goodbye and drops any
// queued replies; turning it on sends a burst.
func (a *Announcer) SetState(next AnnounceState) {
	if a == nil {
		return
	}
	if !next.Advertise || next.Port == 0 {
		next.Advertise = false
		next.Port = 0
		next.Name = ""
		next.Device = ""
	} else {
		next.Name = DisplayLabel(next.Name)
		if _, ok := encodeDeviceKind(next.Device); !ok {
			next.Device = ""
		}
	}
	now := a.now()
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	prev := a.state
	a.state = next
	turnedOff := prev.Advertise && !next.Advertise
	turnedOn := !prev.Advertise && next.Advertise
	changed := prev != next
	var byeIfaces []AnnounceInterface
	if turnedOff {
		a.replies = nil
		byeIfaces = slices.Clone(a.interfaces)
	}
	if turnedOn || (next.Advertise && changed) {
		a.queueBurstLocked(now)
	}
	a.mu.Unlock()

	if turnedOff {
		a.sendByeOn(byeIfaces)
	}
	a.signal()
}

// SetInterfaces updates the active private IPv4 LAN interfaces. Removed
// interfaces receive a goodbye (if advertising) and leave the multicast group;
// newly added or changed interfaces trigger a burst when visible or when a
// window is open.
func (a *Announcer) SetInterfaces(raw []AnnounceInterface) {
	if a == nil {
		return
	}
	var want []AnnounceInterface
	for _, item := range raw {
		if n, ok := item.normalized(); ok {
			want = append(want, n)
		}
	}
	sort.Slice(want, func(i, j int) bool {
		if want[i].Addr != want[j].Addr {
			return want[i].Addr.Less(want[j].Addr)
		}
		return want[i].Name < want[j].Name
	})

	now := a.now()
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	old := a.interfaces
	if slices.Equal(old, want) {
		a.mu.Unlock()
		return
	}
	var removed, added []AnnounceInterface
	for _, o := range old {
		if !slices.Contains(want, o) {
			removed = append(removed, o)
		}
	}
	for _, w := range want {
		if !slices.Contains(old, w) {
			added = append(added, w)
		}
	}
	adv := a.state.Advertise
	windowOpen := now.Before(a.windowUntil)
	mcOn := a.multicastOn
	a.interfaces = want
	// Drop queued replies bound to removed interfaces.
	if len(removed) > 0 && len(a.replies) > 0 {
		a.replies = slices.DeleteFunc(a.replies, func(r scheduledReply) bool {
			return slices.ContainsFunc(removed, func(rem AnnounceInterface) bool {
				return rem.Addr == r.src && rem.Index == r.ifIndex
			})
		})
	}
	if len(added) > 0 && (adv || windowOpen) {
		a.queueBurstLocked(now)
	}
	// Drop candidates that were only valid on removed subnets.
	var removedEvents []AnnounceEvent
	for k, e := range a.candidates {
		if !slices.ContainsFunc(want, func(w AnnounceInterface) bool { return w.Prefix.Contains(e.source) }) {
			delete(a.candidates, k)
			removedEvents = append(removedEvents, AnnounceEvent{Kind: AnnounceRemoved, Candidate: e.candidate})
		}
	}
	a.mu.Unlock()

	if adv && len(removed) > 0 {
		a.sendByeOn(removed)
	}
	for _, rem := range removed {
		if rem.Index > 0 {
			a.mu.Lock()
			_, wasJoined := a.joined[rem.Index]
			if wasJoined {
				delete(a.joined, rem.Index)
			}
			a.mu.Unlock()
			if wasJoined {
				_ = a.transport.LeaveGroup(rem.Index, rem.Name, a.group)
			}
		}
	}
	if mcOn {
		for _, add := range added {
			if add.Index > 0 {
				if err := a.transport.JoinGroup(add.Index, add.Name, a.group); err == nil {
					a.mu.Lock()
					if !a.closed && a.multicastOn && slices.Contains(a.interfaces, add) {
						a.joined[add.Index] = add.Name
					}
					a.mu.Unlock()
				}
			}
		}
	}
	a.emitEvents(removedEvents)
	a.signal()
}

// NoteWindowOpen marks a home screen as open and triggers an immediate burst
// when the window transitions from closed to open.
func (a *Announcer) NoteWindowOpen() {
	if a == nil {
		return
	}
	now := a.now()
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	wasOpen := now.Before(a.windowUntil)
	a.windowUntil = now.Add(announceWindowActiveTTL)
	if !wasOpen {
		a.queueBurstLocked(now)
		a.nextRepeat = now.Add(announceRepeatInterval)
	}
	a.mu.Unlock()
	if !wasOpen {
		a.signal()
	}
}

// Candidates returns a sorted snapshot of live (unexpired) hint candidates.
func (a *Announcer) Candidates() []Candidate {
	if a == nil {
		return nil
	}
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.candidatesLocked(now)
}

func (a *Announcer) candidatesLocked(now time.Time) []Candidate {
	byAddr := make(map[string]announceEntry, len(a.candidates))
	for _, e := range a.candidates {
		if now.Sub(e.lastSeen) > announceCandidateTTL {
			continue
		}
		if prev, exists := byAddr[e.candidate.Address]; !exists || e.lastSeen.After(prev.lastSeen) {
			byAddr[e.candidate.Address] = e
		}
	}
	out := make([]Candidate, 0, len(byAddr))
	for _, e := range byAddr {
		out = append(out, e.candidate)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Address != out[j].Address {
			return out[i].Address < out[j].Address
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Stop sends goodbye (if visible), closes the transport, and waits for loops.
func (a *Announcer) Stop() {
	if a == nil {
		return
	}
	a.once.Do(func() {
		a.mu.Lock()
		a.closed = true
		adv := a.state.Advertise
		ifaces := slices.Clone(a.interfaces)
		a.replies = nil
		a.burstPending = nil
		joined := make(map[int]string, len(a.joined))
		for k, v := range a.joined {
			joined[k] = v
		}
		a.joined = map[int]string{}
		a.mu.Unlock()

		if adv && len(ifaces) > 0 {
			a.sendByeOn(ifaces)
		}
		for idx, name := range joined {
			_ = a.transport.LeaveGroup(idx, name, a.group)
		}
		a.cancel()
		_ = a.transport.Close()
		a.wg.Wait()
	})
}

// step advances scheduled bursts, repeats, replies, and expiry using a.now().
// Normal operation runs it from timerLoop; package tests with a fake clock call it directly.
func (a *Announcer) step() (nextWait time.Duration) {
	a.stepMu.Lock()
	defer a.stepMu.Unlock()
	now := a.now()
	var sendHello bool
	var helloPayload []byte
	var ifaces []AnnounceInterface
	var mcOn bool
	var dueReplies []scheduledReply
	var expired []AnnounceEvent

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return 0
	}
	ifaces = slices.Clone(a.interfaces)
	mcOn = a.multicastOn

	// Drain due burst sends.
	remainingBurst := a.burstPending[:0]
	for _, at := range a.burstPending {
		if !at.After(now) {
			sendHello = true
		} else {
			remainingBurst = append(remainingBurst, at)
		}
	}
	a.burstPending = remainingBurst

	// Steady-state repeat only while a window is open.
	if now.Before(a.windowUntil) {
		if a.nextRepeat.IsZero() {
			a.nextRepeat = now.Add(announceRepeatInterval)
		} else if !a.nextRepeat.After(now) {
			sendHello = true
			a.nextRepeat = now.Add(announceRepeatInterval)
		}
	} else {
		a.nextRepeat = time.Time{}
	}

	if sendHello && len(ifaces) > 0 {
		helloPayload = a.buildHelloLocked()
	}

	// Drain due unicast replies.
	if len(a.replies) > 0 {
		rem := a.replies[:0]
		for _, r := range a.replies {
			if !r.at.After(now) {
				if a.state.Advertise {
					dueReplies = append(dueReplies, r)
				}
			} else {
				rem = append(rem, r)
			}
		}
		a.replies = rem
	}

	// Expire silent candidates.
	for k, e := range a.candidates {
		if now.Sub(e.lastSeen) >= announceCandidateTTL {
			delete(a.candidates, k)
			expired = append(expired, AnnounceEvent{Kind: AnnounceRemoved, Candidate: e.candidate})
		}
	}

	// Compute next wake time.
	var earliest time.Time
	consider := func(t time.Time) {
		if !t.IsZero() && (earliest.IsZero() || t.Before(earliest)) {
			earliest = t
		}
	}
	for _, t := range a.burstPending {
		consider(t)
	}
	consider(a.nextRepeat)
	for _, r := range a.replies {
		consider(r.at)
	}
	for _, e := range a.candidates {
		consider(e.lastSeen.Add(announceCandidateTTL))
	}
	a.mu.Unlock()

	if len(helloPayload) > 0 {
		a.sendToInterfaces(helloPayload, ifaces, mcOn)
	}
	for _, r := range dueReplies {
		// Re-check interface still exists before sending (handles loss mid-burst).
		a.mu.Lock()
		stillOpen := !a.closed && a.state.Advertise && slices.ContainsFunc(a.interfaces, func(i AnnounceInterface) bool {
			return i.Addr == r.src && i.Index == r.ifIndex
		})
		a.mu.Unlock()
		if !stillOpen {
			continue
		}
		_ = a.transport.WriteTo(r.payload, r.to, r.ifIndex, r.src)
	}
	a.emitEvents(expired)

	if earliest.IsZero() {
		return time.Hour
	}
	d := earliest.Sub(a.now())
	if d < 0 {
		return 0
	}
	return d
}

func (a *Announcer) queueBurstLocked(now time.Time) {
	a.burstPending = a.burstPending[:0]
	for _, delay := range announceBurstDelays {
		a.burstPending = append(a.burstPending, now.Add(delay))
	}
	if !a.nextRepeat.IsZero() {
		a.nextRepeat = now.Add(announceRepeatInterval)
	}
}

func (a *Announcer) buildHelloLocked() []byte {
	pkt := AnnouncePacket{
		Version: announceVersion,
		Kind:    announceKindHello,
		ID:      a.id,
	}
	if a.state.Advertise && a.state.Port > 0 {
		pkt.Port = a.state.Port
		pkt.Device = a.state.Device
		pkt.Name = a.state.Name
	}
	raw, err := EncodeAnnounce(pkt)
	if err != nil {
		return nil
	}
	return raw
}

func (a *Announcer) sendByeOn(ifaces []AnnounceInterface) {
	if len(ifaces) == 0 {
		return
	}
	raw, err := EncodeAnnounce(AnnouncePacket{
		Version: announceVersion,
		Kind:    announceKindBye,
		ID:      a.id,
	})
	if err != nil {
		return
	}
	a.mu.Lock()
	mcOn := a.multicastOn
	a.mu.Unlock()
	a.sendToInterfaces(raw, ifaces, mcOn)
}

func (a *Announcer) sendToInterfaces(payload []byte, ifaces []AnnounceInterface, mcOn bool) {
	groupDest := netip.AddrPortFrom(a.group, uint16(a.port))
	for _, iface := range ifaces {
		if a.ctx.Err() != nil {
			return
		}
		if mcOn {
			_ = a.transport.WriteTo(payload, groupDest, iface.Index, iface.Addr)
		}
		if bcast, ok := iface.broadcastAddr(); ok {
			_ = a.transport.WriteTo(payload, netip.AddrPortFrom(bcast, uint16(a.port)), iface.Index, iface.Addr)
		}
		// On Linux, also unicast hello/bye from the same socket to known ARP
		// neighbors so stateful hotspot firewalls let the reply back in.
		if a.neighbors != nil {
			seen := map[netip.Addr]bool{}
			sent := 0
			for _, ip := range a.neighbors(iface) {
				if a.ctx.Err() != nil {
					return
				}
				ip = ip.Unmap()
				if !ip.Is4() || !ip.IsPrivate() || ip == iface.Addr || !iface.Prefix.Contains(ip) || iface.isNetworkOrBroadcast(ip) || seen[ip] {
					continue
				}
				seen[ip] = true
				_ = a.transport.WriteTo(payload, netip.AddrPortFrom(ip, uint16(a.port)), iface.Index, iface.Addr)
				sent++
				if sent >= announceMaxARPNeighbors {
					break
				}
			}
		}
	}
}

func (a *Announcer) timerLoop() {
	defer a.wg.Done()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		wait := a.step()
		if a.ctx.Err() != nil {
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(wait)
		select {
		case <-a.ctx.Done():
			return
		case <-a.wakeCh:
		case <-timer.C:
		}
	}
}

func (a *Announcer) readLoop() {
	defer a.wg.Done()
	buf := make([]byte, announceMaxPacket+1)
	for a.ctx.Err() == nil {
		n, from, meta, err := a.transport.ReadFrom(buf)
		if err != nil {
			if a.ctx.Err() != nil {
				return
			}
			// Transient error on disappearing interface or OS buffer; keep listening.
			select {
			case <-a.ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
			continue
		}
		a.handlePacket(buf[:n], from, meta)
	}
}

func (a *Announcer) handlePacket(raw []byte, from netip.AddrPort, meta AnnouncePacketMeta) {
	now := a.now()
	if !from.IsValid() || from.Port() == 0 {
		return
	}
	src := from.Addr().Unmap()
	if !src.Is4() {
		return
	}
	if !a.allowLoopback && !src.IsPrivate() {
		return
	}
	if a.allowLoopback && !src.IsPrivate() && !src.IsLoopback() {
		return
	}

	// Global read flood cap and per-source accepted packet limit.
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if a.readWindow.IsZero() || now.Sub(a.readWindow) >= time.Second {
		a.readWindow, a.readCount = now, 0
	}
	a.readCount++
	if a.readCount > announceMaxReadsSec {
		a.mu.Unlock()
		return
	}
	if !a.allowSourcePacketLocked(now, src) {
		a.mu.Unlock()
		return
	}
	ifaces := slices.Clone(a.interfaces)
	a.mu.Unlock()

	pkt, ok := DecodeAnnounce(raw)
	if !ok {
		return
	}
	// Ignore our own packets (loopback or multicast reflection).
	if bytes.Equal(pkt.ID[:], a.id[:]) {
		return
	}

	// Match packet to an active local interface and validate ingress metadata.
	iface, ok := a.matchInterface(ifaces, src, meta, pkt.Kind)
	if !ok {
		return
	}

	key := src.String() + "\x00" + string(pkt.ID[:])
	var ev *AnnounceEvent
	queuedReply := false

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	switch pkt.Kind {
	case announceKindBye:
		if old, exists := a.candidates[key]; exists {
			delete(a.candidates, key)
			ev = &AnnounceEvent{Kind: AnnounceRemoved, Candidate: old.candidate}
		}
	case announceKindHello, announceKindHere:
		if pkt.Port > 0 {
			addr := netip.AddrPortFrom(src, pkt.Port).String()
			cand := Candidate{Name: pkt.Name, Address: addr}
			old, exists := a.candidates[key]
			if !exists {
				// Evict expired entries before checking per-source and global caps.
				perSrc := 0
				for k, e := range a.candidates {
					if now.Sub(e.lastSeen) >= announceCandidateTTL {
						delete(a.candidates, k)
						continue
					}
					if e.source == src {
						perSrc++
					}
				}
				if perSrc < announceMaxPerSrcCand && len(a.candidates) < announceMaxCandidates {
					a.candidates[key] = announceEntry{candidate: cand, source: src, id: pkt.ID, lastSeen: now}
					ev = &AnnounceEvent{Kind: AnnounceAdded, Candidate: cand}
				}
			} else {
				a.candidates[key] = announceEntry{candidate: cand, source: src, id: pkt.ID, lastSeen: now}
				if old.candidate.Address != cand.Address || old.candidate.Name != cand.Name {
					ev = &AnnounceEvent{Kind: AnnounceUpdated, Candidate: cand, OldAddr: old.candidate.Address}
				}
			}
		}
		if pkt.Kind == announceKindHello && a.state.Advertise && a.state.Port > 0 {
			queuedReply = a.maybeQueueReplyLocked(now, len(raw), from, iface)
		}
	}
	a.mu.Unlock()

	if ev != nil {
		a.emitEvents([]AnnounceEvent{*ev})
		a.signal()
	} else if queuedReply {
		a.signal()
	}
}

func (a *Announcer) matchInterface(ifaces []AnnounceInterface, src netip.Addr, meta AnnouncePacketMeta, kind uint8) (AnnounceInterface, bool) {
	if meta.HasMeta {
		if meta.TTL != 255 {
			return AnnounceInterface{}, false
		}
		if !meta.Dst.IsValid() {
			return AnnounceInterface{}, false
		}
		dst := meta.Dst.Unmap()
		for _, iface := range ifaces {
			if iface.Index > 0 && meta.IfIndex != iface.Index {
				continue
			}
			if !a.allowLoopback && src == iface.Addr {
				continue
			}
			if !iface.Prefix.Contains(src) || iface.isNetworkOrBroadcast(src) {
				continue
			}
			bcast, hasBcast := iface.broadcastAddr()
			switch kind {
			case announceKindHere:
				if dst != iface.Addr {
					continue
				}
			case announceKindHello, announceKindBye:
				if dst != a.group && dst != iface.Addr && (!hasBcast || dst != bcast) {
					continue
				}
			default:
				continue
			}
			return iface, true
		}
		return AnnounceInterface{}, false
	}
	// Fallback when platform socket cannot report IPv4 control metadata.
	for _, iface := range ifaces {
		if !a.allowLoopback && src == iface.Addr {
			continue
		}
		if iface.Prefix.Contains(src) && !iface.isNetworkOrBroadcast(src) {
			return iface, true
		}
	}
	return AnnounceInterface{}, false
}

func (a *Announcer) allowSourcePacketLocked(now time.Time, src netip.Addr) bool {
	bucket, exists := a.srcLimits[src]
	if !exists && len(a.srcLimits) >= announceMaxSrcBuckets {
		for k, b := range a.srcLimits {
			if now.Sub(b.pktWindow) >= time.Second && now.Sub(b.replyWindow) >= time.Second {
				delete(a.srcLimits, k)
			}
		}
		if len(a.srcLimits) >= announceMaxSrcBuckets {
			return false
		}
	}
	if bucket.pktWindow.IsZero() || now.Sub(bucket.pktWindow) >= time.Second {
		bucket.pktWindow, bucket.pktCount = now, 0
	}
	if bucket.pktCount >= announceMaxPktPerSrcSec {
		return false
	}
	bucket.pktCount++
	a.srcLimits[src] = bucket
	return true
}

func (a *Announcer) maybeQueueReplyLocked(now time.Time, queryLen int, to netip.AddrPort, iface AnnounceInterface) bool {
	if len(a.replies) >= announceMaxReplies {
		return false
	}
	// Global reply rate limit.
	if a.replyWindow.IsZero() || now.Sub(a.replyWindow) >= time.Second {
		a.replyWindow, a.replyCount = now, 0
	}
	if a.replyCount >= announceMaxRepliesSec {
		return false
	}
	// Per-source reply rate limit with bounded map.
	src := to.Addr().Unmap()
	bucket, exists := a.srcLimits[src]
	if !exists && len(a.srcLimits) >= announceMaxSrcBuckets {
		for k, b := range a.srcLimits {
			if now.Sub(b.pktWindow) >= time.Second && now.Sub(b.replyWindow) >= time.Second {
				delete(a.srcLimits, k)
			}
		}
		if len(a.srcLimits) >= announceMaxSrcBuckets {
			return false
		}
	}
	if bucket.replyWindow.IsZero() || now.Sub(bucket.replyWindow) >= time.Second {
		bucket.replyWindow, bucket.replyCount = now, 0
	}
	if bucket.replyCount >= announceMaxPerSrcSec {
		return false
	}
	reply, err := EncodeAnnounce(AnnouncePacket{
		Version: announceVersion,
		Kind:    announceKindHere,
		Port:    a.state.Port,
		Device:  a.state.Device,
		ID:      a.id,
		Name:    a.state.Name,
	})
	// No amplification: refuse to send a reply larger than 2x the question.
	if err != nil || len(reply) == 0 || len(reply) > 2*queryLen {
		return false
	}
	bucket.replyCount++
	a.srcLimits[src] = bucket
	a.replyCount++
	delay := a.jitter()
	if delay < 0 {
		delay = 0
	}
	if delay > announceMaxJitter {
		delay = announceMaxJitter
	}
	a.replies = append(a.replies, scheduledReply{
		at:      now.Add(delay),
		to:      to,
		ifIndex: iface.Index,
		src:     iface.Addr,
		payload: reply,
	})
	return true
}

func (a *Announcer) emitEvents(events []AnnounceEvent) {
	if a.onEvent == nil || len(events) == 0 {
		return
	}
	for _, ev := range events {
		a.onEvent(ev)
	}
}
