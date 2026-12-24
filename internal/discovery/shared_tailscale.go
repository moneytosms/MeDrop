package discovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
)

const SharedTailscaleMaxCandidates = 128
const SharedTailscaleMaxBytes = 64 << 10

// SharedTailscaleHints is the entire peer-visible schema. It intentionally
// contains no membership, identity, status metadata, keys or remote prose.
type SharedTailscaleHints struct {
	Candidates []TailscaleCandidate `json:"candidates"`
}

// DecodeSharedTailscaleHints accepts only canonical numeric Tailscale ranges
// and the default hint port. The receiving UI must never interpret as trust.
func DecodeSharedTailscaleHints(raw []byte) (SharedTailscaleHints, error) {
	var out SharedTailscaleHints
	invalid := errors.New("invalid shared Tailscale hints")
	if len(raw) > SharedTailscaleMaxBytes {
		return out, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF || out.Candidates == nil || len(out.Candidates) > SharedTailscaleMaxCandidates {
		return SharedTailscaleHints{}, invalid
	}
	seen := map[netip.Addr]bool{}
	for _, row := range out.Candidates {
		if !cleanLabel(row.Name) || len(row.AlternateAddresses) > 2 {
			return SharedTailscaleHints{}, invalid
		}
		for _, addr := range append([]string{row.Address}, row.AlternateAddresses...) {
			ep, err := netip.ParseAddrPort(addr)
			a := ep.Addr()
			if err != nil || ep.Port() != DefaultTailscalePeerPort || a.Zone() != "" || a.Is4In6() || !isMeshIP(a) || seen[a] || ep.String() != addr {
				return SharedTailscaleHints{}, invalid
			}
			seen[a] = true
		}
	}
	return out, nil
}
