package remote

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/quic-go/quic-go"
)

const (
	alpn           = "device-share-direct/1"
	gatherTime     = 3 * time.Second
	gatherSettle   = 400 * time.Millisecond // wait for more after the first public address
	handshakeTime  = 8 * time.Second
	linkSilence    = 20 * time.Second // a link that says nothing this long is gone
	streamsAtOnce  = 32
	closedNormally = 0
)

var (
	errNoAddress = errors.New("no usable address")
	errIdentity  = errors.New("a different device answered")
)

// link is a live direct connection to one paired device.
type link struct {
	pin     string
	session string
	agent   *ice.Agent
	quic    *quic.Transport
	conn    *quic.Conn
	close   func() // safe to call more than once

	mu      sync.Mutex
	streams map[*Conn]bool // true when the other device opened it
	used    time.Time
}

// Conn is one stream of a link. The peer TLS and HTTP code runs on it exactly
// as it does on a TCP connection.
type Conn struct {
	*quic.Stream
	link    *link
	writing sync.Mutex
	once    sync.Once
}

// Peer is the certificate fingerprint of the device at the other end, proven
// when the link was made.
func (c *Conn) Peer() string         { return c.link.pin }
func (c *Conn) LocalAddr() net.Addr  { return peerAddr{} }
func (c *Conn) RemoteAddr() net.Addr { return peerAddr{} }

func (c *Conn) Write(b []byte) (int, error) {
	c.writing.Lock()
	defer c.writing.Unlock()
	return c.Stream.Write(b)
}

func (c *Conn) Close() error {
	c.once.Do(func() {
		c.CancelRead(closedNormally)
		if c.writing.TryLock() {
			_ = c.Stream.Close() // what was written still arrives
			c.writing.Unlock()
		} else {
			c.CancelWrite(closedNormally)
		}
		c.link.mu.Lock()
		delete(c.link.streams, c)
		c.link.used = time.Now()
		c.link.mu.Unlock()
	})
	return nil
}

func (l *link) track(s *quic.Stream, inbound bool) *Conn {
	c := &Conn{Stream: s, link: l}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.streams[c], l.used = inbound, time.Now()
	return c
}

func (l *link) open(ctx context.Context) (*Conn, error) {
	s, err := l.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	return l.track(s, false), nil
}

// dropInbound cuts everything the other device started.
func (l *link) dropInbound() {
	l.mu.Lock()
	var cut []*Conn
	for c, inbound := range l.streams {
		if inbound {
			cut = append(cut, c)
		}
	}
	l.mu.Unlock()
	for _, c := range cut {
		c.CancelWrite(closedNormally)
		_ = c.Close()
	}
}

func (l *link) idleFor() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.streams) > 0 {
		return 0
	}
	return time.Since(l.used)
}

func (l *link) alive() bool { return l.conn.Context().Err() == nil }

// stunServers looks the names up here, so turning the feature off also stops
// a lookup that is under way.
func (n *Node) stunServers(ctx context.Context) []*stun.URI {
	ctx, cancel := context.WithTimeout(ctx, gatherTime)
	defer cancel()
	found := make([][]*stun.URI, len(n.opt.STUN))
	var wg sync.WaitGroup
	for i, server := range n.opt.STUN {
		wg.Go(func() {
			host, port, err := net.SplitHostPort(server)
			if err != nil {
				return
			}
			num, err := strconv.Atoi(port)
			if err != nil {
				return
			}
			all, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return
			}
			var v4, v6 bool
			for _, ip := range all {
				ip = ip.Unmap()
				if ip.Is4() && !v4 || ip.Is6() && !v6 {
					v4, v6 = v4 || ip.Is4(), v6 || ip.Is6()
					found[i] = append(found[i], &stun.URI{Scheme: stun.SchemeTypeSTUN, Host: ip.String(), Port: num, Proto: stun.ProtoTypeUDP})
				}
			}
		})
	}
	wg.Wait()
	return slices.Concat(found...)
}

// gather opens the sockets and learns under which addresses they can be
// reached. public says whether any server answered.
func (n *Node) gather(ctx context.Context) (agent *ice.Agent, ufrag, pwd string, addrs []string, public bool, err error) {
	servers := n.stunServers(ctx)
	if ctx.Err() != nil {
		return nil, "", "", nil, false, ctx.Err()
	}
	opts := []ice.AgentOption{
		ice.WithNet(&hostNet{hosts: n.opt.Hosts(), wrap: n.opt.Test.WrapUDP}),
		ice.WithUrls(servers),
		ice.WithNetworkTypes([]ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6}),
		ice.WithCandidateTypes([]ice.CandidateType{ice.CandidateTypeHost, ice.CandidateTypeServerReflexive}),
		ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled),
		ice.WithSTUNGatherTimeout(gatherTime),
		ice.WithDisconnectedTimeout(6 * time.Second),
		ice.WithFailedTimeout(8 * time.Second),
		ice.WithMaxBindingRequests(20), // the other side may start seconds later
	}
	if n.opt.Test.Loopback {
		opts = append(opts, ice.WithIncludeLoopback())
	}
	if agent, err = ice.NewAgentWithOptions(opts...); err != nil {
		return nil, "", "", nil, false, err
	}
	fail := func(err error) (*ice.Agent, string, string, []string, bool, error) {
		_ = agent.Close()
		return nil, "", "", nil, public, err
	}
	if ufrag, pwd, err = agent.GetLocalUserCredentials(); err != nil {
		return fail(err)
	}
	found := make(chan ice.Candidate, 64)
	if err = agent.OnCandidate(func(c ice.Candidate) {
		select {
		case found <- c:
		default:
		}
	}); err != nil {
		return fail(err)
	}
	if err = agent.GatherCandidates(); err != nil {
		return fail(err)
	}
	enough := time.After(gatherTime + time.Second)
	for {
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-enough:
		case c := <-found:
			if c == nil {
				break
			}
			kind := "h"
			if c.Type() == ice.CandidateTypeServerReflexive {
				kind = "s"
				if !public {
					public, enough = true, time.After(gatherSettle)
				}
			}
			if a := kind + net.JoinHostPort(c.Address(), strconv.Itoa(c.Port())); len(addrs) < maxCandidates && !slices.Contains(addrs, a) {
				addrs = append(addrs, a)
			}
			continue
		}
		if len(addrs) == 0 {
			return fail(errNoAddress)
		}
		return agent, ufrag, pwd, addrs, public, nil
	}
}

// candidate reads one address the other device says it has.
func (n *Node) candidate(s string) (ice.Candidate, error) {
	kind, rest := "", ""
	if s != "" {
		kind, rest = s[:1], s[1:]
	}
	ap, err := netip.ParseAddrPort(rest)
	if err != nil || ap.Port() == 0 {
		return nil, errNoAddress
	}
	ip := ap.Addr().Unmap()
	if ip.Zone() != "" || !ip.IsGlobalUnicast() && !(n.opt.Test.Loopback && ip.IsLoopback()) {
		return nil, errNoAddress
	}
	switch kind {
	case "h":
		return ice.NewCandidateHost(&ice.CandidateHostConfig{Network: "udp", Address: ip.String(), Port: int(ap.Port()), Component: ice.ComponentRTP})
	case "s":
		related := "0.0.0.0"
		if ip.Is6() {
			related = "::"
		}
		return ice.NewCandidateServerReflexive(&ice.CandidateServerReflexiveConfig{Network: "udp", Address: ip.String(), Port: int(ap.Port()), Component: ice.ComponentRTP, RelAddr: related, RelPort: 9})
	}
	return nil, errNoAddress
}

// tls13 proves this device and accepts only the one it is paired with.
func (n *Node) tls13(pin string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{n.opt.Cert}, NextProtos: []string{alpn},
		ClientAuth: tls.RequireAnyClientCert, SessionTicketsDisabled: true,
		InsecureSkipVerify: true, // The exact certificate is checked below.
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) != 1 {
				return errIdentity
			}
			if sum := sha256.Sum256(raw[0]); hex.EncodeToString(sum[:]) != pin {
				return errIdentity
			}
			return nil
		}}
}

// connect finds a way through with the other device's addresses, then checks
// both certificates. It takes over agent.
func (n *Node) connect(ctx context.Context, pin string, agent *ice.Agent, them message) (*link, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTime+4*time.Second)
	defer cancel()
	fail := func(err error) (*link, error) { _ = agent.Close(); return nil, err }
	usable := 0
	for _, a := range them.Addrs {
		if c, err := n.candidate(a); err == nil && agent.AddRemoteCandidate(c) == nil {
			usable++
		}
	}
	if usable == 0 {
		return fail(errNoAddress)
	}
	gone := make(chan struct{})
	var once sync.Once
	if err := agent.OnConnectionStateChange(func(s ice.ConnectionState) {
		if s == ice.ConnectionStateFailed || s == ice.ConnectionStateClosed {
			once.Do(func() { close(gone) })
		}
	}); err != nil {
		return fail(err)
	}
	// Both devices must agree who leads, so it does not depend on who called.
	leads := n.own < pin
	join := agent.Accept
	if leads {
		join = agent.Dial
	}
	pair, err := join(ctx, them.Ufrag, them.Pwd)
	if err != nil {
		return fail(err)
	}
	tr := &quic.Transport{Conn: packetConn{pair, gone}}
	cfg := &quic.Config{HandshakeIdleTimeout: handshakeTime, MaxIdleTimeout: linkSilence, KeepAlivePeriod: linkSilence / 3,
		MaxIncomingStreams: streamsAtOnce, MaxIncomingUniStreams: -1, InitialPacketSize: 1200}
	fail = func(err error) (*link, error) { _ = agent.Close(); _ = tr.Close(); return nil, err }
	var conn *quic.Conn
	if leads {
		conn, err = tr.Dial(ctx, peerAddr{}, n.tls13(pin), cfg)
	} else {
		var ln *quic.Listener
		if ln, err = tr.Listen(n.tls13(pin), cfg); err == nil {
			conn, err = ln.Accept(ctx)
			_ = ln.Close() // one connection, no more
		}
	}
	if err != nil {
		return fail(err)
	}
	// Accept returns a finished handshake, and so does Dial. Still, nothing is
	// handed out unless the certificate that was checked is there.
	if certs := conn.ConnectionState().TLS.PeerCertificates; len(certs) != 1 || fingerprint(certs[0].Raw) != pin {
		_ = conn.CloseWithError(closedNormally, "")
		return fail(errIdentity)
	}
	l := &link{pin: pin, agent: agent, quic: tr, conn: conn, streams: map[*Conn]bool{}, used: time.Now()}
	l.close = sync.OnceFunc(func() {
		_ = conn.CloseWithError(closedNormally, "")
		_ = agent.Close()
		_ = tr.Close()
	})
	n.wg.Go(func() {
		select {
		case <-gone:
		case <-conn.Context().Done():
		}
		l.close()
	})
	return l, nil
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}
