package core

import (
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const incomingNoticeLimit = 64
const incomingNoticePeerLimit = 8
const incomingNoticeTTL = 20 * time.Minute
const incomingApprovalTTL = time.Hour

// Notice describes one exact authenticated native transfer item. No body
// or peer-controlled executable action is recorded. The configured local
// receiving directory is visible only on the authenticated control API.
// Approvals are process-local, expire, and are never restored after restart.
type incomingNotice struct {
	ID                  string `json:"id"`
	Peer                string `json:"peer"`
	Fingerprint         string `json:"fingerprint"`
	TransferKey         string `json:"transfer_key"`
	Name                string `json:"name"`
	Relative            string `json:"relative,omitempty"`
	Kind                string `json:"kind"`
	Digest              string `json:"sha256"`
	Size                int64  `json:"size"`
	Mtime               string `json:"mtime,omitempty"`
	Mode                string `json:"mode,omitempty"`
	ConflictPolicy      string `json:"conflict_policy"`
	ReceivingDirectory  string `json:"receiving_directory,omitempty"`
	PreserveTimes       bool   `json:"preserve_times"`
	PreservePermissions bool   `json:"preserve_permissions"`
	// Files and Bytes describe the whole transfer this item belongs to.
	// Zero when an older sender does not say.
	Files   int       `json:"files,omitempty"`
	Bytes   int64     `json:"bytes,omitempty"`
	State   string    `json:"state"`
	Expires time.Time `json:"expires"`
}

func (n incomingNotice) equalManifest(o incomingNotice) bool {
	n.ID, o.ID = "", ""
	n.State, o.State = "", ""
	n.Expires, o.Expires = time.Time{}, time.Time{}
	return n == o
}

// job is the transfer an item belongs to, without its file index.
func (n incomingNotice) job() string {
	if i := strings.LastIndexByte(n.TransferKey, '-'); i >= 0 {
		return n.TransferKey[:i]
	}
	return n.TransferKey
}

// incomingGrant is one accepted transfer. It admits only the number of files
// and bytes the person was shown, and expires like any other approval.
type incomingGrant struct {
	files    int
	bytes    int64
	admitted map[string]int64
	used     int64 // the bytes of all admitted
	expires  time.Time
}

func (g *incomingGrant) admit(n incomingNotice, now time.Time) bool {
	if !now.Before(g.expires) || n.Files != g.files || n.Bytes != g.bytes {
		return false
	}
	before, seen := g.admitted[n.TransferKey]
	used := g.used - before + n.Size
	if used > g.bytes || !seen && len(g.admitted) >= g.files {
		return false
	}
	g.admitted[n.TransferKey], g.used = n.Size, used
	g.expires = now.Add(incomingApprovalTTL)
	return true
}

// All incoming approval state is protected by d.mu.
func (d *daemon) invalidateIncomingApprovalsLocked() {
	d.incomingApprovalGeneration++
	d.incomingPolicyRevision = ""
	d.incomingApprovals = nil
	d.incomingGrants = nil
}

func (d *daemon) sweepIncomingApprovalsLocked(now time.Time) {
	for k, n := range d.incomingApprovals {
		if d.guestOwnsNoticeLocked(k, now) {
			continue
		}
		p, ok := d.data.Peers[n.Peer]
		if !now.Before(n.Expires) || !ok || p.Fingerprint != n.Fingerprint || !p.allows(n.Kind) {
			delete(d.incomingApprovals, k)
		}
	}
	for k, g := range d.incomingGrants {
		if !now.Before(g.expires) {
			delete(d.incomingGrants, k)
		}
	}
}

type incomingGate struct {
	generation uint64
	approvedID string
	job        string
	attempt    string
}

func (d *daemon) incomingGateLocked(w http.ResponseWriter, r *http.Request, n incomingNotice, settings receiveSettings) (incomingGate, bool) {
	g := incomingGate{generation: d.incomingApprovalGeneration}
	p, ok := d.data.Peers[n.Peer]
	if !ok || p.Fingerprint != n.Fingerprint || !p.allows(n.Kind) {
		http.Error(w, "revoked", http.StatusForbidden)
		return g, false
	}
	if settings != d.receiveSettingsLocked(n.Peer, n.Fingerprint) {
		http.Error(w, "receiving settings changed", http.StatusConflict)
		return g, false
	}
	if !settings.requireApproval {
		return g, true
	}
	if !utf8.ValidString(n.Name) || !utf8.ValidString(n.Relative) || validConfigPeerName(n.Peer) != nil {
		http.Error(w, "invalid incoming metadata", http.StatusBadRequest)
		return g, false
	}
	now := time.Now()
	d.sweepIncomingApprovalsLocked(now)
	existing, ok := d.incomingApprovals[n.TransferKey]
	if !ok {
		if grant := d.incomingGrants[n.job()]; grant != nil && grant.admit(n, now) {
			n.ID, n.State, n.Expires = random(), "approved", grant.expires
			if d.incomingApprovals == nil {
				d.incomingApprovals = make(map[string]incomingNotice)
			}
			d.incomingApprovals[n.TransferKey] = n
			g.approvedID = n.ID
			return g, true
		}
		// One question per transfer, whichever of its files asks first.
		for _, v := range d.incomingApprovals {
			if v.job() == n.job() && v.Files > 1 && v.State != "approved" {
				refuseIncoming(w, v.State)
				return g, false
			}
		}
		// Only the authenticated metadata-only probe may create an incoming request.
		if r.Method != http.MethodHead {
			http.Error(w, "incoming approval required", http.StatusTooEarly)
			return g, false
		}
		count := 0
		for _, v := range d.incomingApprovals {
			if v.Fingerprint == n.Fingerprint {
				count++
			}
		}
		if len(d.incomingApprovals) >= incomingNoticeLimit || count >= incomingNoticePeerLimit {
			http.Error(w, "incoming approval capacity reached", http.StatusTooManyRequests)
			return g, false
		}
		n.ID = random()
		n.State = "pending"
		n.Expires = now.Add(incomingNoticeTTL)
		if d.incomingApprovals == nil {
			d.incomingApprovals = make(map[string]incomingNotice)
		}
		d.incomingApprovals[n.TransferKey] = n
		http.Error(w, "incoming approval required", http.StatusTooEarly)
		return g, false
	}
	if !n.equalManifest(existing) {
		http.Error(w, "incoming metadata changed", http.StatusConflict)
		return g, false
	}
	if existing.State == "approved" {
		g.approvedID = existing.ID
		return g, true
	}
	refuseIncoming(w, existing.State)
	return g, false
}

func refuseIncoming(w http.ResponseWriter, state string) {
	if state == "declined" {
		w.Header().Set("X-Receive-Result", "declined")
		http.Error(w, "incoming approval declined", http.StatusForbidden)
		return
	}
	http.Error(w, "incoming approval required", http.StatusTooEarly)
}

// Check the exact authorization before any final publication. Configuration
// changes and revocation invalidate both a pending request and an active lease.
func (d *daemon) incomingGateStillValidLocked(g incomingGate, n incomingNotice) bool {
	if g.approvedID == "" {
		return !d.requiresIncomingApprovalLocked(n.Peer, n.Fingerprint)
	}
	if g.generation != d.incomingApprovalGeneration {
		return false
	}
	current, ok := d.incomingApprovals[n.TransferKey]
	return ok && time.Now().Before(current.Expires) && current.ID == g.approvedID && current.State == "approved" && current.equalManifest(n)
}

func (d *daemon) finishIncomingLocked(g incomingGate, n incomingNotice) {
	if g.approvedID != "" {
		if current, ok := d.incomingApprovals[n.TransferKey]; ok && current.ID == g.approvedID {
			delete(d.incomingApprovals, n.TransferKey)
		}
	}
}

func (d *daemon) controlIncoming(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/incoming":
		d.mu.Lock()
		d.sweepIncomingApprovalsLocked(time.Now())
		rows := make([]incomingNotice, 0, len(d.incomingApprovals))
		for _, v := range d.incomingApprovals {
			rows = append(rows, v)
		}
		d.mu.Unlock()
		rows = append(rows, d.localSendIncoming()...)
		sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
		emit(w, rows)
	case "POST /v1/incoming/decision":
		var request struct {
			ID     string `json:"id"`
			Action string `json:"action"`
		}
		if !decode(w, r, &request) {
			return
		}
		if !validReceivingFingerprint(request.ID) || (request.Action != "approve" && request.Action != "decline") {
			http.Error(w, "invalid incoming decision", 400)
			return
		}
		if d.decideLocalSendIncoming(w, request.ID, request.Action) {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.sweepIncomingApprovalsLocked(time.Now())
		if d.guestDecideLocked(w, request.ID, request.Action) {
			return
		}
		for key, n := range d.incomingApprovals {
			if n.ID != request.ID || !d.requiresIncomingApprovalLocked(n.Peer, n.Fingerprint) {
				continue
			}
			if request.Action == "approve" {
				if n.State != "pending" {
					break
				}
				n.State = "approved"
				n.Expires = time.Now().Add(incomingApprovalTTL)
				if n.Files > 1 {
					if d.incomingGrants == nil {
						d.incomingGrants = make(map[string]*incomingGrant)
					}
					d.incomingGrants[n.job()] = &incomingGrant{files: n.Files, bytes: n.Bytes, admitted: map[string]int64{n.TransferKey: n.Size}, used: n.Size, expires: n.Expires}
				}
			} else {
				delete(d.incomingGrants, n.job())
				if n.State != "pending" && n.State != "approved" {
					break
				}
				n.State = "declined"
				n.Expires = time.Now().Add(incomingNoticeTTL)
			}
			d.incomingApprovals[key] = n
			emit(w, struct {
				ID    string `json:"id"`
				State string `json:"state"`
			}{n.ID, n.State})
			return
		}
		http.Error(w, "incoming notice stale or already decided", 409)
	default:
		http.NotFound(w, r)
	}
}

func sameIncomingPermissions(a, b *Permissions) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Check before and after each bounded body read without holding the daemon
// mutex during network I/O. An in-flight read can return bytes after
// revocation, but those bytes are not handed to the staging writer.
type approvedIncomingReader struct {
	io.Reader
	d      *daemon
	gate   incomingGate
	notice incomingNotice
}

func (r approvedIncomingReader) allowed() bool {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	if r.d.isTransferCancelledLocked(r.notice.Fingerprint, r.gate.job, r.gate.attempt) {
		return false
	}
	p, ok := r.d.data.Peers[r.notice.Peer]
	return ok && p.Fingerprint == r.notice.Fingerprint && p.allows(r.notice.Kind) && r.d.incomingGateStillValidLocked(r.gate, r.notice)
}

// Read fills p, so that the approval is checked once for each block the
// staging writer gets, not for every network read.
func (r approvedIncomingReader) Read(p []byte) (int, error) {
	if !r.allowed() {
		return 0, errors.New("incoming approval invalidated")
	}
	var n int
	var e error
	for n < len(p) && e == nil {
		var got int
		got, e = r.Reader.Read(p[n:])
		n += got
	}
	if !r.allowed() {
		return 0, errors.New("incoming approval invalidated")
	}
	return n, e
}
