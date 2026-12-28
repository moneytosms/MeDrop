package core

import (
	"context"
	"encoding/hex"
	"net"
	"net/netip"
	"os"
	"slices"
	"syscall"
	"time"
)

const (
	// How long one send waits for a connection. It keeps being made in the
	// background, and the send goes as soon as it is there.
	remoteDialWait  = 8 * time.Second
	remoteRecheck   = time.Minute
	remoteProbeTime = 4 * time.Second
)

type peerDial = func(context.Context, string, string) (net.Conn, error)

// remoteRoute is the address that stands for a device wherever it is. It is
// in a private range nobody uses, made from the device's identity, and only
// dialRoute knows what to do with it. Whatever takes a peer address works.
func remoteRoute(pin string) string {
	b, err := hex.DecodeString(pin)
	if err != nil || len(b) != 32 {
		return ""
	}
	ip := append(net.IP{0xfd, 0x6b, 0x1f, 0x0e, 0x93, 0xc4, 0, 0}, b[:8]...)
	return net.JoinHostPort(ip.String(), "1")
}

// routeVia names the way a ready device was reached.
func routeVia(pin string, seen presence) string {
	if seen.route == remoteRoute(pin) && !seen.near {
		return "internet"
	}
	if ap, err := netip.ParseAddrPort(seen.route); err == nil && pairingMeshRange.Contains(ap.Addr().Unmap()) {
		return "mesh"
	}
	return "lan"
}

// remoteNear tells whether a direct connection stays on this network.
func (d *daemon) remoteNear(pin string) bool {
	d.remote.mu.Lock()
	node := d.remote.node
	d.remote.mu.Unlock()
	return node != nil && node.Near(pin)
}

// localRoutes are a device's addresses on this Wi-Fi or tailnet.
func (d *daemon) localRoutes(p Peer) []string {
	away := remoteRoute(p.Fingerprint)
	return slices.DeleteFunc(d.peerRoutes(p), func(ep string) bool { return ep == away })
}

// remoteReady tells whether a device could be reached over the internet.
func (d *daemon) remoteReady(pin string) bool {
	s := &d.remote
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.node != nil && !s.saved.Off && s.saved.Pairs[pin] != ""
}

// sendRoutes orders the ways to reach a device for one send. Nearby addresses
// come first if one answers. Otherwise the send does not wait for each of
// them to time out before it goes over the internet.
func (d *daemon) sendRoutes(ctx context.Context, p Peer) []string {
	lan := func(routes []string) []string {
		return lanFirst(routes, func(near []string) string {
			return d.probePeer(ctx, near, p.Fingerprint, func(f func()) { go f() }).route
		})
	}
	if !d.remoteReady(p.Fingerprint) {
		return lan(d.peerRoutes(p))
	}
	local, away := d.localRoutes(p), remoteRoute(p.Fingerprint)
	if !d.watchedAway(p.Fingerprint) {
		if near := d.probePeer(ctx, local, p.Fingerprint, func(f func()) { go f() }); near.ready {
			local = slices.DeleteFunc(local, func(ep string) bool { return ep == near.route })
			return append(lan(append([]string{near.route}, local...)), away)
		}
	}
	// Names cannot be checked first, so they still get their turn.
	return append(slices.DeleteFunc(local, permittedProbeEndpoint), away)
}

// reachPeer finds a device nearby, or else leaves it to dialPeer to connect
// over the internet.
func (d *daemon) reachPeer(ctx context.Context, p Peer) presence {
	near := d.probePeer(ctx, d.localRoutes(p), p.Fingerprint, func(f func()) { go f() })
	if !near.ready && d.remoteReady(p.Fingerprint) {
		return presence{ready: true, known: true, route: remoteRoute(p.Fingerprint)}
	}
	return near
}

// watchedAway tells whether someone is watching and this device, a moment ago,
// answered over the internet but not nearby.
func (d *daemon) watchedAway(pin string) bool {
	d.live.mu.Lock()
	seen := d.live.presence[pin]
	d.live.mu.Unlock()
	return seen.ready && seen.route == remoteRoute(pin) && d.isHomeWindowOpen()
}

// dialRoute connects to exactly the address it is given.
func (d *daemon) dialRoute(pin string, timeout time.Duration) peerDial {
	near, away := d.routePolicy.Dialer(timeout), remoteRoute(pin)
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if address == away {
			return d.dialRemote(ctx, pin)
		}
		return near(ctx, network, address)
	}
}

// dialPeer connects to a device: at the address given, or over the internet
// if it is not there. The caller checks the certificate either way.
func (d *daemon) dialPeer(pin string, timeout time.Duration) peerDial {
	near, away := d.routePolicy.Dialer(timeout), remoteRoute(pin)
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if address == away {
			return d.dialRemote(ctx, pin)
		}
		d.live.mu.Lock()
		seen := d.live.presence[pin]
		d.live.mu.Unlock()
		if seen.ready && seen.route == away {
			if c, err := d.dialRemote(ctx, pin); err == nil {
				return c, nil
			}
		}
		c, err := near(ctx, network, address)
		if err == nil || ctx.Err() != nil || !d.remoteReady(pin) {
			return c, err
		}
		if c, awayErr := d.dialRemote(ctx, pin); awayErr == nil {
			return c, nil
		}
		return nil, err
	}
}

func (d *daemon) dialRemote(ctx context.Context, pin string) (net.Conn, error) {
	d.remote.mu.Lock()
	node := d.remote.node
	d.remote.mu.Unlock()
	if node != nil {
		wait, cancel := context.WithTimeout(ctx, remoteDialWait)
		defer cancel()
		if c, err := node.Dial(wait, pin); err == nil {
			return c, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	// The same as any device that is away: the send waits, it does not fail.
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}
}

// probeRemote asks a device over its direct connection whether it receives.
func (d *daemon) probeRemote(ctx context.Context, pin string) bool {
	ctx, cancel := context.WithTimeout(ctx, remoteProbeTime)
	defer cancel()
	for ctx.Err() == nil {
		if probeReachabilityEndpoint(ctx, remoteRoute(pin), pin, d.cert, d.dialRoute(pin, 0)).Status == "reachable" {
			d.remote.mu.Lock()
			if d.remote.probed == nil {
				d.remote.probed = map[string]time.Time{}
			}
			d.remote.probed[pin] = time.Now()
			d.remote.mu.Unlock()
			return true
		}
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
	return false
}

// remotePresence is asked while someone is watching and a device did not
// answer nearby. It keeps a connection that is there, and starts one that is
// not without waiting for it: remoteLink reports when it is up.
func (d *daemon) remotePresence(ctx context.Context, pin string, near presence) presence {
	s := &d.remote
	s.mu.Lock()
	node, fresh := s.node, time.Since(s.probed[pin]) < remoteRecheck
	s.mu.Unlock()
	if node == nil {
		return near
	}
	if !node.Up(pin) {
		node.Want(pin)
		return near
	}
	if fresh || d.probeRemote(ctx, pin) {
		return presence{ready: true, known: true, route: remoteRoute(pin)}
	}
	return near
}

// remoteLink hears that a direct connection opened or closed.
func (d *daemon) remoteLink(pin string, up bool) {
	if d.runCtx.Err() != nil {
		return
	}
	away := remoteRoute(pin)
	d.live.mu.Lock()
	seen := d.live.presence[pin]
	d.live.mu.Unlock()
	if !up {
		d.remote.mu.Lock()
		delete(d.remote.probed, pin)
		d.remote.mu.Unlock()
		if seen.ready && seen.route == away {
			d.setPresence(pin, presence{known: true})
		}
		return
	}
	if seen.ready && seen.route != away && d.isHomeWindowOpen() {
		return
	}
	if d.probeRemote(d.runCtx, pin) {
		if _, paired := d.peerByFingerprint(pin); paired {
			if seen.ready && seen.route != away {
				d.setPresence(pin, presence{known: true}) // it had left; waiting sends go now
			}
			d.setPresence(pin, presence{ready: true, known: true, route: away})
		}
	}
}

// remoteHello hears that a device has just come online. Connect if something
// is waiting for it.
func (d *daemon) remoteHello(pin string) {
	d.mu.Lock()
	waiting := slices.ContainsFunc(d.data.Queue, func(j Job) bool { return j.TargetFingerprint == pin && j.Status == "queued" })
	d.mu.Unlock()
	d.remote.mu.Lock()
	node := d.remote.node
	d.remote.mu.Unlock()
	if waiting && node != nil {
		node.Want(pin)
	}
}
