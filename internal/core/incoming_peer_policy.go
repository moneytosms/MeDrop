package core

import (
	"net/http"
	"sort"
)

const incomingPeerPolicyLimit = 256

type IncomingPeerPolicy struct {
	Fingerprint string `json:"fingerprint"`
	Mode        string `json:"mode"`
}

type incomingPeerPolicyRow struct {
	Peer            string `json:"peer"`
	Fingerprint     string `json:"fingerprint"`
	Mode            string `json:"mode"`
	RequireApproval bool   `json:"require_approval"`
}
type incomingPolicyView struct {
	Revision               string                  `json:"revision"`
	DefaultRequireApproval bool                    `json:"default_require_approval"`
	Peers                  []incomingPeerPolicyRow `json:"peers"`
}

func validIncomingMode(mode string) bool {
	return mode == "inherit" || mode == "manual" || mode == "automatic"
}
func (d *daemon) incomingModeLocked(name, pin string) string {
	if n, ok := d.data.Config.IncomingPeerPolicies[name]; ok && n.Fingerprint == pin {
		return n.Mode
	}
	return "inherit"
}
func (d *daemon) requiresIncomingApprovalLocked(name, pin string) bool {
	switch d.incomingModeLocked(name, pin) {
	case "manual":
		return true
	case "automatic":
		return false
	default:
		return d.data.Config.Receiving.RequireApproval
	}
}
func (d *daemon) incomingPolicyRevisionLocked() string {
	if d.incomingPolicyRevision == "" {
		d.incomingPolicyRevision = random()
	}
	return d.incomingPolicyRevision
}
func (d *daemon) incomingPolicyRowLocked(p Peer) incomingPeerPolicyRow {
	return incomingPeerPolicyRow{Peer: p.Name, Fingerprint: p.Fingerprint, Mode: d.incomingModeLocked(p.Name, p.Fingerprint), RequireApproval: d.requiresIncomingApprovalLocked(p.Name, p.Fingerprint)}
}
func (d *daemon) controlIncomingPolicy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		d.mu.Lock()
		defer d.mu.Unlock()
		// Keep the review response bounded; a device with more peers can remove
		// old trust records before editing incoming policies.
		if len(d.data.Peers) > 1024 {
			http.Error(w, "incoming policy peer limit reached", 507)
			return
		}
		rows := make([]incomingPeerPolicyRow, 0, len(d.data.Peers))
		for _, p := range d.data.Peers {
			rows = append(rows, d.incomingPolicyRowLocked(p))
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].Peer < rows[j].Peer })
		emit(w, incomingPolicyView{Revision: d.incomingPolicyRevisionLocked(), DefaultRequireApproval: d.data.Config.Receiving.RequireApproval, Peers: rows})
	case http.MethodPost:
		var q struct {
			Peer         string `json:"peer"`
			Fingerprint  string `json:"fingerprint"`
			Revision     string `json:"revision"`
			ExpectedMode string `json:"expected_mode"`
			Mode         string `json:"mode"`
		}
		if !decode(w, r, &q) {
			return
		}
		if validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Fingerprint) || !validReceivingFingerprint(q.Revision) || !validIncomingMode(q.ExpectedMode) || !validIncomingMode(q.Mode) {
			http.Error(w, "invalid incoming peer policy", 400)
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		p, ok := d.data.Peers[q.Peer]
		if !ok || p.Fingerprint != q.Fingerprint || d.incomingPolicyRevision == "" || q.Revision != d.incomingPolicyRevision || d.incomingModeLocked(q.Peer, q.Fingerprint) != q.ExpectedMode {
			http.Error(w, "incoming peer or policy changed; reload and review", 409)
			return
		}
		old, existed := d.data.Config.IncomingPeerPolicies[q.Peer]
		if q.Mode == "inherit" {
			delete(d.data.Config.IncomingPeerPolicies, q.Peer)
		} else {
			if !existed && len(d.data.Config.IncomingPeerPolicies) >= incomingPeerPolicyLimit {
				http.Error(w, "too many incoming peer policies", 507)
				return
			}
			if d.data.Config.IncomingPeerPolicies == nil {
				d.data.Config.IncomingPeerPolicies = map[string]IncomingPeerPolicy{}
			}
			d.data.Config.IncomingPeerPolicies[q.Peer] = IncomingPeerPolicy{Fingerprint: q.Fingerprint, Mode: q.Mode}
		}
		droppedPictures := d.clearUnownedRemotePicturesLocked()
		if e := d.save(); e != nil {
			if existed {
				d.data.Config.IncomingPeerPolicies[q.Peer] = old
			} else {
				delete(d.data.Config.IncomingPeerPolicies, q.Peer)
			}
			for name, prev := range droppedPictures {
				d.data.Peers[name] = prev
			}
			http.Error(w, "could not save incoming peer policy", 507)
			return
		}
		d.finishDroppedRemotePictures(droppedPictures)
		d.invalidateIncomingApprovalsLocked()
		emit(w, struct {
			Revision string `json:"revision"`
			incomingPeerPolicyRow
		}{d.incomingPolicyRevisionLocked(), d.incomingPolicyRowLocked(p)})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", 405)
	}
}
