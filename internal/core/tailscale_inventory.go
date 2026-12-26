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
	mu         sync.Mutex
	refreshed  time.Time
	inflight   chan struct{}
	result     discovery.TailscaleInventory
	devices    []discovery.TailscaleDevice
	hasDevices bool
}

type inventoryReader func(context.Context, int) ([]discovery.TailscaleCandidate, error)
type snapshotReader func(context.Context, int) (discovery.TailscaleSnapshot, error)

func (c *tailscaleInventoryCache) read(ctx context.Context, now func() time.Time, lookup inventoryReader) discovery.TailscaleInventory {
	inv, _ := c.readInternal(ctx, now, false, func(ctx context.Context, port int) (discovery.TailscaleSnapshot, error) {
		candidates, err := lookup(ctx, port)
		return discovery.TailscaleSnapshot{Candidates: candidates}, err
	})
	return inv
}

func (c *tailscaleInventoryCache) readSnapshot(ctx context.Context, now func() time.Time, lookup snapshotReader) discovery.TailscaleSnapshot {
	inv, devices := c.readInternal(ctx, now, true, lookup)
	return discovery.TailscaleSnapshot{Candidates: inv.Candidates, Devices: devices}
}

func (c *tailscaleInventoryCache) readInternal(ctx context.Context, now func() time.Time, wantDevices bool, lookup snapshotReader) (discovery.TailscaleInventory, []discovery.TailscaleDevice) {
	unavailable := discovery.TailscaleInventory{
		Candidates: []discovery.TailscaleCandidate{},
		Message:    "Tailscale device list unavailable. Pair using a QR code or enter the peer's Tailscale IP or MagicDNS name.",
	}
	for {
		if ctx.Err() != nil {
			return unavailable, nil
		}
		c.mu.Lock()
		if !c.refreshed.IsZero() && now().Sub(c.refreshed) < inventoryRefreshInterval && (!wantDevices || c.hasDevices) {
			result := c.result
			devices := c.devices
			c.mu.Unlock()
			return result, devices
		}
		if waiting := c.inflight; waiting != nil {
			c.mu.Unlock()
			select {
			case <-waiting:
				continue
			case <-ctx.Done():
				return unavailable, nil
			}
		}
		c.inflight = make(chan struct{})
		c.mu.Unlock()

		result := unavailable
		var devices []discovery.TailscaleDevice
		if snap, err := lookup(ctx, discovery.DefaultTailscalePeerPort); err == nil {
			result.Available = true
			result.Candidates = append(result.Candidates, snap.Candidates...)
			result.Message = "Tailnet devices are unverified and may not run MeDrop. Pair explicitly before sending."
			if wantDevices {
				devices = append(devices, snap.Devices...)
			}
		}
		c.mu.Lock()
		if ctx.Err() == nil {
			c.result, c.refreshed = result, now()
			if wantDevices {
				c.devices, c.hasDevices = devices, true
			} else {
				c.devices, c.hasDevices = nil, false
			}
		}
		close(c.inflight)
		c.inflight = nil
		c.mu.Unlock()
		return result, devices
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
