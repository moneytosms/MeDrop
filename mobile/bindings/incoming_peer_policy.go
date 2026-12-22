package bindings

import (
	"encoding/json"
	"errors"

	"deviceshare/internal/client"
)

func (s *Session) IncomingPeerPolicies() (string, error) {
	v, e := client.ListIncomingPeerPolicies(s.ctx, s.state)
	if e != nil {
		return "", e
	}
	raw, e := json.Marshal(v)
	return string(raw), e
}
func (s *Session) SetIncomingPeerPolicy(peer, pin, revision, expected, mode string) (string, error) {
	v, e := client.ListIncomingPeerPolicies(s.ctx, s.state)
	if e != nil {
		return "", e
	}
	if v.Revision != revision {
		return "", errors.New("incoming peer policy changed; reload before review")
	}
	for _, p := range v.Peers {
		if p.Peer == peer && p.Fingerprint == pin && p.Mode == expected {
			if e = client.SetIncomingPeerPolicy(s.ctx, s.state, v, p, mode); e != nil {
				return "", e
			}
			return mode, nil
		}
	}
	return "", errors.New("paired device or incoming policy changed")
}
