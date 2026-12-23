package core

import (
	"context"
	"net/http"
	"runtime"
	"sync"
	"time"

	"deviceshare/internal/discovery"
)

const inventoryRefreshInterval = 15 * time.Second

type tailscaleInventoryCache struct {
	mu        sync.Mutex
	refreshed time.Time
	inflight  chan struct{}
	result    discovery.TailscaleInventory
}

type inventoryReader func(context.Context, int) ([]discovery.TailscaleCandidate, error)

func (c *tailscaleInventoryCache) read(ctx context.Context, now func() time.Time, lookup inventoryReader) discovery.TailscaleInventory {
	unavailable := discovery.TailscaleInventory{
		Candidates: []discovery.TailscaleCandidate{},
		Message:    "Tailscale device list unavailable. Pair using a QR code or enter the peer's Tailscale IP or MagicDNS name.",
	}
	for {
		if ctx.Err() != nil {
			return unavailable
		}
		c.mu.Lock()
		if !c.refreshed.IsZero() && now().Sub(c.refreshed) < inventoryRefreshInterval {
			result := c.result
			c.mu.Unlock()
			return result
		}
		if waiting := c.inflight; waiting != nil {
			c.mu.Unlock()
			select {
			case <-waiting:
				continue
			case <-ctx.Done():
				return unavailable
			}
		}
		c.inflight = make(chan struct{})
		c.mu.Unlock()

		result := unavailable
		if candidates, err := lookup(ctx, discovery.DefaultTailscalePeerPort); err == nil {
			result.Available = true
			result.Candidates = append(result.Candidates, candidates...)
			result.Message = "Tailnet devices are unverified and may not run MeDrop. Pair explicitly before sending."
		}
		c.mu.Lock()
		if ctx.Err() == nil {
			c.result, c.refreshed = result, now()
		}
		close(c.inflight)
		c.inflight = nil
		c.mu.Unlock()
		return result
	}
}

func (d *daemon) controlTailscaleInventory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid Tailscale inventory request", http.StatusBadRequest)
		return
	}
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
		emit(w, d.tailscaleInventory.read(r.Context(), time.Now, discovery.TailscaleDevices))
	default:
		emit(w, discovery.TailscaleInventory{
			Candidates: []discovery.TailscaleCandidate{},
			Message:    "This platform does not expose the Tailscale device list to MeDrop. Pair by QR or use a Tailscale IP or MagicDNS name.",
		})
	}
}
