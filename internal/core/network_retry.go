package core

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"syscall"
	"time"
)

const (
	networkSampleInterval = 30 * time.Second
	networkWakeCooldown   = 2 * time.Minute
	networkWakeLimit      = 8
)

// Only concrete OS dial failures count. Neither a TLS/pin/HTTP/content
// failure nor a rejected dial policy is evidence of a newly usable network.
func networkDialFailure(err error) bool {
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" || (op.Net != "tcp" && op.Net != "tcp4" && op.Net != "tcp6") {
		return false
	}
	for _, reason := range []error{syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.ECONNREFUSED, syscall.ETIMEDOUT, syscall.ENETDOWN} {
		if errors.Is(op.Err, reason) {
			return true
		}
	}
	if runtime.GOOS == "windows" {
		// Winsock system errors are not the synthetic portable syscall constants.
		var n syscall.Errno
		if errors.As(op.Err, &n) {
			switch n {
			case 10050, 10051, 10060, 10061, 10065:
				return true
			}
		}
	}
	return false
}

// This is local OS interface metadata, not discovery or network probing.
// A partial/oversized/failed read is unusable rather than an empty network.
func networkMembership() ([]string, error) {
	links, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	if len(links) > 128 {
		return nil, errors.New("interface membership exceeds bound")
	}
	set := map[string]bool{}
	for _, link := range links {
		if link.Flags&net.FlagUp == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := link.Addrs()
		if err != nil {
			return nil, err
		}
		if len(addresses) > 512 {
			return nil, errors.New("address membership exceeds bound")
		}
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err != nil {
				return nil, errors.New("unusable address membership")
			}
			ip := prefix.Addr().Unmap()
			if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			// Preserve the assigned address and prefix length, not just its subnet.
			// An IP or interface change can establish a new path even within a subnet.
			key := strconv.Itoa(link.Index) + "/" + prefix.String()
			set[key] = true
			if len(set) > 512 {
				return nil, errors.New("address membership exceeds bound")
			}
		}
	}
	result := make([]string, 0, len(set))
	for key := range set {
		result = append(result, key)
	}
	slices.Sort(result)
	return result, nil
}

type membershipDebounce struct {
	initialized         bool
	baseline, candidate []string
	samples             int
	lastWake            time.Time
}

func (m *membershipDebounce) observe(now time.Time, sample []string, err error) bool {
	if err != nil {
		m.candidate = nil
		m.samples = 0
		return false
	}
	if !m.initialized {
		if m.samples == 0 || !slices.Equal(m.candidate, sample) {
			m.candidate = slices.Clone(sample)
			m.samples = 1
			return false
		}
		m.initialized = true
		m.baseline = slices.Clone(sample)
		m.candidate = nil
		m.samples = 0
		return false
	}
	if slices.Equal(m.baseline, sample) {
		m.candidate = nil
		m.samples = 0
		return false
	}
	if !slices.Equal(m.candidate, sample) || m.samples == 0 {
		m.candidate = slices.Clone(sample)
		m.samples = 1
		return false
	}
	m.samples++
	if m.samples < 2 {
		return false
	}
	added := false
	for _, member := range sample {
		if !slices.Contains(m.baseline, member) {
			added = true
			break
		}
	}
	// A stable removal is remembered, but cannot wake retries. A changed
	// snapshot during the cooldown is remembered too, not deferred for a storm.
	m.baseline = slices.Clone(sample)
	m.candidate = nil
	m.samples = 0
	if !added || !m.lastWake.IsZero() && now.Sub(m.lastWake) < networkWakeCooldown {
		return false
	}
	m.lastWake = now
	return true
}

func (d *daemon) networkRetryLoop(ctx context.Context) {
	var observer membershipDebounce
	sample, err := networkMembership()
	observer.observe(time.Now(), sample, err)
	tick := time.NewTicker(networkSampleInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			sample, err := networkMembership()
			now := time.Now()
			if observer.observe(now, sample, err) && ctx.Err() == nil {
				d.advanceNetworkRetries(now)
			}
		}
	}
}

// A wake only advances the next eligible dispatch time. Attempts, errors,
// routes, trust, source data and expiry remain untouched.
func (d *daemon) advanceNetworkRetries(now time.Time) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	type prior struct {
		idx  int
		next time.Time
	}
	changed := []prior{}
	for i := range d.data.Queue {
		j := &d.data.Queue[i]
		peer, paired := d.data.Peers[j.Peer]
		if j.Status != "queued" || !j.networkRetryEligible || j.Attempts < 1 || j.Attempts >= 16 || j.elapsed(now) || !now.Before(j.Next) || d.jobCancels[j.ID] != nil || !paired || peer.Fingerprint != j.TargetFingerprint || peer.Address == "" {
			continue
		}
		changed = append(changed, prior{i, j.Next})
		j.Next = now
		if len(changed) >= networkWakeLimit {
			break
		}
	}
	if len(changed) == 0 {
		return 0
	}
	if err := d.save(); err != nil {
		for _, old := range changed {
			d.data.Queue[old.idx].Next = old.next
		}
		return 0
	}
	for _, old := range changed {
		d.data.Queue[old.idx].networkRetryEligible = false
	}
	d.signalQueueLocked()
	return len(changed)
}
