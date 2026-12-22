package client

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
)

type NetworkInterface struct {
	Name      string   `json:"name"`
	Up        bool     `json:"up"`
	Loopback  bool     `json:"loopback"`
	Addresses []string `json:"addresses"`
	Warning   string   `json:"warning,omitempty"`
}

type NetworkPeer struct {
	Name        string   `json:"name"`
	Address     string   `json:"address"`
	Endpoints   []string `json:"endpoints,omitempty"`
	Fingerprint string   `json:"fingerprint"`
}

type NativeOutboundPolicy struct {
	Active bool     `json:"active"`
	Allow  []string `json:"allow_cidrs"`
	Block  []string `json:"block_cidrs"`
}
type NetworkReport struct {
	NativeOutboundPolicy *NativeOutboundPolicy `json:"native_outbound_policy,omitempty"`
	DaemonReachable      bool                  `json:"daemon_reachable"`
	Listener             *NetworkPeer          `json:"listener,omitempty"`
	ListenScope          string                `json:"listen_scope"`
	Interfaces           []NetworkInterface    `json:"interfaces"`
	Peers                []NetworkPeer         `json:"configured_peers"`
	Reachability         []PeerObservation     `json:"reachability,omitempty"`
	Warnings             []string              `json:"warnings,omitempty"`
}

func addressScope(endpoint string) string {
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil {
		return "unknown"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	ip = ip.Unmap()
	switch {
	case ip.IsLoopback():
		return "loopback"
	case ip.IsUnspecified():
		return "wildcard"
	default:
		return "non-loopback"
	}
}

// InspectNetworks uses OS interface metadata and the authenticated local
// daemon API. It never discovers, probes or alters configured endpoints.
func InspectNetworks(ctx context.Context, state string) NetworkReport {
	report := NetworkReport{ListenScope: "unknown", Interfaces: []NetworkInterface{}, Peers: []NetworkPeer{}}
	interfaces, err := net.Interfaces()
	if err != nil {
		report.Warnings = append(report.Warnings, "Could not list local interfaces.")
	}
	for _, link := range interfaces {
		item := NetworkInterface{
			Name: link.Name, Up: link.Flags&net.FlagUp != 0, Loopback: link.Flags&net.FlagLoopback != 0,
			Addresses: []string{},
		}
		addresses, err := link.Addrs()
		if err != nil {
			item.Warning = "Could not list this interface's addresses."
		}
		for _, addr := range addresses {
			item.Addresses = append(item.Addresses, addr.String())
		}
		slices.Sort(item.Addresses)
		report.Interfaces = append(report.Interfaces, item)
	}
	slices.SortFunc(report.Interfaces, func(a, b NetworkInterface) int { return strings.Compare(a.Name, b.Name) })

	local, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := Call(local, state, "GET", "status", nil)
	if err != nil {
		report.Warnings = append(report.Warnings, "Daemon unavailable.")
		return report
	}
	var status NetworkPeer
	if err := json.Unmarshal(raw, &status); err != nil || status.Address == "" {
		report.Warnings = append(report.Warnings, "Daemon returned an invalid network status.")
		return report
	}
	report.DaemonReachable = true
	report.Listener = &status
	report.ListenScope = addressScope(status.Address)
	// Keep the legacy identity/status payload unchanged for clients that
	// reuse it as a string-only pairing card. Policy is separate and optional.
	if rawPolicy, policyErr := Call(local, state, "GET", "networks/outbound-policy", nil); policyErr == nil {
		var policy NativeOutboundPolicy
		if json.Unmarshal(rawPolicy, &policy) == nil && policy.Allow != nil && policy.Block != nil && policy.Active == (len(policy.Allow)+len(policy.Block) > 0) {
			report.NativeOutboundPolicy = &policy
		}
	}
	raw, err = Call(local, state, "GET", "peers", nil)
	var peers []NetworkPeer
	if err != nil || json.Unmarshal(raw, &peers) != nil {
		report.Warnings = append(report.Warnings, "Configured peers could not be read.")
		return report
	}
	report.Peers = append(report.Peers, peers...)
	slices.SortFunc(report.Peers, func(a, b NetworkPeer) int { return strings.Compare(a.Name, b.Name) })
	// Optional read-only observation cache. An older daemon simply leaves it
	// unavailable; opening diagnostics never probes the network.
	if observations, err := ReadPeerReachability(local, state); err == nil {
		for _, observation := range observations {
			for _, peer := range report.Peers {
				if observationMatchesPeer(observation, peer) {
					report.Reachability = append(report.Reachability, observation)
					break
				}
			}
		}
	}
	return report
}

// The peers and cached observations come from separate read-only calls. A
// concurrent peer or route edit must not associate an observation with a
// different identity or configured endpoint list in this diagnostics view.
func observationMatchesPeer(observation PeerObservation, peer NetworkPeer) bool {
	if observation.Peer != peer.Name || observation.Fingerprint != peer.Fingerprint {
		return false
	}
	seen := map[string]bool{}
	routes := []string{}
	for _, ep := range append([]string{peer.Address}, peer.Endpoints...) {
		if !seen[ep] {
			seen[ep] = true
			routes = append(routes, ep)
		}
	}
	if len(routes) != len(observation.Routes) {
		return false
	}
	for i, ep := range routes {
		if ep != observation.Routes[i].Endpoint {
			return false
		}
	}
	return true
}
