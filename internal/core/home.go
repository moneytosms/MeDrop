package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"deviceshare/internal/discovery"
)

// GET /v1/home is everything one screen needs, in one answer. Passing the
// last revision back makes it wait until something is different, so clients
// follow changes without asking over and over.
const (
	homeWait             = 10 * time.Second // below the client's own timeout
	homeTick             = 400 * time.Millisecond
	homeActiveTick       = 150 * time.Millisecond
	homeBackgroundTick   = 2 * time.Second
	homeRefresh          = 10 * time.Second
	homeWindowTTL        = 12 * time.Second
	tailnetCheckInterval = 5 * time.Second
	tailnetTimeout       = time.Second
	tailnetConnCooldown  = 4 * time.Second
	tailnetHeardTTL      = 30 * time.Second
	tailnetCheckedTTL    = time.Minute
	tailnetMaxSeenMap    = 256
	tailnetMaxHeardMap   = 64
	announceWakeInterval = 50 * time.Millisecond
	homeReceived         = 50
	homeFinished         = 8
	homeProbes           = 8
	homeMeshLimit        = 32
	homeTailnetLimit     = 64
	receivedStatTTL      = 2 * time.Second
	receivedStatLimit    = 200
	peekTimeout          = 800 * time.Millisecond
	peekRetention        = time.Minute
	peekRetry            = 5 * time.Minute // for devices where MeDrop did not answer
)

type homeView struct {
	Revision  string           `json:"revision"`
	Self      homeSelf         `json:"self"`
	Listening listeningView    `json:"listening"`
	People    []homePeer       `json:"people"`
	Nearby    []homeNearby     `json:"nearby"`
	Tailnet   []homeTailnet    `json:"tailnet"`
	Pairing   *pairView        `json:"pairing,omitempty"`
	Incoming  []incomingNotice `json:"incoming"`
	SyncAsks  []homeSyncAsk    `json:"sync_asks"`
	Sending   []homeSend       `json:"sending"`
	Received  []Item           `json:"received"`
	Folder    string           `json:"folder"`     // empty means the private inbox
	Visible   string           `json:"visibility"` // everyone, mine or off
	Remote    remoteView       `json:"remote"`
	Guest     *guestView       `json:"guest,omitempty"`
	// Stale means the program file changed under this running engine.
	Stale bool `json:"stale"`
}
type homeSelf struct {
	Name          string `json:"name"`
	Fingerprint   string `json:"fingerprint"`
	Address       string `json:"address"`
	Picture       string `json:"picture,omitempty"`
	PictureChosen bool   `json:"picture_chosen"`
	PictureShared bool   `json:"picture_shared"`
	Kind          string `json:"kind"`            // chosen or guessed
	Setup         bool   `json:"setup,omitempty"` // show first-run questions
}
type homePeer struct {
	Name          string `json:"name"`
	Label         string `json:"label"`
	Device        string `json:"device,omitempty"`
	OS            string `json:"os,omitempty"`
	Picture       string `json:"picture,omitempty"`
	PictureChosen bool   `json:"picture_chosen"`
	Fingerprint   string `json:"fingerprint"`
	Mine          bool   `json:"mine"`          // saves without asking
	Presence      string `json:"presence"`      // ready, away or unknown
	Via           string `json:"via,omitempty"` // lan, mesh or internet when ready
}
type homeNearby struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Device  string `json:"device,omitempty"`
	OS      string `json:"os,omitempty"`
	App     string `json:"app,omitempty"` // localsend, or empty for MeDrop
	ID      string `json:"id,omitempty"`  // what /v1/localsend/send takes
}
type homeTailnet struct {
	Name   string `json:"name"`
	Device string `json:"device"`
	OS     string `json:"os,omitempty"`
	Online bool   `json:"online"`
}
type homeSend struct {
	ID          string `json:"id"`
	Peer        string `json:"peer"`
	Fingerprint string `json:"fingerprint"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Files       int    `json:"files"`
	Bytes       int64  `json:"bytes"`
	Sent        int64  `json:"sent"`
	State       string `json:"state"` // waiting, asking, sending, paused, done, declined, failed or cancelled
	Error       string `json:"error,omitempty"`
	Skipped     int    `json:"skipped,omitempty"`
}

type presence struct {
	ready bool
	known bool
	route string // the address that answered
	near  bool   // over a direct connection, but within the same network
}
type peekedPin struct {
	pin   string
	at    time.Time
	about nearbyAbout
}
type statEntry struct {
	exists bool
	at     time.Time
}

// liveState is in-memory only and refreshed only while a client is watching.
type liveState struct {
	mu                sync.Mutex
	busy              bool
	refreshed         time.Time
	notifyCh          chan struct{}
	announceWakeAt    time.Time
	announceWakeTimer *time.Timer
	windowUntil       time.Time
	presence          map[string]presence  // by pinned identity
	misses            map[string]int       // failed checks in a row
	peeked            map[string]peekedPin // nearby address to the identity it claims
	near              map[string][]string  // Wi-Fi addresses a paired device told us
	mesh              []discovery.TailscaleCandidate
	tailnet           []discovery.TailscaleDevice
	tailnetBusy       bool
	tailnetAt         time.Time
	tailnetSeenAt     map[string]time.Time   // addr -> last inbound-triggered check
	tailnetRetry      map[string]*time.Timer // addr -> trailing re-check after 4s cooldown
	tailnetHeard      map[string]time.Time   // addr -> last inbound tailnet connect (cleared on failed peek)
	tailnetChecked    map[string]time.Time   // addr -> last outbound tailnet check (for departure nudge)
	scanned           []discovery.Candidate
	scanKey           string // the networks last scanned
	scanAt            time.Time
	scanFound         bool
	scanBusy          bool
	peeking           map[string]bool
	probing           map[string]bool
	fileStats         map[string]statEntry // path to cached Lstat existence check
	profileAt         map[string]time.Time
	profileBusy       map[string]bool
	profileMissing    map[string]bool   // older MeDrop returned 404
	remotePicSeen     map[string]string // last advertised remote picture version
}

func (d *daemon) wakeHome() {
	l := &d.live
	l.mu.Lock()
	ch := l.notifyCh
	l.notifyCh = make(chan struct{})
	l.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

// wakeHomeFromAnnounce coalesces announcement-driven wakeups to at most one per
// announceWakeInterval (50 ms) while waking immediately on the first arrival.
func (d *daemon) wakeHomeFromAnnounce() {
	l := &d.live
	l.mu.Lock()
	now := time.Now()
	if l.announceWakeAt.IsZero() || now.Sub(l.announceWakeAt) >= announceWakeInterval {
		l.announceWakeAt = now
		if l.announceWakeTimer != nil {
			l.announceWakeTimer.Stop()
			l.announceWakeTimer = nil
		}
		l.mu.Unlock()
		d.wakeHome()
		return
	}
	if l.announceWakeTimer == nil {
		wait := announceWakeInterval - now.Sub(l.announceWakeAt)
		l.announceWakeTimer = time.AfterFunc(wait, func() {
			l.mu.Lock()
			l.announceWakeTimer = nil
			l.announceWakeAt = time.Now()
			l.mu.Unlock()
			d.wakeHome()
		})
	}
	l.mu.Unlock()
}

func (d *daemon) homeWaitCh() <-chan struct{} {
	l := &d.live
	l.mu.Lock()
	if l.notifyCh == nil {
		l.notifyCh = make(chan struct{})
	}
	ch := l.notifyCh
	l.mu.Unlock()
	return ch
}

func (d *daemon) noteHomeWindowOpen() bool {
	now := time.Now()
	l := &d.live
	l.mu.Lock()
	wasOpen := now.Before(l.windowUntil)
	l.windowUntil = now.Add(homeWindowTTL)
	l.mu.Unlock()
	return !wasOpen
}

func (d *daemon) isHomeWindowOpen() bool {
	l := &d.live
	l.mu.Lock()
	open := time.Now().Before(l.windowUntil)
	l.mu.Unlock()
	return open
}

func (d *daemon) refreshLive(force bool) {
	if d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	l := &d.live
	l.mu.Lock()
	due := !l.busy && (force || time.Since(l.refreshed) >= homeRefresh)
	if due {
		l.busy = true
	}
	l.mu.Unlock()
	if due {
		d.background.Go(func() {
			ctx, cancel := context.WithTimeout(d.runCtx, 12*time.Second)
			defer cancel()
			d.refreshPresence(ctx)
			l.mu.Lock()
			l.busy, l.refreshed = false, time.Now()
			l.mu.Unlock()
		})
	}
	if force {
		d.refreshTailnetNow(true)
	}
	if d.auto != nil {
		l.mu.Lock()
		scanDue := !l.scanBusy && (force || l.scanAt.IsZero() || time.Since(l.scanAt) >= nearbyScanInterval(l.scanFound))
		l.mu.Unlock()
		if scanDue {
			d.background.Go(func() {
				scan, stop := context.WithTimeout(d.runCtx, 8*time.Second)
				defer stop()
				if force {
					l.mu.Lock()
					l.scanAt = time.Time{}
					l.mu.Unlock()
				}
				d.scanNearby(scan)
			})
		}
	}
}

// onAnnounceEvent reacts immediately to fast UDP announce arrivals, address
// changes, goodbyes, and expiries. Announcements are untrusted hints only:
// peekPin and aboutPeer still verify identity and display name.
func (d *daemon) onAnnounceEvent(ev discovery.AnnounceEvent) {
	if d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	windowOpen := d.isHomeWindowOpen()
	if windowOpen {
		d.wakeHomeFromAnnounce()
	}
	switch ev.Kind {
	case discovery.AnnounceAdded, discovery.AnnounceUpdated:
		addr := ev.Candidate.Address
		if addr == "" {
			return
		}
		// Immediately probe any paired device whose saved route matches this address,
		// even when no home window is open.
		var matchedPins []string
		d.mu.Lock()
		for _, p := range d.data.Peers {
			if p.Address == addr || slices.Contains(p.Endpoints, addr) {
				matchedPins = append(matchedPins, p.Fingerprint)
			}
		}
		d.mu.Unlock()
		for _, pin := range matchedPins {
			d.probePeerNow(pin, addr)
		}
		if windowOpen {
			d.peekAddressNow(addr, true)
		}
	case discovery.AnnounceRemoved:
		addr := ev.Candidate.Address
		var affectedPins []string
		d.live.mu.Lock()
		for pin, pr := range d.live.presence {
			if pr.ready && pr.route == addr {
				affectedPins = append(affectedPins, pin)
			}
		}
		d.live.mu.Unlock()
		for _, pin := range affectedPins {
			d.probePeerNow(pin, "")
		}
	}
}

func (d *daemon) onNetworksChanged(mode string) {
	d.live.mu.Lock()
	d.live.scanKey = ""
	d.live.scanAt = time.Time{}
	d.live.mu.Unlock()
	d.wakeHome()
	if d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	// Check tailnet once on start / network change even with the window closed,
	// so other tailnet devices hear the connect and discover us immediately.
	// Only when everyone may see us.
	if mode == visibilityEveryone || d.isHomeWindowOpen() {
		d.refreshTailnetNow(true)
	}
	if !d.isHomeWindowOpen() {
		return
	}
	d.probeAllPeersNow()
	d.background.Go(func() {
		scan, stop := context.WithTimeout(d.runCtx, 8*time.Second)
		defer stop()
		d.scanNearby(scan)
	})
}

// noteTailnetConnection reacts when a TCP connection arrives from a tailnet
// address (pairingMeshRange). It never trusts the connection; while a home
// window is open it triggers peekAddressNow on the default peer port at most
// once per 4 s per address (scheduling one trailing check if an already-known
// address hits the cooldown, e.g. when that peer just stopped and nudged us).
func (d *daemon) noteTailnetConnection(ip netip.Addr) {
	if d.runCtx == nil || d.runCtx.Err() != nil || !d.isHomeWindowOpen() {
		return
	}
	ip = ip.Unmap()
	if !ip.Is4() || !pairingMeshRange.Contains(ip) {
		return
	}
	ipStr := ip.String()
	for _, ep := range d.peerAddresses() {
		if hostIP(ep) == ipStr {
			return
		}
	}
	addr := netip.AddrPortFrom(ip, discovery.DefaultTailscalePeerPort).String()
	now := time.Now()
	l := &d.live
	l.mu.Lock()
	if l.tailnetSeenAt == nil {
		l.tailnetSeenAt = map[string]time.Time{}
	}
	if l.tailnetHeard == nil {
		l.tailnetHeard = map[string]time.Time{}
	}
	if len(l.tailnetSeenAt) >= tailnetMaxSeenMap {
		for k, at := range l.tailnetSeenAt {
			if now.Sub(at) >= tailnetConnCooldown {
				delete(l.tailnetSeenAt, k)
			}
		}
	}
	last, seen := l.tailnetSeenAt[addr]
	if !seen && len(l.tailnetSeenAt) >= tailnetMaxSeenMap {
		l.mu.Unlock()
		return
	}
	if seen && now.Sub(last) < tailnetConnCooldown {
		// If this address currently looks alive, schedule one trailing re-check
		// when the 4s cooldown expires so a departure nudge still clears it promptly.
		if l.peeked[addr].pin != "" {
			if l.tailnetRetry == nil {
				l.tailnetRetry = map[string]*time.Timer{}
			}
			if _, pending := l.tailnetRetry[addr]; !pending && len(l.tailnetRetry) < tailnetMaxSeenMap {
				wait := tailnetConnCooldown - now.Sub(last)
				l.tailnetRetry[addr] = time.AfterFunc(wait, func() {
					l.mu.Lock()
					delete(l.tailnetRetry, addr)
					if d.runCtx == nil || d.runCtx.Err() != nil {
						l.mu.Unlock()
						return
					}
					l.tailnetSeenAt[addr] = time.Now()
					l.mu.Unlock()
					if d.isHomeWindowOpen() {
						d.peekAddressNow(addr, true)
					}
				})
			}
		}
		l.mu.Unlock()
		return
	}
	l.tailnetSeenAt[addr] = now
	if len(l.tailnetHeard) >= tailnetMaxHeardMap {
		for k, at := range l.tailnetHeard {
			if now.Sub(at) >= tailnetHeardTTL {
				delete(l.tailnetHeard, k)
			}
		}
	}
	if len(l.tailnetHeard) < tailnetMaxHeardMap {
		l.tailnetHeard[addr] = now
	}
	l.mu.Unlock()
	d.peekAddressNow(addr, true)
}

// nudgeTailnetDeparture sends a best-effort empty TCP connect+close to tailnet
// addresses checked in the last minute, after listeners are closed. Receivers
// never trust it; they only re-check that address immediately.
func (d *daemon) nudgeTailnetDeparture() {
	now := time.Now()
	l := &d.live
	l.mu.Lock()
	var targets []string
	for addr, at := range l.tailnetChecked {
		if now.Sub(at) <= tailnetCheckedTTL && len(targets) < homeMeshLimit {
			targets = append(targets, addr)
		}
	}
	l.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	slots := make(chan struct{}, min(homeProbes, len(targets)))
	var wg sync.WaitGroup
	dial := d.routePolicy.Dialer(200 * time.Millisecond)
	for _, addr := range targets {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			conn, err := dial(ctx, "tcp", addr)
			if err == nil {
				_ = conn.Close()
			}
		})
	}
	wg.Wait()
}

func (d *daemon) peekAddressNow(address string, force bool) {
	if address == "" || d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	l := &d.live
	l.mu.Lock()
	if l.peeking == nil {
		l.peeking = map[string]bool{}
	}
	if l.peeking[address] || len(l.peeking) >= homeProbes {
		l.mu.Unlock()
		return
	}
	if !force {
		if old, ok := l.peeked[address]; ok {
			keep := peekRetention
			if old.pin == "" {
				keep = peekRetry
			}
			if time.Since(old.at) < keep {
				l.mu.Unlock()
				return
			}
		}
	}
	l.peeking[address] = true
	l.mu.Unlock()

	d.background.Go(func() {
		defer func() {
			l.mu.Lock()
			delete(l.peeking, address)
			l.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(d.runCtx, probePeerTimeout([]string{address}))
		defer cancel()
		pin := d.peekPin(ctx, address)
		about := nearbyAbout{}
		if pin != "" {
			about = d.aboutPeer(ctx, address, pin)
		}
		if ctx.Err() != nil {
			return
		}
		l.mu.Lock()
		if l.peeked == nil {
			l.peeked = map[string]peekedPin{}
		}
		old := l.peeked[address]
		l.peeked[address] = peekedPin{pin, time.Now(), about}
		if pin == "" {
			delete(l.tailnetHeard, address)
		}
		changed := old.pin != pin || old.about != about
		l.mu.Unlock()
		if changed {
			d.wakeHomeFromAnnounce()
		}
		if pin != "" {
			if _, paired := d.peerByFingerprint(pin); paired {
				d.probePeerNow(pin, address)
			}
		}
	})
}

func (d *daemon) probePeerNow(pin, hintAddr string) {
	if pin == "" || d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	l := &d.live
	l.mu.Lock()
	if l.probing == nil {
		l.probing = map[string]bool{}
	}
	if l.probing[pin] {
		l.mu.Unlock()
		return
	}
	l.probing[pin] = true
	l.mu.Unlock()

	d.background.Go(func() {
		defer func() {
			l.mu.Lock()
			delete(l.probing, pin)
			l.mu.Unlock()
		}()
		p, ok := d.peerByFingerprint(pin)
		if !ok {
			return
		}
		routes := d.localRoutes(p)
		if hintAddr != "" && !slices.Contains(routes, hintAddr) {
			routes = append([]string{hintAddr}, routes...)
		}
		if len(routes) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(d.runCtx, probePeerTimeout(routes))
		defer cancel()
		slots := make(chan struct{}, min(homeProbes, len(routes)))
		var wg sync.WaitGroup
		run := func(f func()) {
			wg.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				f()
			})
		}
		result := d.probePeer(ctx, routes, p.Fingerprint, run)
		wg.Wait()
		if !result.ready {
			result = d.remotePresence(ctx, p.Fingerprint, result)
		}
		if ctx.Err() != nil && !result.ready {
			return
		}
		d.setProbed(p.Fingerprint, result)
	})
}

func (d *daemon) probeAllPeersNow() {
	d.mu.Lock()
	pins := make([]string, 0, len(d.data.Peers))
	for _, p := range d.data.Peers {
		pins = append(pins, p.Fingerprint)
	}
	d.mu.Unlock()
	for _, pin := range pins {
		d.probePeerNow(pin, "")
	}
}

func tailscaleDevicesEqual(a, b []discovery.TailscaleDevice) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].OS != b[i].OS || a[i].Online != b[i].Online || a[i].Address != b[i].Address || !slices.Equal(a[i].All, b[i].All) {
			return false
		}
	}
	return true
}

// refreshTailnetNow checks listed online Tailscale devices every 5s while a
// home window is open (1s timeout each, bounded). The CLI itself is rate-limited
// to once every 5s by tailscaleInventoryCache.
func (d *daemon) refreshTailnetNow(force bool) {
	if d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	l := &d.live
	l.mu.Lock()
	due := !l.tailnetBusy && (force || l.tailnetAt.IsZero() || time.Since(l.tailnetAt) >= tailnetCheckInterval)
	if due {
		l.tailnetBusy = true
		l.tailnetAt = time.Now()
	}
	l.mu.Unlock()
	if !due {
		return
	}
	d.background.Go(func() {
		defer func() {
			l.mu.Lock()
			l.tailnetBusy = false
			l.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(d.runCtx, 8*time.Second)
		defer cancel()
		snap := d.tailscaleInventory.readSnapshot(ctx, time.Now, discovery.TailscaleStatus)
		mesh := snap.Candidates[:min(len(snap.Candidates), homeMeshLimit)]
		l.mu.Lock()
		changed := !tailscaleDevicesEqual(l.tailnet, snap.Devices)
		l.mesh = mesh
		l.tailnet = snap.Devices
		l.mu.Unlock()
		if d.peekTailnet(ctx, mesh) {
			changed = true
		}
		if changed {
			d.wakeHome()
		}
	})
}

// peekTailnet checks each online Tailscale device with a 1s timeout, bounded to
// homeProbes concurrency. Silent devices are retried every 5s so a device
// starting MeDrop appears quickly; responding devices re-verify reachability
// every 5s without re-fetching their label until their pin changes.
func (d *daemon) peekTailnet(ctx context.Context, mesh []discovery.TailscaleCandidate) bool {
	if len(mesh) == 0 {
		return false
	}
	l := &d.live
	slots := make(chan struct{}, homeProbes)
	var wg sync.WaitGroup
	var changedMu sync.Mutex
	changed := false
	for _, c := range mesh {
		addr := c.Address
		l.mu.Lock()
		old, ok := l.peeked[addr]
		l.mu.Unlock()
		if ok && time.Since(old.at) < 4*time.Second {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			pctx, cancel := context.WithTimeout(ctx, tailnetTimeout)
			defer cancel()
			pin := d.peekPin(pctx, addr)
			about := nearbyAbout{}
			if pin != "" {
				if ok && old.pin == pin && old.about.name != "" {
					about = old.about
				} else {
					about = d.aboutPeer(pctx, addr, pin)
				}
			}
			if ctx.Err() != nil {
				return
			}
			l.mu.Lock()
			if l.peeked == nil {
				l.peeked = map[string]peekedPin{}
			}
			prev := l.peeked[addr]
			now := time.Now()
			l.peeked[addr] = peekedPin{pin, now, about}
			if pin == "" {
				delete(l.tailnetHeard, addr)
			}
			if l.tailnetChecked == nil {
				l.tailnetChecked = map[string]time.Time{}
			}
			if len(l.tailnetChecked) >= homeMeshLimit {
				for k, at := range l.tailnetChecked {
					if now.Sub(at) > tailnetCheckedTTL {
						delete(l.tailnetChecked, k)
					}
				}
			}
			if len(l.tailnetChecked) < homeMeshLimit {
				l.tailnetChecked[addr] = now
			}
			diff := prev.pin != pin || prev.about != about
			l.mu.Unlock()
			if diff {
				changedMu.Lock()
				changed = true
				changedMu.Unlock()
			}
			if pin != "" {
				if _, paired := d.peerByFingerprint(pin); paired {
					d.probePeerNow(pin, addr)
				}
			}
		})
	}
	wg.Wait()
	return changed
}

func (d *daemon) refreshPresence(ctx context.Context) {
	l := &d.live
	slots := make(chan struct{}, homeProbes)
	var wg sync.WaitGroup
	limited := func(f func()) {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			f()
		})
	}
	// Devices on the same Wi-Fi announce themselves. Devices on the same
	// private mesh do not, so ask those that are listed whether MeDrop answers.
	// Offline Tailscale devices are kept only for display and never dialed.
	snap := d.tailscaleInventory.readSnapshot(ctx, time.Now, discovery.TailscaleStatus)
	mesh := snap.Candidates[:min(len(snap.Candidates), homeMeshLimit)]
	l.mu.Lock()
	l.mesh = mesh
	l.tailnet = snap.Devices
	l.mu.Unlock()
	nearby := d.discoveryStatus().Candidates
	nearby = append(nearby, d.auto.fastCandidates()...)
	d.peekNearby(ctx, nearby)
	_ = d.peekTailnet(ctx, mesh)
	d.mu.Lock()
	peers := make([]Peer, 0, len(d.data.Peers))
	for _, p := range d.data.Peers {
		peers = append(peers, p)
	}
	d.mu.Unlock()
	for _, p := range peers {
		wg.Go(func() {
			result := d.probePeer(ctx, d.localRoutes(p), p.Fingerprint, limited)
			if !result.ready {
				result = d.remotePresence(ctx, p.Fingerprint, result)
			}
			if ctx.Err() != nil && !result.ready {
				return
			}
			d.setProbed(p.Fingerprint, result)
		})
	}
	wg.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	for address, v := range l.peeked {
		if time.Since(v.at) > 2*peekRetry {
			delete(l.peeked, address)
		}
	}
	for pin := range l.presence {
		if !slices.ContainsFunc(peers, func(p Peer) bool { return p.Fingerprint == pin }) {
			delete(l.presence, pin)
		}
	}
}

// peekNearby learns which device answers at each address and what it is called.
func (d *daemon) peekNearby(ctx context.Context, nearby []discovery.Candidate) {
	l := &d.live
	slots := make(chan struct{}, homeProbes)
	var wg sync.WaitGroup
	for _, c := range nearby {
		l.mu.Lock()
		old, ok := l.peeked[c.Address]
		l.mu.Unlock()
		keep := peekRetention
		if old.pin == "" {
			keep = peekRetry
		}
		if ok && time.Since(old.at) < keep {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			pin := d.peekPin(ctx, c.Address)
			about := nearbyAbout{}
			if pin != "" {
				about = d.aboutPeer(ctx, c.Address, pin)
			}
			if ctx.Err() != nil {
				return
			}
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.peeked == nil {
				l.peeked = map[string]peekedPin{}
			}
			l.peeked[c.Address] = peekedPin{pin, time.Now(), about}
		})
	}
	wg.Wait()
}

// setPresence must be called without d.mu held. A device that becomes ready
// makes its queued retries due now, so a send waiting for it goes out at once.
// awayAfter is how many checks in a row must fail before a device that was
// ready shows as away. Mobile data and relayed routes miss the odd one.
const awayAfter = 3

// setProbed records the result of a check. A closed connection or a failed send
// is certain and goes to setPresence directly.
func (d *daemon) setProbed(pin string, v presence) {
	d.live.mu.Lock()
	if d.live.misses == nil {
		d.live.misses = map[string]int{}
	}
	if v.ready {
		delete(d.live.misses, pin)
	} else if d.live.presence[pin].ready {
		d.live.misses[pin]++
		if d.live.misses[pin] < awayAfter {
			d.live.mu.Unlock()
			return
		}
		delete(d.live.misses, pin)
	}
	d.live.mu.Unlock()
	d.setPresence(pin, v)
}

func (d *daemon) setPresence(pin string, v presence) {
	v.near = v.route == remoteRoute(pin) && d.remoteNear(pin)
	d.live.mu.Lock()
	if d.live.presence == nil {
		d.live.presence = map[string]presence{}
	}
	prev := d.live.presence[pin]
	wasReady := prev.ready
	d.live.presence[pin] = v
	d.live.mu.Unlock()
	if prev != v {
		d.wakeHome()
	}
	if v.ready {
		d.maybeFetchProfile(pin, v.route, !wasReady)
	}
	if !v.ready || wasReady {
		return
	}
	// Lock order is d.mu, then d.live.mu, so live.mu is released first.
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	type prior struct {
		idx  int
		next time.Time
	}
	changed := []prior{}
	for i := range d.data.Queue {
		j := &d.data.Queue[i]
		if j.Status != "queued" || !j.networkRetryEligible || j.TargetFingerprint != pin || j.elapsed(now) || !now.Before(j.Next) || d.jobCancels[j.ID] != nil {
			continue
		}
		changed = append(changed, prior{i, j.Next})
		j.Next = now
	}
	if len(changed) == 0 {
		return
	}
	if err := d.save(); err != nil {
		for _, old := range changed {
			d.data.Queue[old.idx].Next = old.next
		}
		return
	}
	d.signalQueueLocked()
}

// notePairedPeerReady records that an authenticated paired peer just completed
// a valid request, clearing probe misses and waking queued network retries.
func (d *daemon) notePairedPeerReady(pin, remoteAddr string) {
	if d.runCtx != nil && d.runCtx.Err() != nil {
		return
	}
	d.live.mu.Lock()
	prev := d.live.presence[pin]
	delete(d.live.misses, pin)
	if prev.ready {
		d.live.mu.Unlock()
		return
	}
	d.live.mu.Unlock()
	// The address it just came from beats the remembered one, which may be dead.
	route := prev.route
	if remoteIP := hostIP(remoteAddr); remoteIP != "" {
		if p, ok := d.peerByFingerprint(pin); ok {
			for _, ep := range append([]string{p.Address}, p.Endpoints...) {
				if hostIP(ep) == remoteIP {
					route = ep
					break
				}
			}
		}
	}
	// Without a known way back there is nothing to send to.
	if _, ok := d.peerByFingerprint(pin); !ok || route == "" {
		return
	}
	d.setPresence(pin, presence{ready: true, known: true, route: route})
}

func probePeerTimeout(routes []string) time.Duration {
	timeout := 3 * time.Second
	for _, route := range routes {
		if t := probeTimeoutsFor(route).total + time.Second; t > timeout {
			timeout = t
		}
	}
	return timeout
}

// forgetRoute drops what was learned about a device whose record was edited,
// so the addresses just entered are used first.
func (d *daemon) forgetRoute(pin string) {
	d.live.mu.Lock()
	defer d.live.mu.Unlock()
	delete(d.live.presence, pin)
	d.live.refreshed = time.Time{}
}

// probePeer asks every address at once and takes the first that answers with
// the pinned certificate.
func (d *daemon) probePeer(ctx context.Context, routes []string, pin string, run func(func())) presence {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answers := make(chan routeObservation, len(routes))
	for _, route := range routes {
		run(func() {
			answers <- probeReachabilityEndpoint(ctx, route, pin, d.cert, d.routePolicy.Dialer(probeTimeoutsFor(route).dial))
		})
	}
	var out presence
	for range routes {
		a := <-answers
		if a.Status == "reachable" {
			return presence{ready: true, known: true, route: a.Endpoint}
		}
		out.known = out.known || a.Status != "not_probed"
	}
	return out
}

// peerRoutes orders a paired device's addresses: the one that last answered,
// those exchanged at pairing, then any nearby address claiming its identity.
// The pinned certificate is still checked on every connection.
func (d *daemon) peerRoutes(p Peer) []string {
	var routes []string
	add := func(ep string) {
		if ep != "" && !slices.Contains(routes, ep) {
			routes = append(routes, ep)
		}
	}
	d.live.mu.Lock()
	defer d.live.mu.Unlock()
	away := remoteRoute(p.Fingerprint)
	v := d.live.presence[p.Fingerprint]
	if v.ready && v.route != away {
		add(v.route)
	}
	add(p.Address)
	for _, ep := range p.Endpoints {
		add(ep)
	}
	for _, ep := range d.live.near[p.Fingerprint] {
		add(ep)
	}
	for address, v := range d.live.peeked {
		if v.pin == p.Fingerprint && time.Since(v.at) < 2*peekRetention {
			add(address)
		}
	}
	if v.ready && v.route == away {
		add(away) // last: any address nearby is better
	}
	return routes
}

var errPeeked = errors.New("certificate seen")

// peekPin reads which certificate a nearby device presents and hangs up
// before sending this device's own. It is a hint for display only.
func (d *daemon) peekPin(ctx context.Context, address string) string {
	if !permittedProbeEndpoint(address) {
		return ""
	}
	conn, err := d.routePolicy.Dialer(peekTimeout)(ctx, "tcp", address)
	if err != nil {
		return ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
	pin := ""
	_ = tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if validCert(raw) == nil {
				pin = fingerprint(raw[0])
			}
			return errPeeked
		}}).HandshakeContext(ctx)
	return pin
}

func jobState(j Job) string {
	switch j.Status {
	case "queued":
		if j.Error == errAwaitingApproval.Error() {
			return "asking"
		}
		return "waiting"
	case "sending":
		// The receiver's person is asked again every few seconds. Do not
		// flicker between the two states.
		if !j.awaitingSince.IsZero() {
			return "asking"
		}
		return "sending"
	case "complete":
		return "done"
	case "failed":
		if j.Error == errDeclined.Error() {
			return "declined"
		}
	}
	return j.Status
}

func (d *daemon) homeView(name string) homeView {
	return d.homeViewWithAnnounced(name, d.discoveryStatus().Candidates)
}

// tailnetDeviceKind guesses from what Tailscale lists. It has no field for the
// kind of device, but tablets usually carry it in their name.
func tailnetDeviceKind(name, osName string) string {
	switch strings.ToLower(osName) {
	case "ios", "android":
		words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) })
		for _, w := range words {
			if w == "tab" || w == "pad" || w == "tablet" || w == "ipad" {
				return "tablet"
			}
		}
		return "phone"
	default:
		return "computer"
	}
}

func tailnetOSExcluded(osName string) bool {
	switch strings.ToLower(osName) {
	case "ios", "tvos", "watchos":
		return true
	default:
		return false
	}
}

func hostIP(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return host
}

func (d *daemon) homeViewWithAnnounced(name string, announced []discovery.Candidate) homeView {
	selfAddrs := d.peerAddresses()
	selfAddr := "127.0.0.1:0"
	if len(selfAddrs) > 0 {
		selfAddr = selfAddrs[0]
	}
	selfIPs := map[string]bool{}
	for _, ep := range selfAddrs {
		if ip := hostIP(ep); ip != "" {
			selfIPs[ip] = true
		}
	}
	v := homeView{Self: homeSelf{Name: name, Fingerprint: d.ownPin(), Address: selfAddr, PictureShared: true}, Listening: d.listeningView(), Pairing: d.pairingView(),
		People: []homePeer{}, Nearby: []homeNearby{}, Tailnet: []homeTailnet{}, Incoming: []incomingNotice{}, SyncAsks: []homeSyncAsk{}, Sending: []homeSend{}, Received: []Item{}}
	now := time.Now()
	asks := d.syncAsks.snapshot(now)

	d.mu.Lock()
	d.live.mu.Lock()
	v.Self.Picture = d.data.Config.SelfPictures.active()
	v.Self.PictureChosen = d.data.Config.SelfPictures.Chosen != ""
	v.Self.PictureShared = !d.data.Config.PictureSharingOff
	v.Self.Kind = cmp.Or(d.data.Config.SelfKind, ownDevice())
	// Someone updating has a name or devices already and is not asked.
	v.Self.Setup = !d.data.Config.SetupSkipped && d.data.Config.SelfKind == "" && d.data.Config.SelfName == "" && len(d.data.Peers) == 0
	hidden := map[string]bool{v.Self.Fingerprint: true}
	paired := map[string]bool{}    // every address this or a paired device uses
	pairedIPs := map[string]bool{} // every IP a paired device uses
	for _, ep := range selfAddrs {
		paired[ep] = true // one of this device's networks can hear another
	}
	for pin := range d.data.BlockedPeers {
		hidden[pin] = true
	}
	for _, p := range d.data.Peers {
		hidden[p.Fingerprint] = true
		for _, ep := range append([]string{p.Address}, p.Endpoints...) {
			paired[ep] = true
			if ip := hostIP(ep); ip != "" {
				pairedIPs[ip] = true
			}
		}
		mine := !d.requiresIncomingApprovalLocked(p.Name, p.Fingerprint)
		row := homePeer{Name: p.Name, Label: peerDisplayLabel(p, mine), Device: cmp.Or(p.Kind, p.Device), OS: p.OS, Picture: peerDisplayPicture(p), PictureChosen: p.CustomPicture != "", Fingerprint: p.Fingerprint, Mine: mine, Presence: "unknown"}
		if seen := d.live.presence[p.Fingerprint]; seen.ready {
			row.Presence, row.Via = "ready", routeVia(p.Fingerprint, seen)
		} else if seen.known {
			row.Presence = "away"
		}
		v.People = append(v.People, row)
	}
	slices.SortFunc(v.People, func(a, b homePeer) int {
		return strings.Compare(strings.ToLower(a.Name)+a.Fingerprint, strings.ToLower(b.Name)+b.Fingerprint)
	})
	type nearbyEntry struct {
		row      homeNearby
		verified bool
	}
	var nearbyEntries []nearbyEntry
	verifiedNames := map[string]bool{}
	offer := func(c discovery.Candidate, needsAnswer bool) {
		seen := d.live.peeked[c.Address]
		pin := seen.pin
		if hidden[pin] || paired[c.Address] || needsAnswer && pin == "" {
			return
		}
		if pin != "" {
			hidden[pin] = true // one tile per device, however it is connected
		}
		name, device := discovery.DisplayLabel(c.Name), ""
		if seen.about.name != "" {
			name, device = seen.about.name, seen.about.device
		}
		verified := pin != ""
		if verified {
			verifiedNames[strings.ToLower(strings.TrimSpace(name))] = true
		}
		nearbyEntries = append(nearbyEntries, nearbyEntry{
			row:      homeNearby{Name: name, Address: c.Address, Device: device},
			verified: verified,
		})
	}
	for _, c := range announced {
		offer(c, false)
	}
	for _, c := range d.auto.fastCandidates() {
		offer(c, true)
	}
	for _, c := range d.live.mesh {
		offer(c.Candidate, true)
	}
	for addr, at := range d.live.tailnetHeard {
		if now.Sub(at) <= tailnetHeardTTL && d.live.peeked[addr].pin != "" {
			offer(discovery.Candidate{Address: addr}, true)
		}
	}
	for _, c := range d.live.scanned {
		offer(c, true)
	}
	nearbyAddrs := map[string]bool{}
	nearbyIPs := map[string]bool{}
	for _, e := range nearbyEntries {
		// One device, one row: drop an unverified hint when a verified row
		// already has the same name. A verified row is never hidden.
		if !e.verified && verifiedNames[strings.ToLower(strings.TrimSpace(e.row.Name))] {
			continue
		}
		v.Nearby = append(v.Nearby, e.row)
		nearbyAddrs[e.row.Address] = true
		if ip := hostIP(e.row.Address); ip != "" {
			nearbyIPs[ip] = true
		}
	}
	seenTailnet := map[string]bool{}
	for _, dev := range d.live.tailnet {
		if tailnetOSExcluded(dev.OS) {
			continue
		}
		skip := false
		for _, addr := range dev.All {
			ip := hostIP(addr)
			if paired[addr] || pairedIPs[ip] || selfIPs[ip] || nearbyAddrs[addr] || nearbyIPs[ip] || d.live.peeked[addr].pin != "" {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		key := dev.Address
		if key == "" {
			key = "name:" + strings.ToLower(dev.Name)
		}
		if seenTailnet[key] {
			continue
		}
		seenTailnet[key] = true
		v.Tailnet = append(v.Tailnet, homeTailnet{
			Name:   dev.Name,
			Device: tailnetDeviceKind(dev.Name, dev.OS),
			OS:     dev.OS,
			Online: dev.Online,
		})
	}
	slices.SortFunc(v.Tailnet, func(a, b homeTailnet) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if an != bn {
			return strings.Compare(an, bn)
		}
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(a.OS, b.OS)
	})
	if len(v.Tailnet) > homeTailnetLimit {
		v.Tailnet = v.Tailnet[:homeTailnetLimit]
	}
	d.sweepIncomingApprovalsLocked(now)
	for _, n := range d.incomingApprovals {
		if n.State == "pending" {
			n.Peer = d.homeLabelLocked(n.Peer)
			v.Incoming = append(v.Incoming, n)
		}
	}
	slices.SortFunc(v.Incoming, func(a, b incomingNotice) int { return a.Expires.Compare(b.Expires) })
	for _, a := range asks {
		peerName, p, ok := d.findPeerByFingerprintLocked(a.fingerprint)
		if !ok {
			continue
		}
		if _, blocked := d.data.BlockedPeers[a.fingerprint]; blocked {
			continue
		}
		mine := !d.requiresIncomingApprovalLocked(peerName, a.fingerprint)
		v.SyncAsks = append(v.SyncAsks, homeSyncAsk{
			ID:          a.id,
			Peer:        peerName,
			Label:       peerDisplayLabel(p, mine),
			Fingerprint: a.fingerprint,
			Name:        a.name,
		})
	}
	slices.SortFunc(v.SyncAsks, func(a, b homeSyncAsk) int {
		if c := strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	finished := 0
	for i := len(d.data.Queue) - 1; i >= 0; i-- {
		j := d.data.Queue[i]
		if j.terminal() {
			if finished++; finished > homeFinished {
				continue
			}
		}
		row := homeSend{ID: j.ID, Peer: j.Peer, Fingerprint: j.TargetFingerprint, Kind: j.Kind, Files: len(j.Files), State: jobState(j), Error: j.Error, Skipped: j.Skipped}
		for _, f := range j.Files {
			row.Bytes += f.Size
		}
		if len(j.Files) > 0 {
			row.Name = j.Files[0].Name
		}
		if p := d.outbound[j.ID]; p != nil {
			row.Sent = p.snapshot(now).StreamedBytes
		}
		v.Sending = append(v.Sending, row)
	}
	candidates := make([]Item, 0, min(len(d.data.Inbox), homeReceived))
	for i := len(d.data.Inbox) - 1; i >= 0; i-- {
		if !d.data.Inbox[i].Dismissed {
			item := d.data.Inbox[i]
			item.Sender = d.homeLabelLocked(item.Sender)
			candidates = append(candidates, item)
		}
	}
	v.Folder = d.data.Config.Receiving.DefaultDir
	d.live.mu.Unlock()
	d.mu.Unlock()

	v.Visible = d.visibility()
	v.Remote = d.remoteView()
	v.Stale = engine.replaced()
	v.Guest = d.guestView()
	v.Nearby = append(v.Nearby, d.localSendNearby()...)
	v.Incoming = append(v.Incoming, d.localSendIncoming()...)
	v.Sending = append(v.Sending, d.localSendSending()...)
	v.Received = d.filterPresentReceived(candidates)
	return v
}

// homeLabelLocked is the name shown for a paired device, or name itself when it is gone.
func (d *daemon) homeLabelLocked(name string) string {
	p, ok := d.data.Peers[name]
	if !ok {
		return name
	}
	return peerDisplayLabel(p, !d.requiresIncomingApprovalLocked(p.Name, p.Fingerprint))
}

func (d *daemon) filterPresentReceived(candidates []Item) []Item {
	if len(candidates) == 0 {
		return []Item{}
	}
	now := time.Now()
	budget := receivedStatLimit
	out := make([]Item, 0, min(len(candidates), homeReceived))
	seenPaths := map[string]struct{}{}
	for _, item := range candidates {
		if len(out) >= homeReceived {
			break
		}
		if item.Kind != "file" {
			out = append(out, item)
			continue
		}
		cleanPath := ""
		if item.Path != "" {
			cleanPath = filepath.Clean(item.Path)
			if _, seen := seenPaths[cleanPath]; seen {
				continue
			}
		}
		exists, ok := d.fileExistsCached(item.Path, now, &budget)
		if !ok {
			break // stat budget exhausted; never show an unchecked file as present
		}
		if exists {
			if cleanPath != "" {
				seenPaths[cleanPath] = struct{}{}
			}
			out = append(out, item)
		}
	}
	return out
}

// fileExistsCached runs Lstat outside d.mu and caches results for receivedStatTTL.
// Only "does not exist" hides a row; permission or drive errors keep it visible.
// Returns checked=false when the per-call stat budget is exhausted.
func (d *daemon) fileExistsCached(itemPath string, now time.Time, budget *int) (exists, checked bool) {
	if itemPath == "" {
		return false, true
	}
	full := itemPath
	if !filepath.IsAbs(full) {
		if d.dir == "" {
			return false, true
		}
		full = filepath.Join(d.dir, full)
	}
	d.live.mu.Lock()
	if entry, ok := d.live.fileStats[full]; ok && now.Sub(entry.at) < receivedStatTTL {
		d.live.mu.Unlock()
		return entry.exists, true
	}
	d.live.mu.Unlock()

	if budget != nil {
		if *budget <= 0 {
			return false, false
		}
		*budget--
	}

	_, err := os.Lstat(full)
	exists = !errors.Is(err, os.ErrNotExist)

	d.live.mu.Lock()
	if d.live.fileStats == nil {
		d.live.fileStats = map[string]statEntry{}
	}
	if len(d.live.fileStats) >= 1024 {
		for k, v := range d.live.fileStats {
			if now.Sub(v.at) >= receivedStatTTL {
				delete(d.live.fileStats, k)
			}
		}
	}
	d.live.fileStats[full] = statEntry{exists: exists, at: now}
	d.live.mu.Unlock()
	return exists, true
}

func (d *daemon) controlHome(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	since := r.URL.Query().Get("since")
	// Nobody is looking, only waiting to be notified. Ask no other device.
	background := r.URL.Query().Get("background") == "1"
	for deadline := time.Now().Add(homeWait); ; {
		if !background {
			opened := d.noteHomeWindowOpen()
			d.auto.noteWindowOpen()
			d.refreshLive(opened)
			d.localSendLook()
		}
		waitCh := d.homeWaitCh()
		v := d.homeView(d.selfLabel())
		raw, err := json.Marshal(v)
		if err != nil {
			http.Error(w, "state unavailable", http.StatusInternalServerError)
			return
		}
		sum := sha256.Sum256(raw)
		if v.Revision = hex.EncodeToString(sum[:8]); v.Revision != since || !time.Now().Before(deadline) {
			emit(w, v)
			return
		}
		tick := homeTick
		if slices.ContainsFunc(v.Sending, func(s homeSend) bool { return s.State == "sending" }) {
			tick = homeActiveTick
		}
		if background {
			tick = homeBackgroundTick
		}
		timer := time.NewTimer(tick)
		select {
		case <-r.Context().Done():
			timer.Stop()
			return
		case <-waitCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}
