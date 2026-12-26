// Package remote connects two paired devices directly when they are not on
// the same network. Public servers introduce them and see nothing readable;
// files only ever travel between the two devices.
package remote

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"maps"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/pion/transport/v5"
)

const (
	offerWait     = 14 * time.Second
	relayWait     = 8 * time.Second
	attemptFirst  = 5 * time.Second
	attemptMax    = 5 * time.Minute
	wantedFor     = 2 * time.Minute // keep servers open this long after a request
	helloWindow   = time.Minute
	defaultIdle   = 3 * time.Minute
	maxPairs      = 64
	maxRemembered = 1024 // messages per pair
)

// Offers are repeated because servers do not store them.
var offerRepeat = []time.Duration{3 * time.Second, 5 * time.Second}

var ErrUnreachable = errors.New("no direct connection to this device")

type Options struct {
	Cert tls.Certificate
	// Hosts lists this device's own Wi-Fi and Ethernet addresses. Public
	// addresses are found separately.
	Hosts func() []netip.Prefix
	// OnLink reports that a direct connection opened or closed, OnHello that
	// a device has just come online. Neither may wait for Close.
	OnLink  func(pin string, up bool)
	OnHello func(pin string)

	Relays []string // empty means the built-in public servers
	STUN   []string
	Idle   time.Duration

	Test TestOptions
}

// TestOptions replace the outside world. All are zero outside tests.
type TestOptions struct {
	Loopback bool // both devices are on this machine
	WrapUDP  func(transport.UDPConn) transport.UDPConn
	HTTP     *http.Client
	Now      func() time.Time
}

// Node keeps the direct connections of one device. It is a net.Listener for
// the streams paired devices open.
type Node struct {
	opt      Options
	own      string
	http     *http.Client
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	incoming chan net.Conn

	mu      sync.Mutex
	wake    chan struct{} // closed and replaced on every change
	pairs   map[string]*pair
	accept  bool
	relays  []*relay
	conns   []*relayConn
	closers map[any]func()
	epoch   int // counts network changes
	started time.Time
	noUDP   bool // no server saw an address of this device last time
}

type pair struct {
	pin     string
	secret  Secret
	ctx     context.Context
	cancel  context.CancelFunc
	link    *link
	session *session
	wanted  time.Time
	fails   int
	next    time.Time
	hello   time.Time
	seen    map[[nonceSize]byte]time.Time
}

// session is one attempt to connect.
type session struct {
	id     string
	offers bool // this device asked
	cancel context.CancelFunc
	answer chan message
	again  chan struct{} // the other side has not heard us
}

// Start makes no outside contact until there is a paired device to reach.
func Start(opt Options) *Node {
	if len(opt.Relays) == 0 {
		opt.Relays = defaultRelays
	}
	if len(opt.STUN) == 0 {
		opt.STUN = defaultSTUN
	}
	if opt.Idle == 0 {
		opt.Idle = defaultIdle
	}
	if opt.Test.Now == nil {
		opt.Test.Now = time.Now
	}
	if opt.Test.HTTP == nil {
		opt.Test.HTTP = &http.Client{Transport: &http.Transport{TLSHandshakeTimeout: 8 * time.Second, DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10,
			DialContext: (&net.Dialer{Timeout: 8 * time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	n := &Node{opt: opt, own: fingerprint(opt.Cert.Certificate[0]), http: opt.Test.HTTP, incoming: make(chan net.Conn),
		wake: make(chan struct{}), pairs: map[string]*pair{}, closers: map[any]func(){}, started: time.Now()}
	n.ctx, n.cancel = context.WithCancel(context.Background())
	for _, i := range mathrand.Perm(len(opt.Relays)) {
		n.relays = append(n.relays, &relay{url: opt.Relays[i]})
	}
	for range min(relaysAtOnce, len(n.relays)) {
		n.wg.Go(n.relaySlot)
	}
	n.wg.Go(n.tidy)
	return n
}

func (n *Node) wakeChan() chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.wake
}

func (n *Node) wakeLocked() {
	close(n.wake)
	n.wake = make(chan struct{})
}

// Close ends every connection and waits until nothing is left running.
func (n *Node) Close() error {
	n.Stop()
	n.wg.Wait()
	return nil
}

// Stop ends every connection now.
func (n *Node) Stop() {
	n.cancel()
	n.mu.Lock()
	links := n.linksLocked()
	n.pairs = map[string]*pair{}
	n.mu.Unlock()
	for _, l := range links {
		l.close()
	}
}

func (n *Node) linksLocked() (out []*link) {
	for _, p := range n.pairs {
		if p.link != nil {
			out = append(out, p.link)
		}
	}
	return out
}

func (n *Node) Accept() (net.Conn, error) {
	select {
	case c := <-n.incoming:
		return c, nil
	case <-n.ctx.Done():
		return nil, net.ErrClosed
	}
}
func (n *Node) Addr() net.Addr { return peerAddr{} }

// SetPairs replaces the devices that may connect. One that is gone or has a
// new secret is cut off. It does not wait, so locks may be held.
func (n *Node) SetPairs(want map[string]Secret) {
	n.mu.Lock()
	defer n.mu.Unlock()
	changed := false
	for pin, p := range n.pairs {
		if s, ok := want[pin]; ok && s == p.secret {
			continue
		}
		changed = true
		n.dropLocked(p)
	}
	for _, pin := range slices.Sorted(maps.Keys(want)) {
		if n.pairs[pin] != nil || pin == n.own || len(n.pairs) >= maxPairs || n.ctx.Err() != nil {
			continue
		}
		changed = true
		p := &pair{pin: pin, secret: want[pin], seen: map[[nonceSize]byte]time.Time{}}
		p.ctx, p.cancel = context.WithCancel(n.ctx)
		n.pairs[pin] = p
	}
	if changed {
		n.wakeLocked()
	}
}

func (n *Node) dropLocked(p *pair) {
	p.cancel()
	delete(n.pairs, p.pin)
	if l := p.link; l != nil {
		n.wg.Go(l.close)
	}
}

// Drop cuts off one device now.
func (n *Node) Drop(pin string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if p := n.pairs[pin]; p != nil {
		n.dropLocked(p)
		n.wakeLocked()
	}
}

// SetAccept says whether paired devices may start anything here. Turning it
// off also cuts what they have started.
func (n *Node) SetAccept(on bool) {
	n.mu.Lock()
	if n.accept == on {
		n.mu.Unlock()
		return
	}
	n.accept = on
	links := n.linksLocked()
	n.wakeLocked()
	if on {
		n.started = time.Now()
		for _, c := range n.conns {
			n.greetLocked(c)
		}
	}
	n.mu.Unlock()
	if !on {
		for _, l := range links {
			l.dropInbound()
		}
	}
}

// NetworkChanged reconnects to the servers and tries every device again. Live
// connections stay if they still work; otherwise they end by themselves.
func (n *Node) NetworkChanged() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.epoch++
	n.started, n.noUDP = time.Now(), false
	for _, stop := range n.closers {
		stop()
	}
	for _, r := range n.relays {
		r.fails, r.next = 0, time.Time{}
	}
	for _, p := range n.pairs {
		p.fails, p.next = 0, time.Time{}
		if p.session != nil {
			p.session.cancel()
		}
	}
	n.wakeLocked()
}

// State is connecting, ready or blocked.
func (n *Node) State() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.linksLocked()) > 0 {
		return "ready"
	}
	if len(n.conns) > 0 || !n.needRelaysLocked() {
		if n.noUDP {
			return "blocked"
		}
		return "ready"
	}
	for _, r := range n.relays {
		if r.fails == 0 {
			return "connecting"
		}
	}
	return "blocked"
}

// Up tells whether there is a live connection to a device.
func (n *Node) Up(pin string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	p := n.pairs[pin]
	return p != nil && p.link != nil && p.link.alive()
}

// Near tells whether the connection to a device stays within a network this
// device is on, as when only a firewall keeps the two apart.
func (n *Node) Near(pin string) bool {
	n.mu.Lock()
	var l *link
	if p := n.pairs[pin]; p != nil {
		l = p.link
	}
	n.mu.Unlock()
	if l == nil {
		return false
	}
	pair, err := l.agent.GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return false
	}
	ip, err := netip.ParseAddr(pair.Remote.Address())
	return err == nil && slices.ContainsFunc(n.opt.Hosts(), func(own netip.Prefix) bool { return own.Contains(ip.Unmap()) })
}

// Want starts connecting to a device in the background, unless that was tried
// a moment ago.
func (n *Node) Want(pin string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if p := n.pairs[pin]; p != nil {
		n.wantLocked(p)
	}
}

func (n *Node) wantLocked(p *pair) {
	fresh := time.Since(p.wanted) < wantedFor
	p.wanted = time.Now()
	if !fresh {
		n.wakeLocked() // the servers may be needed now
	}
	if p.link != nil && p.link.alive() || p.session != nil || time.Now().Before(p.next) || n.ctx.Err() != nil {
		return
	}
	n.startLocked(p, &session{id: newSession(), offers: true}, message{})
}

// Dial opens a stream to a device, connecting first if needed.
func (n *Node) Dial(ctx context.Context, pin string) (net.Conn, error) {
	for {
		n.mu.Lock()
		p := n.pairs[pin]
		if p == nil {
			n.mu.Unlock()
			return nil, ErrUnreachable
		}
		n.wantLocked(p)
		l, busy, wake := p.link, p.session != nil, n.wake
		n.mu.Unlock()
		if l != nil && l.alive() {
			return l.open(ctx)
		}
		if !busy {
			return nil, ErrUnreachable
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-n.ctx.Done():
			return nil, ErrUnreachable
		case <-wake:
		}
	}
}

func newSession() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never returns an error
	return hex.EncodeToString(b[:])
}

func (n *Node) needRelaysLocked() bool {
	if n.ctx.Err() != nil {
		return false
	}
	for _, p := range n.pairs {
		if n.accept || p.session != nil || time.Since(p.wanted) < wantedFor {
			return true
		}
	}
	return false
}

// listenDays covers the change of day for two clocks that differ a little.
func (n *Node) listenDays() []int64 {
	now := n.opt.Test.Now()
	return slices.Compact([]int64{dayOf(now.Add(-time.Hour)), dayOf(now.Add(time.Hour))})
}

func (n *Node) topicsLocked() []string {
	out := []string{}
	for _, p := range n.pairs {
		for _, day := range n.listenDays() {
			out = append(out, topicFor(p.secret, p.pin, n.own, day))
		}
	}
	slices.Sort(out)
	return out
}

func (n *Node) sealLocked(p *pair, m message) (outgoing, error) {
	now := n.opt.Test.Now()
	m.At = now.UnixMilli()
	text, err := seal(p.secret, n.own, p.pin, dayOf(now), m)
	return outgoing{topicFor(p.secret, n.own, p.pin, dayOf(now)), text}, err
}

// publish hands a message to every connected server and returns how many.
func (n *Node) publish(p *pair, m message) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	out, err := n.sealLocked(p, m)
	if err != nil {
		return 0
	}
	sent := 0
	for _, c := range n.conns {
		select {
		case c.send <- out:
			sent++
		default:
		}
	}
	return sent
}

// greetLocked tells paired devices that this one is online, so something they
// are waiting to send can go now.
func (n *Node) greetLocked(c *relayConn) {
	if !n.accept || time.Since(n.started) > helloWindow {
		return
	}
	for _, p := range n.pairs {
		if out, err := n.sealLocked(p, message{Kind: "hello"}); err == nil {
			select {
			case c.send <- out:
			default:
			}
		}
	}
}

func (n *Node) relayUp(c *relayConn) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.conns = append(n.conns, c)
	n.greetLocked(c)
	n.wakeLocked()
}

func (n *Node) relayDown(c *relayConn) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.conns = slices.DeleteFunc(n.conns, func(o *relayConn) bool { return o == c })
	n.wakeLocked()
}

// receive handles one message a server passed on. Anything not made by the
// paired device, too old or seen before is dropped.
func (n *Node) receive(topic, text string) {
	n.mu.Lock()
	var from *pair
	var day int64
	for _, p := range n.pairs {
		for _, d := range n.listenDays() {
			if topicFor(p.secret, p.pin, n.own, d) == topic {
				from, day = p, d
			}
		}
	}
	n.mu.Unlock()
	if from == nil {
		return
	}
	m, nonce, err := open(from.secret, from.pin, n.own, day, text)
	if err != nil {
		return
	}
	now := n.opt.Test.Now()
	if age := now.Sub(time.UnixMilli(m.At)); age > maxSkew || age < -maxSkew {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	p := n.pairs[from.pin]
	if p != from {
		return
	}
	if _, again := p.seen[nonce]; again {
		return
	}
	if len(p.seen) >= maxRemembered {
		maps.DeleteFunc(p.seen, func(_ [nonceSize]byte, at time.Time) bool { return now.Sub(at) > 2*maxSkew })
		if len(p.seen) >= maxRemembered {
			return
		}
	}
	p.seen[nonce] = now
	switch m.Kind {
	case "hello":
		if time.Since(p.hello) < 10*time.Second {
			return
		}
		p.hello, p.fails, p.next = time.Now(), 0, time.Time{}
		if time.Since(p.wanted) < wantedFor {
			n.wantLocked(p)
		}
		if n.opt.OnHello != nil {
			n.wg.Go(func() { n.opt.OnHello(p.pin) })
		}
	case "offer":
		if m.Session == "" || !n.accept && time.Since(p.wanted) > wantedFor || p.link != nil && p.link.session == m.Session {
			return
		}
		if s := p.session; s != nil {
			// Already answering this one, or both asked at once and the lower
			// identity's request counts. Either way, say it again.
			if s.id == m.Session || s.offers && n.own < p.pin {
				select {
				case s.again <- struct{}{}:
				default:
				}
				return
			}
			s.cancel()
		}
		n.startLocked(p, &session{id: m.Session}, m)
	case "answer":
		if s := p.session; s != nil && s.offers && s.id == m.Session {
			select {
			case s.answer <- m:
			default:
			}
		}
	}
}

func (n *Node) startLocked(p *pair, s *session, offer message) {
	var ctx context.Context
	ctx, s.cancel = context.WithCancel(p.ctx)
	s.answer, s.again = make(chan message, 1), make(chan struct{}, 1)
	p.session = s
	n.wakeLocked()
	n.wg.Go(func() {
		l, err := n.negotiate(ctx, p, s, offer)
		n.finish(ctx, p, s, l, err)
		s.cancel()
	})
}

func (n *Node) negotiate(ctx context.Context, p *pair, s *session, them message) (*link, error) {
	if s.offers && !n.awaitRelay(ctx) {
		return nil, ErrUnreachable
	}
	agent, ufrag, pwd, addrs, public, err := n.gather(ctx)
	if ctx.Err() == nil {
		n.mu.Lock()
		n.noUDP = !public
		n.mu.Unlock()
	}
	if err != nil {
		return nil, err
	}
	kind := "answer"
	if s.offers {
		kind = "offer"
	}
	say := func() { n.publish(p, message{Kind: kind, Session: s.id, Ufrag: ufrag, Pwd: pwd, Addrs: addrs}) }
	say()
	if s.offers {
		if them, err = awaitAnswer(ctx, s, say); err != nil {
			_ = agent.Close()
			return nil, err
		}
	} else {
		// Our answer may have been lost while we already try to connect.
		repeat, stop := context.WithCancel(ctx)
		defer stop()
		n.wg.Go(func() {
			for i := 0; i < len(offerRepeat); i++ {
				select {
				case <-repeat.Done():
					return
				case <-s.again:
					say()
				}
			}
		})
	}
	l, err := n.connect(ctx, p.pin, agent, them)
	if err == nil {
		l.session = s.id
	}
	return l, err
}

func awaitAnswer(ctx context.Context, s *session, say func()) (message, error) {
	limit := time.NewTimer(offerWait)
	defer limit.Stop()
	said := 0
	next := time.NewTimer(offerRepeat[0])
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return message{}, ctx.Err()
		case <-limit.C:
			return message{}, ErrUnreachable
		case m := <-s.answer:
			return m, nil
		case <-s.again:
			if said > 2*len(offerRepeat) {
				continue
			}
		case <-next.C:
			if said+1 < len(offerRepeat) {
				next.Reset(offerRepeat[said+1])
			}
		}
		said++
		say()
	}
}

func (n *Node) awaitRelay(ctx context.Context) bool {
	limit := time.NewTimer(relayWait)
	defer limit.Stop()
	for {
		n.mu.Lock()
		up, wake := len(n.conns) > 0, n.wake
		n.mu.Unlock()
		if up {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-limit.C:
			return false
		case <-wake:
		}
	}
}

func (n *Node) finish(ctx context.Context, p *pair, s *session, l *link, err error) {
	n.mu.Lock()
	current := p.session == s
	if current {
		p.session = nil
	}
	if err != nil {
		if current && s.offers && ctx.Err() == nil {
			p.fails++
			p.next = time.Now().Add(backoff(p.fails, attemptFirst, attemptMax))
		}
		n.wakeLocked()
		n.mu.Unlock()
		return
	}
	if p.ctx.Err() != nil || n.pairs[p.pin] != p {
		n.mu.Unlock()
		l.close()
		return
	}
	old := p.link
	p.link, p.fails, p.next = l, 0, time.Time{}
	n.wg.Go(func() { n.serve(p, l) })
	n.wakeLocked()
	n.mu.Unlock()
	if old != nil {
		old.close()
	}
}

// serve hands over what the other device starts until the link ends.
func (n *Node) serve(p *pair, l *link) {
	defer l.close()
	if n.opt.OnLink != nil {
		n.wg.Go(func() { n.opt.OnLink(p.pin, true) })
	}
	for {
		stream, err := l.conn.AcceptStream(p.ctx)
		if err != nil {
			break
		}
		c := l.track(stream, true)
		n.mu.Lock()
		ok := n.accept && n.pairs[p.pin] == p
		n.mu.Unlock()
		if ok {
			select {
			case n.incoming <- c:
				continue
			case <-p.ctx.Done():
			case <-l.conn.Context().Done():
			}
		}
		c.CancelWrite(closedNormally)
		_ = c.Close()
	}
	l.close()
	n.mu.Lock()
	last := p.link == l
	if last {
		p.link = nil
		n.wakeLocked()
	}
	n.mu.Unlock()
	if last && n.opt.OnLink != nil {
		n.opt.OnLink(p.pin, false)
	}
}

// tidy closes idle connections and follows the change of day.
func (n *Node) tidy() {
	tick := time.NewTicker(min(15*time.Second, n.opt.Idle/2))
	defer tick.Stop()
	for {
		select {
		case <-n.ctx.Done():
			return
		case <-tick.C:
		}
		n.mu.Lock()
		var idle []*link
		for _, l := range n.linksLocked() {
			if l.idleFor() > n.opt.Idle {
				idle = append(idle, l)
			}
		}
		n.wakeLocked() // topics change with the day
		n.mu.Unlock()
		for _, l := range idle {
			l.close()
		}
	}
}
