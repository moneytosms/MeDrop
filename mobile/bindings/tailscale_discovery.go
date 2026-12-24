package bindings

import (
	"deviceshare/internal/client"
)

// TailscaleCandidatesFromPeer reads unverified hints from one explicitly
// selected, mutually paired source that grants this session's access.
func (s *Session) TailscaleCandidatesFromPeer(peer, fingerprint string) (string, error) {
	raw, err := client.Call(s.ctx, s.state, "POST", "discovery/tailscale-from-peer", map[string]string{"peer": peer, "target_fingerprint": fingerprint})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
