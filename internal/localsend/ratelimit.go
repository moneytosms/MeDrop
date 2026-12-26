package localsend

import (
	"net/netip"
	"sync"
	"time"
)

const maxRateEntries = 512

type rateBucket struct {
	windowStart time.Time
	count       int
}

// ipRateLimiter enforces a per-IP fixed-window request limit with bounded memory.
type ipRateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	entries map[netip.Addr]rateBucket
}

func newIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	return &ipRateLimiter{
		limit:   limit,
		window:  window,
		entries: make(map[netip.Addr]rateBucket),
	}
}

func (l *ipRateLimiter) allow(ip netip.Addr, now time.Time) bool {
	addr := ip.Unmap()
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.entries[addr]
	if !ok || now.Sub(b.windowStart) >= l.window {
		if !ok && len(l.entries) >= maxRateEntries {
			for k, v := range l.entries {
				if now.Sub(v.windowStart) >= l.window {
					delete(l.entries, k)
				}
			}
			if len(l.entries) >= maxRateEntries {
				return false
			}
		}
		l.entries[addr] = rateBucket{windowStart: now, count: 1}
		return true
	}
	if b.count >= l.limit {
		return false
	}
	b.count++
	l.entries[addr] = b
	return true
}
