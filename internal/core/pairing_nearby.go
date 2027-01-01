package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"time"

	"deviceshare/internal/discovery"
	"deviceshare/internal/paircard"
)

// Pairing by matching code. Two devices meet over TLS, each proving it holds
// its own certificate key, then derive a six digit code from both
// certificates and two random values. Someone in the middle has to use a
// different certificate towards each side, so the two screens disagree.
//
// The device that starts first commits to its random value and only then
// sees the other one. Neither side, nor anyone between them, can search for
// values that make the codes match, so one attempt has a one in a million
// chance and every attempt has to be accepted by a person.
const (
	pairPathPrefix = "/peer/v1/pair/"
	pairSessionTTL = 2 * time.Minute
	pairRevealTTL  = 10 * time.Second
	pairResultTTL  = 20 * time.Second
	pairPoll       = 300 * time.Millisecond
	// A caller from before 1.10 asks every 700 ms.
	pairTrustWait     = 1400 * time.Millisecond
	pairStrikeWindow  = 10 * time.Minute
	pairStrikeLimit   = 3
	pairBodyLimit     = 4 << 10
	pairEndpointLimit = 7
	pairReachTTL      = 12 * time.Second // keeps trying: Wi-Fi may just be waking up
	pairDirectTTL     = 35 * time.Second // the phones may still have to link up
)

const (
	pairConnecting = "connecting"
	pairCompare    = "compare"  // both screens show the code
	pairWaiting    = "waiting"  // confirmed here, not yet there
	pairDone       = "done"     // trusted on this device
	pairDeclined   = "declined" // either person said no
	pairFailed     = "failed"
)

// directHost is the address Android gives the phone that opens a direct link.
const directHost = "192.168.49.1"

func isDirectLink(n localNetwork) bool { return strings.HasPrefix(strings.ToLower(n.Interface), "p2p") }

type pairSession struct {
	id        string
	incoming  bool
	state     string
	reason    string
	peer      Peer
	mode      string
	code      string
	commit    [32]byte
	nonce     [32]byte
	confirmed bool // the other person has accepted
	deadline  time.Time
	stop      context.CancelFunc
	others    []string // more addresses to try, from a scanned or tapped card
}

type pairView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Device   string `json:"device,omitempty"`
	Code     string `json:"code,omitempty"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	Incoming bool   `json:"incoming"`
	Known    bool   `json:"known,omitempty"` // already trusted under this identity
	// Fingerprint lets a phone that was just touched tell that this is the one.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// nearbyPairing holds at most one session. Nothing here is saved or trusted
// until both people accept. Lock order is mu, then daemon.mu.
type nearbyPairing struct {
	mu      sync.Mutex
	session *pairSession
	strikes []time.Time // requests nobody here accepted
	aboutAt map[string]time.Time
	qrUntil time.Time // allows incoming start while the QR code is shown in "mine" mode
}

type pairHello struct {
	Name      string   `json:"name"`
	Device    string   `json:"device,omitempty"`
	Endpoints []string `json:"endpoints,omitempty"`
	Commit    string   `json:"commit,omitempty"`
	ID        string   `json:"id,omitempty"`
	Nonce     string   `json:"nonce,omitempty"`
}
type pairReveal struct {
	ID    string `json:"id"`
	Nonce string `json:"nonce"`
}
type pairFinish struct {
	ID        string `json:"id"`
	Confirmed bool   `json:"confirmed"`
	Cancelled bool   `json:"cancelled"`
}

func pairCommit(nonce [32]byte) [32]byte {
	return sha256.Sum256(append([]byte("device pairing commit 1\x00"), nonce[:]...))
}

// pairCode is the short code. The caller that started pairing is always first.
func pairCode(startPin, answerPin string, startNonce, answerNonce [32]byte) string {
	h := sha256.New()
	h.Write([]byte("device pairing code 1\x00" + startPin + answerPin))
	h.Write(startNonce[:])
	h.Write(answerNonce[:])
	return fmt.Sprintf("%06d", binary.BigEndian.Uint64(h.Sum(nil))%1_000_000)
}

func parseNonce(s string) (out [32]byte, ok bool) {
	b, err := hex.DecodeString(s)
	return [32]byte(append(b, make([]byte, 32)...)[:32]), err == nil && len(b) == 32
}

// deviceKind keeps only what the interface can draw.
func deviceKind(s string) string {
	if s == "phone" || s == "tablet" || s == "computer" {
		return s
	}
	return ""
}

// ownTablet is set by the Android app, the only one that knows its screen.
var ownTablet syncatomic.Bool

// SetTablet says whether this device is a tablet. Call it before Run.
func SetTablet(on bool) { ownTablet.Store(on) }

func ownDevice() string {
	if ownTablet.Load() {
		return "tablet"
	}
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return "phone"
	}
	return "computer"
}

func newNonce() (n [32]byte) {
	_, _ = rand.Read(n[:]) // never returns an error
	return n
}

// expireLocked drops a session whose time is up.
func (p *nearbyPairing) expireLocked(now time.Time) {
	s := p.session
	if s == nil || now.Before(s.deadline) {
		return
	}
	if s.incoming && s.code != "" && s.live() {
		p.strikes = append(p.strikes, now)
	}
	p.clearLocked()
}

func (p *nearbyPairing) clearLocked() {
	if p.session != nil && p.session.stop != nil {
		p.session.stop()
	}
	p.session = nil
}

func (s *pairSession) finish(state, reason string) {
	s.state, s.reason, s.deadline = state, reason, time.Now().Add(pairResultTTL)
}

func (s *pairSession) live() bool {
	return s.state == pairConnecting || s.state == pairCompare || s.state == pairWaiting
}

func (d *daemon) pairingView() *pairView {
	p := &d.nearby
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireLocked(time.Now())
	s := p.session
	if s == nil || s.incoming && s.code == "" {
		return nil
	}
	_, known := d.peerByFingerprint(s.peer.Fingerprint)
	return &pairView{ID: s.id, Name: s.peer.Name, Device: s.peer.Device, Code: s.code, State: s.state, Reason: s.reason, Incoming: s.incoming, Known: known, Fingerprint: s.peer.Fingerprint}
}

// reachableEndpoints keeps the private addresses a device says it listens
// on, starting with the one it was actually seen at.
func reachableEndpoints(seen netip.Addr, claimed []string) []string {
	var first, rest []string
	port := strconv.Itoa(discovery.DefaultTailscalePeerPort)
	for i, ep := range claimed {
		if i >= pairEndpointLimit {
			break
		}
		ap, err := netip.ParseAddrPort(ep)
		if err != nil || !permittedProbeEndpoint(ep) || ap.Addr().IsLoopback() && !seen.IsLoopback() {
			continue
		}
		if ap.Addr().Unmap() == seen {
			first = append(first, ep)
		} else {
			rest = append(rest, ep)
		}
		if i == 0 {
			port = strconv.Itoa(int(ap.Port()))
		}
	}
	if len(first) == 0 && seen.IsValid() {
		first = []string{net.JoinHostPort(seen.String(), port)}
	}
	return slices.Compact(append(first, rest...))
}

func remoteAddr(r *http.Request) netip.Addr {
	ap, _ := netip.ParseAddrPort(r.RemoteAddr)
	return ap.Addr().Unmap().WithZone("")
}

// receivePairing is the only thing a device that is not paired can reach.
func (d *daemon) receivePairing(w http.ResponseWriter, r *http.Request, pin string) {
	w.Header().Set("Cache-Control", "no-store")
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, pairBodyLimit)
	now := time.Now()
	p := &d.nearby
	switch strings.TrimPrefix(r.URL.Path, pairPathPrefix) {
	case "about":
		if r.ContentLength > 0 {
			http.Error(w, "request body not allowed", http.StatusBadRequest)
			return
		}
		if d.visibility() != visibilityEveryone {
			http.Error(w, "receiving is off", http.StatusForbidden)
			return
		}
		p.mu.Lock()
		if p.aboutAt == nil {
			p.aboutAt = map[string]time.Time{}
		}
		if old := p.aboutAt[pin]; now.Sub(old) < time.Second {
			p.mu.Unlock()
			http.Error(w, "too many identity requests", http.StatusTooManyRequests)
			return
		}
		if len(p.aboutAt) >= 512 {
			for identity, at := range p.aboutAt {
				if now.Sub(at) > time.Minute {
					delete(p.aboutAt, identity)
				}
			}
		}
		if len(p.aboutAt) >= 512 {
			p.mu.Unlock()
			http.Error(w, "too many identity requests", http.StatusTooManyRequests)
			return
		}
		p.aboutAt[pin] = now
		p.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		emit(w, struct {
			Name   string `json:"name"`
			Device string `json:"device"`
		}{d.selfLabel(), ownDevice()})
	case "start":
		var q pairHello
		if !decode(w, r, &q) {
			return
		}
		commit, ok := parseNonce(q.Commit)
		if !ok || pin == d.ownPin() || len(q.Endpoints) > pairEndpointLimit+1 {
			http.Error(w, "invalid pairing request", http.StatusBadRequest)
			return
		}
		vis := d.visibility()
		if d.auto == nil {
			d.mu.Lock()
			cfgVis := d.data.Config.Visibility
			d.mu.Unlock()
			if validVisibilityMode(cfgVis) {
				vis = cfgVis
			} else {
				vis = visibilityEveryone
			}
		}
		if vis == visibilityOff {
			http.Error(w, "receiving is off", http.StatusForbidden)
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.expireLocked(now)
		if vis == visibilityMine {
			outgoingMatch := p.session != nil && !p.session.incoming && p.session.live() && (p.session.peer.Fingerprint == "" || p.session.peer.Fingerprint == pin)
			if !now.Before(p.qrUntil) && !outgoingMatch {
				http.Error(w, "receiving is off", http.StatusForbidden)
				return
			}
		}
		// A request that has not reached the screen yet holds nobody up.
		if s := p.session; s != nil && s.live() && !(s.incoming && s.code == "") {
			// Both people tapped at once. The lower identity's request wins.
			if s.incoming || pin > d.ownPin() || s.peer.Fingerprint != "" && s.peer.Fingerprint != pin {
				http.Error(w, "busy pairing", http.StatusConflict)
				return
			}
		}
		p.strikes = slices.DeleteFunc(p.strikes, func(t time.Time) bool { return now.Sub(t) > pairStrikeWindow })
		if len(p.strikes) >= pairStrikeLimit {
			http.Error(w, "too many pairing requests", http.StatusTooManyRequests)
			return
		}
		endpoints := reachableEndpoints(remoteAddr(r), q.Endpoints)
		if len(endpoints) == 0 {
			http.Error(w, "invalid pairing request", http.StatusBadRequest)
			return
		}
		p.clearLocked()
		p.session = &pairSession{id: random(), incoming: true, state: pairConnecting, commit: commit, nonce: newNonce(), deadline: now.Add(pairRevealTTL),
			peer: Peer{Name: discovery.DisplayLabel(q.Name), Device: deviceKind(q.Device), Fingerprint: pin, Address: endpoints[0], Endpoints: endpoints[1:]}}
		emit(w, pairHello{Name: d.selfLabel(), Device: ownDevice(), Endpoints: d.pairEndpoints(), ID: p.session.id, Nonce: hex.EncodeToString(p.session.nonce[:])})
	case "reveal":
		var q pairReveal
		if !decode(w, r, &q) {
			return
		}
		nonce, ok := parseNonce(q.Nonce)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.expireLocked(now)
		s := p.session
		if s == nil || !s.incoming || s.id != q.ID || s.peer.Fingerprint != pin || s.state != pairConnecting {
			http.NotFound(w, r)
			return
		}
		if commit := pairCommit(nonce); !ok || subtle.ConstantTimeCompare(commit[:], s.commit[:]) != 1 {
			p.clearLocked()
			http.Error(w, "invalid pairing request", http.StatusBadRequest)
			return
		}
		s.code = pairCode(pin, d.ownPin(), nonce, s.nonce)
		s.state, s.deadline = pairCompare, now.Add(pairSessionTTL)
		emit(w, map[string]bool{"ok": true})
	case "finish":
		var q pairFinish
		if !decode(w, r, &q) {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.expireLocked(now)
		s := p.session
		if s == nil || !s.incoming || s.id != q.ID || s.peer.Fingerprint != pin || s.code == "" {
			http.NotFound(w, r)
			return
		}
		if q.Cancelled && s.live() {
			s.finish(pairDeclined, "")
		} else if q.Confirmed && s.live() {
			s.confirmed = true
			d.settlePairLocked(s)
		}
		// "accepted" means the person here agreed. The caller still needs its
		// own person's answer before it trusts this device.
		reply := map[string]string{"state": "waiting"}
		switch s.state {
		case pairWaiting, pairDone:
			reply["state"] = "accepted"
		case pairDeclined, pairFailed:
			reply["state"] = "declined"
		}
		emit(w, reply)
	default:
		http.NotFound(w, r)
	}
}

// settlePairLocked saves the device once both people have accepted.
// Caller holds nearby.mu.
func (d *daemon) settlePairLocked(s *pairSession) {
	if s.state != pairWaiting || !s.confirmed {
		return
	}
	if err := d.trustPeer(s.peer, s.mode); err != nil {
		s.finish(pairFailed, "could not save")
		return
	}
	d.nearby.strikes = nil
	d.nearby.qrUntil = time.Time{}
	s.finish(pairDone, "")
	// Look for the new device now, not at the next regular round. The caller
	// is told last, so give it time to trust this device first.
	pin, wait := s.peer.Fingerprint, time.Duration(0)
	if s.incoming {
		wait = pairTrustWait
	}
	d.background.Go(func() {
		select {
		case <-d.runCtx.Done():
		case <-time.After(wait):
			d.probePeerNow(pin, "")
		}
	})
}

// trustPeer adds a device both people confirmed, or refreshes the addresses
// of one that is already trusted under the same certificate.
func (d *daemon) trustPeer(p Peer, mode string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, blocked := d.data.BlockedPeers[p.Fingerprint]; blocked {
		return errors.New("blocked")
	}
	base := p.Name
	for n := 2; ; n++ {
		old, taken := d.data.Peers[p.Name]
		if !taken || old.Fingerprint == p.Fingerprint {
			break
		}
		p.Name = base + " " + strconv.Itoa(n)
	}
	var old Peer
	existed := false
	for _, v := range d.data.Peers {
		if v.Fingerprint == p.Fingerprint {
			old, existed = v, true
			p.Name, p.Permissions = v.Name, v.Permissions
			p.Label, p.RemoteName, p.OS, p.RemotePicture, p.CustomPicture = v.Label, v.RemoteName, v.OS, v.RemotePicture, v.CustomPicture
			if p.Device == "" {
				p.Device = v.Device
			}
		}
	}
	oldPolicy, hadPolicy := d.data.Config.IncomingPeerPolicies[p.Name]
	if !hadPolicy && len(d.data.Config.IncomingPeerPolicies) >= incomingPeerPolicyLimit {
		return errors.New("too many devices")
	}
	if d.data.Config.IncomingPeerPolicies == nil {
		d.data.Config.IncomingPeerPolicies = map[string]IncomingPeerPolicy{}
	}
	d.data.Peers[p.Name] = p
	d.data.Config.IncomingPeerPolicies[p.Name] = IncomingPeerPolicy{Fingerprint: p.Fingerprint, Mode: mode}
	if err := d.save(); err != nil {
		delete(d.data.Peers, p.Name)
		if existed {
			d.data.Peers[p.Name] = old
		}
		delete(d.data.Config.IncomingPeerPolicies, p.Name)
		if hadPolicy {
			d.data.Config.IncomingPeerPolicies[p.Name] = oldPolicy
		}
		return err
	}
	d.invalidateIncomingApprovalsLocked()
	d.invalidateReachabilityLocked(p.Name)
	d.renewRemoteLocked(p)
	d.signalQueueLocked()
	return nil
}

func (d *daemon) ownPin() string { return fingerprint(d.cert.Certificate[0]) }

func (d *daemon) pairEndpoints() []string {
	all := d.peerAddresses()
	return all[:min(len(all), pairEndpointLimit)]
}

func (d *daemon) controlNearbyPairing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := &d.nearby
	switch strings.TrimPrefix(r.URL.Path, "/v1/pair/nearby/") {
	case "start":
		var q struct {
			Address string   `json:"address"`
			Name    string   `json:"name"`
			Card    string   `json:"card"`
			Others  []string `json:"others"` // seen in the same tap as the card
		}
		if !decode(w, r, &q) {
			return
		}
		pin := ""
		var others []string
		if q.Card != "" {
			card, more, err := paircard.ParseAll(q.Card)
			if err != nil {
				http.Error(w, "not a pairing code", http.StatusBadRequest)
				return
			}
			q.Address, q.Name, pin = card.Address, card.Name, card.Fingerprint
			others = otherPairAddresses(card.Address, append(more.Others, q.Others...))
		}
		if _, _, err := net.SplitHostPort(q.Address); err != nil {
			q.Address = net.JoinHostPort(strings.Trim(q.Address, "[]"), strconv.Itoa(discovery.DefaultTailscalePeerPort))
		}
		if !validEndpoint(q.Address) || pin == d.ownPin() {
			http.Error(w, "invalid address", http.StatusBadRequest)
			return
		}
		if q.Name == "" {
			q.Name, _, _ = net.SplitHostPort(q.Address)
		}
		p.mu.Lock()
		p.expireLocked(time.Now())
		if s := p.session; s != nil && s.live() && s.incoming && s.code != "" {
			p.mu.Unlock()
			http.Error(w, "finish the current request first", http.StatusConflict)
			return
		}
		p.clearLocked()
		p.strikes = nil // the person here is pairing, so let answers through
		ctx, stop := context.WithTimeout(d.runCtx, pairSessionTTL)
		s := &pairSession{id: random(), state: pairConnecting, deadline: time.Now().Add(pairSessionTTL), stop: stop, others: others,
			peer: Peer{Name: discovery.DisplayLabel(q.Name), Address: q.Address, Fingerprint: pin}}
		p.session = s
		p.mu.Unlock()
		d.background.Go(func() { d.runPairing(ctx, s) })
	case "confirm":
		var q struct {
			ID   string `json:"id"`
			Mode string `json:"mode"`
		}
		if !decode(w, r, &q) {
			return
		}
		if q.Mode != "automatic" && q.Mode != "manual" {
			http.Error(w, "choose my device or a person", http.StatusBadRequest)
			return
		}
		p.mu.Lock()
		p.expireLocked(time.Now())
		s := p.session
		if s == nil || s.id != q.ID || s.state != pairCompare {
			p.mu.Unlock()
			http.Error(w, "pairing request is gone", http.StatusConflict)
			return
		}
		s.mode, s.state = q.Mode, pairWaiting
		d.settlePairLocked(s)
		p.mu.Unlock()
	case "cancel":
		var q struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &q) {
			return
		}
		p.mu.Lock()
		if s := p.session; s != nil && s.id == q.ID {
			switch {
			case !s.live():
				p.clearLocked()
			case s.incoming:
				p.strikes = append(p.strikes, time.Now())
				s.finish(pairDeclined, "")
			default:
				s.finish(pairDeclined, "") // runPairing tells the other side
			}
		}
		p.mu.Unlock()
	case "card":
		var q struct {
			Prepare bool   `json:"prepare"` // drawn ahead, not shown yet
			Direct  bool   `json:"direct"`  // this phone can open a direct link, so it needs no network yet
			Wifi    string `json:"wifi"`    // the direct link it has open, for the picture only
		}
		if !decode(w, r, &q) {
			return
		}
		if !q.Prepare {
			p.mu.Lock()
			p.strikes = nil // the person here is asking to be found
			p.qrUntil = time.Now().Add(pairSessionTTL)
			p.mu.Unlock()
		}
		card := paircard.Card{Name: d.selfLabel(), Address: d.selfAddress(), Fingerprint: d.ownPin()}
		direct := net.JoinHostPort(directHost, strconv.Itoa(discovery.DefaultTailscalePeerPort))
		if q.Direct && len(d.peerAddresses()) == 0 {
			card.Address = direct
		}
		text, err := paircard.Encode(card)
		if err != nil {
			http.Error(w, "receiving is off", http.StatusConflict)
			return
		}
		all := d.pairEndpoints()
		if q.Wifi != "" {
			all = append([]string{direct}, all...)
		}
		png, err := paircard.PNGAll(card, paircard.Extra{Others: otherPairAddresses(card.Address, all), Wifi: q.Wifi})
		if err != nil {
			http.Error(w, "could not draw the code", http.StatusInternalServerError)
			return
		}
		emit(w, struct {
			Card string `json:"card"`
			PNG  []byte `json:"qr_png"`
		}{text, png})
		return
	default:
		http.NotFound(w, r)
		return
	}
	emit(w, struct {
		Pairing *pairView `json:"pairing"`
	}{d.pairingView()})
}

// otherPairAddresses keeps the private addresses worth trying besides first.
func otherPairAddresses(first string, all []string) []string {
	main, _ := netip.ParseAddrPort(first)
	out := []string{}
	for _, ep := range all {
		ap, err := netip.ParseAddrPort(ep)
		if err != nil || ep == first || slices.Contains(out, ep) || len(out) >= paircard.MaxOthers ||
			!permittedProbeEndpoint(ep) || ap.Addr().IsLoopback() && !main.Addr().IsLoopback() {
			continue
		}
		out = append(out, ep)
	}
	return out
}

// reachPairAddress returns the first address where the expected device
// answers, asking all of them at once. Nothing is sent but the TLS handshake,
// so the request itself goes to one address only.
func reachPairAddress(ctx context.Context, addresses []string, tr *http.Transport) (string, error) {
	ttl := pairReachTTL
	if slices.ContainsFunc(addresses, func(a string) bool { return strings.HasPrefix(a, directHost+":") }) {
		ttl = pairDirectTTL
	}
	ctx, cancel := context.WithTimeout(ctx, ttl)
	defer cancel()
	type answer struct {
		address string
		err     error
	}
	answers := make(chan answer, len(addresses))
	for i, address := range addresses {
		go func() {
			var err error
			select { // the first address, normally the Wi-Fi one, goes ahead
			case <-ctx.Done():
			case <-time.After(time.Duration(i) * 150 * time.Millisecond):
			}
			for {
				var conn net.Conn
				if conn, err = tr.DialContext(ctx, "tcp", address); err == nil {
					_ = conn.SetDeadline(time.Now().Add(tr.TLSHandshakeTimeout))
					err = tls.Client(conn, tr.TLSClientConfig.Clone()).HandshakeContext(ctx)
					_ = conn.Close()
				}
				if err == nil || errors.Is(err, errPairIdentity) {
					break
				}
				select {
				case <-ctx.Done():
					answers <- answer{address, err}
					return
				case <-time.After(pairPoll):
				}
			}
			answers <- answer{address, err}
		}()
	}
	var failed error
	for range addresses {
		a := <-answers
		if a.err == nil {
			return a.address, nil
		}
		if failed == nil || errors.Is(a.err, errPairIdentity) {
			failed = a.err
		}
	}
	return "", failed
}

// errPairSelf is this device answering itself: on two separate networks both can
// have the same address. The other device may still turn up there.
var errPairSelf = errors.New("this device answered")

var errPairIdentity = errors.New("different device answered")

// runPairing drives the side that started. The first certificate seen is the
// only one accepted for the rest of the session.
func (d *daemon) runPairing(ctx context.Context, s *pairSession) {
	defer s.stop()
	p := &d.nearby
	var pinMu sync.Mutex
	pin := s.peer.Fingerprint
	tr := &http.Transport{TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 4 << 10,
		DialContext: d.routePolicy.Dialer(4 * time.Second),
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert}, InsecureSkipVerify: true,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				if err := validCert(raw); err != nil {
					return err
				}
				pinMu.Lock()
				defer pinMu.Unlock()
				got := fingerprint(raw[0])
				if got == d.ownPin() {
					return errPairSelf
				}
				if pin == "" {
					pin = got
				}
				if pin != got {
					return errPairIdentity
				}
				return nil
			}}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(ctx context.Context, step string, in, out any) (int, error) {
		raw, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(s.peer.Address, pairPathPrefix+step), bytes.NewReader(raw))
		if err != nil {
			return 0, err
		}
		res, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return res.StatusCode, fmt.Errorf("status %d", res.StatusCode)
		}
		return res.StatusCode, json.NewDecoder(io.LimitReader(res.Body, pairBodyLimit)).Decode(out)
	}
	fail := func(status int, err error) {
		reason := "not reachable"
		switch {
		case errors.Is(err, errPairIdentity):
			reason = "a different device answered"
		case status == http.StatusConflict, status == http.StatusTooManyRequests:
			reason = "busy, try again"
		case status == http.StatusForbidden:
			reason = "not open to new devices"
		case status == http.StatusNotFound:
			reason = "needs a newer version"
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.session == s && s.live() {
			s.finish(pairFailed, reason)
		}
	}
	address, err := reachPairAddress(ctx, append([]string{s.peer.Address}, s.others...), tr)
	if err != nil {
		fail(0, err)
		return
	}
	p.mu.Lock()
	s.peer.Address = address
	wanted := p.session == s && s.live()
	p.mu.Unlock()
	if !wanted {
		return
	}
	nonce := newNonce()
	commit := pairCommit(nonce)
	var hello pairHello
	status, err := call(ctx, "start", pairHello{Name: d.selfLabel(), Device: ownDevice(), Endpoints: d.pairEndpoints(), Commit: hex.EncodeToString(commit[:])}, &hello)
	theirs, ok := parseNonce(hello.Nonce)
	if err != nil || !ok || !validReceivingFingerprint(hello.ID) {
		fail(status, err)
		return
	}
	if status, err = call(ctx, "reveal", pairReveal{ID: hello.ID, Nonce: hex.EncodeToString(nonce[:])}, &struct{ OK bool }{}); err != nil {
		fail(status, err)
		return
	}
	p.mu.Lock()
	if p.session == s && s.live() {
		s.peer.Name, s.peer.Device, s.peer.Fingerprint = discovery.DisplayLabel(hello.Name), deviceKind(hello.Device), pin
		host, _, _ := net.SplitHostPort(s.peer.Address)
		seen, _ := netip.ParseAddr(host)
		for _, ep := range reachableEndpoints(seen.Unmap(), hello.Endpoints) {
			if ep != s.peer.Address && len(s.peer.Endpoints) < pairEndpointLimit {
				s.peer.Endpoints = append(s.peer.Endpoints, ep)
			}
		}
		s.code, s.state = pairCode(d.ownPin(), pin, nonce, theirs), pairCompare
	}
	p.mu.Unlock()
	for misses := 0; ; {
		p.mu.Lock()
		done := s.state == pairDone
		q := pairFinish{ID: hello.ID, Confirmed: done || s.state == pairWaiting, Cancelled: !done && (p.session != s || !s.live())}
		p.mu.Unlock()
		// Tell the other side about a cancel even though this session is over.
		callCtx, cancel := ctx, context.CancelFunc(func() {})
		if q.Cancelled || done {
			callCtx, cancel = context.WithTimeout(d.runCtx, 3*time.Second)
		}
		var reply struct {
			State string `json:"state"`
		}
		status, err := call(callCtx, "finish", q, &reply)
		cancel()
		if q.Cancelled || done && err == nil {
			return
		}
		if err != nil {
			if misses++; misses >= 5 || status == http.StatusNotFound || ctx.Err() != nil {
				if status == http.StatusNotFound {
					status, err = 0, errors.New("expired")
				}
				fail(status, err)
				return
			}
		} else {
			misses = 0
			p.mu.Lock()
			if p.session == s && s.live() {
				switch reply.State {
				case "accepted":
					s.confirmed = true
					d.settlePairLocked(s)
				case "declined":
					s.finish(pairDeclined, "")
				}
			}
			p.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			fail(0, ctx.Err())
			return
		case <-time.After(pairPoll):
		}
	}
}
