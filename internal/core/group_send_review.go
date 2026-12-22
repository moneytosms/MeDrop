package core

import "maps"

// A reviewed group send is an opt-in guard for the existing native file send.
// It never grants trust or resolves a new membership on behalf of a client.
// Each enqueue compares the exact reviewed membership at commit time under
// the daemon lock; a sequence of multiple enqueues is not an atomic batch.
type groupSendReview struct {
	AdHoc   bool              `json:"ad_hoc,omitempty"`
	Group   string            `json:"group"`
	Members map[string]string `json:"members"`
}

func (r *groupSendReview) validFor(peer, pin string) bool {
	if r == nil || (r.AdHoc && (r.Group != "" || len(r.Members) < 2) || !r.AdHoc && !groupNamePattern.MatchString(r.Group)) || len(r.Members) == 0 || len(r.Members) > peerBookLimit || !validReceivingFingerprint(pin) || r.Members[peer] != pin {
		return false
	}
	seen := map[string]bool{}
	for name, value := range r.Members {
		if validConfigPeerName(name) != nil || !validReceivingFingerprint(value) || r.AdHoc && seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

// Caller holds d.mu. Compare stored membership as well as every live pin;
// filtered GET results are not an authorization for a different stored map.
func (d *daemon) groupSendMatchesLocked(r *groupSendReview) bool {
	if r == nil {
		return true
	}
	existing, present := d.data.PeerBook.Groups[r.Group]
	if !r.AdHoc && (!present || !maps.Equal(existing, r.Members)) {
		return false
	}
	for name, pin := range r.Members {
		peer, ok := d.data.Peers[name]
		if !ok || peer.Fingerprint != pin {
			return false
		}
	}
	return true
}
