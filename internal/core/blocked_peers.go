package core

import (
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"
)

// BlockedPeer is a local tombstone, never a trusted peer or discovery record.
// A new revision is generated whenever the identity is blocked again.
type BlockedPeer struct {
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	Revision    string    `json:"revision"`
	BlockedAt   time.Time `json:"blocked_at"`
}

const maxBlockedPeers = 1024

func validateBlockedPeers(data db) error {
	if len(data.BlockedPeers) > maxBlockedPeers {
		return errors.New("too many blocked identities")
	}
	for pin, b := range data.BlockedPeers {
		if !validSyncDigest(pin) || strings.ToLower(pin) != pin || b.Fingerprint != pin || !validSyncDigest(b.Revision) || strings.ToLower(b.Revision) != b.Revision || b.Name == "" || len(b.Name) > 100 || b.BlockedAt.IsZero() {
			return errors.New("invalid blocked identity record")
		}
	}
	for _, p := range data.Peers {
		if _, blocked := data.BlockedPeers[p.Fingerprint]; blocked {
			return errors.New("blocked identity also trusted")
		}
	}
	return nil
}

// blockPeerLocked participates in the same SQLite commit as revocation. Keep
// old queue/watch rows so a failed commit restores their exact state.
type blockPausedState struct {
	jobs    map[int]Job
	watches map[string]SyncWatch
}

func (d *daemon) blockPeerLocked(p Peer) (BlockedPeer, blockPausedState) {
	if d.data.BlockedPeers == nil {
		d.data.BlockedPeers = map[string]BlockedPeer{}
	}
	b := BlockedPeer{Name: p.Name, Fingerprint: p.Fingerprint, Revision: random(), BlockedAt: time.Now().UTC()}
	d.data.BlockedPeers[b.Fingerprint] = b
	old := blockPausedState{jobs: map[int]Job{}, watches: map[string]SyncWatch{}}
	for i, j := range d.data.Queue {
		if j.TargetFingerprint != p.Fingerprint || (j.Status != "sending" && j.Status != "queued") {
			continue
		}
		old.jobs[i] = j
		j.Status = "paused"
		j.networkRetryEligible = false
		j.Error = "identity blocked; review before resuming"
		d.data.Queue[i] = j
	}
	for id, w := range d.data.Watches {
		if w.Fingerprint != p.Fingerprint || w.Paused {
			continue
		}
		old.watches[id] = w
		w.Paused = true
		w.LastError = "identity blocked; review before resuming"
		d.data.Watches[id] = w
	}
	return b, old
}

func (d *daemon) rollbackBlockLocked(b BlockedPeer, old blockPausedState) {
	delete(d.data.BlockedPeers, b.Fingerprint)
	for i, j := range old.jobs {
		d.data.Queue[i] = j
	}
	for id, w := range old.watches {
		d.data.Watches[id] = w
	}
}

func (d *daemon) controlBlockedPeers(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		d.mu.Lock()
		rows := make([]BlockedPeer, 0, len(d.data.BlockedPeers))
		for _, b := range d.data.BlockedPeers {
			rows = append(rows, b)
		}
		d.mu.Unlock()
		sort.Slice(rows, func(i, j int) bool { return rows[i].Fingerprint < rows[j].Fingerprint })
		emit(w, rows)
		return
	}
	var q struct {
		Fingerprint string `json:"fingerprint"`
		Revision    string `json:"revision"`
	}
	if !decode(w, r, &q) {
		return
	}
	if !validSyncDigest(q.Fingerprint) || strings.ToLower(q.Fingerprint) != q.Fingerprint || !validSyncDigest(q.Revision) || strings.ToLower(q.Revision) != q.Revision {
		http.Error(w, "invalid blocked identity review", 400)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.data.BlockedPeers[q.Fingerprint]
	if !ok || b.Revision != q.Revision {
		http.Error(w, "blocked identity changed; reload before unblocking", 409)
		return
	}
	delete(d.data.BlockedPeers, q.Fingerprint)
	if err := d.save(); err != nil {
		d.data.BlockedPeers[q.Fingerprint] = b
		http.Error(w, "could not persist unblock", 500)
		return
	}
	// Do not create a peer, revive grants, or resume work. Pairing and
	// resumption remain separate local decisions.
	emit(w, struct {
		Fingerprint string `json:"fingerprint"`
		Revision    string `json:"revision"`
		Unblocked   bool   `json:"unblocked"`
	}{b.Fingerprint, b.Revision, true})
}
