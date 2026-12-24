package core

import (
	"net/netip"
	"sync"
)

// MobileNetwork describes one private network address supplied by the host OS
// when Go cannot enumerate interfaces directly (for example on recent Android).
type MobileNetwork struct {
	Kind      string `json:"kind"` // "lan" or "mesh"
	Interface string `json:"interface"`
	Address   string `json:"address"`
}

var (
	mobileNetworksMu       sync.RWMutex
	mobileNetworksList     []localNetwork
	mobileNetworksOverride bool
)

// SetMobileNetworks installs host-supplied private local networks for ListenAuto.
// Passing nil clears the override and restores system interface enumeration.
// Every candidate is re-validated through describeNetwork so mobile data,
// public addresses, virtual bridges and non-Tailscale VPNs are never accepted.
func SetMobileNetworks(list []MobileNetwork) {
	if list == nil {
		mobileNetworksMu.Lock()
		mobileNetworksList = nil
		mobileNetworksOverride = false
		mobileNetworksMu.Unlock()
		return
	}
	filtered := make([]localNetwork, 0, min(len(list), maxListenNets))
	for _, entry := range list {
		if len(filtered) >= maxListenNets {
			break
		}
		addr, err := netip.ParseAddr(entry.Address)
		if err != nil {
			continue
		}
		addr = addr.Unmap()
		if !addr.Is4() {
			continue
		}
		prefix := netip.PrefixFrom(addr, 32)
		isTunnel := entry.Kind == "mesh"
		if n, ok := describeNetwork(entry.Interface, isTunnel, prefix); ok {
			filtered = append(filtered, n)
		}
	}
	mobileNetworksMu.Lock()
	mobileNetworksList = filtered
	mobileNetworksOverride = true
	mobileNetworksMu.Unlock()
}

func init() {
	base := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		mobileNetworksMu.RLock()
		override := mobileNetworksOverride
		var out []localNetwork
		if override {
			out = append([]localNetwork(nil), mobileNetworksList...)
		}
		mobileNetworksMu.RUnlock()
		if override {
			return out, nil
		}
		return base()
	}
}
