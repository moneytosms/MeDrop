package core

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const clipboardFileRequestsPath = "/v1/clipboard/file-requests"
const clipboardFileRequestApprovePath = clipboardFileRequestsPath + "/approve"
const peerClipboardFileRequestPath = "/peer/v1/clipboard/file-request"
const clipboardFileRequestHint = "X-DeviceShare-Clipboard-File-Request"

type clipboardFileRequestTicket struct {
	Token   string    `json:"token"`
	Expires time.Time `json:"expires"`
}

type clipboardFileRequestNotice struct {
	ID      string           `json:"id"`
	Peer    string           `json:"peer"`
	FileRef clipboardFileRef `json:"file_ref"`
	Expires time.Time        `json:"expires"`
}

type clipboardFileRequest struct {
	ticket    clipboardFileRequestTicket
	notice    clipboardFileRequestNotice
	pin       string
	requested bool
}

func validClipboardRequestID(s string) bool {
	return len(s) >= 26 && len(s) <= 64 && !strings.ContainsFunc(s, func(ch rune) bool { return !(ch >= 'A' && ch <= 'Z' || ch >= '2' && ch <= '7') })
}

func peerRequestsFileTicket(r *http.Request) bool {
	v := r.Header.Values(clipboardFileRequestHint)
	return len(v) == 1 && v[0] == "1"
}

// Caller holds d.mu. A ticket never identifies or authorizes a source path.
func (d *daemon) clipboardFileRequestLocked(now time.Time) *clipboardFileRequest {
	q := d.clipboardFileRequest
	if q != nil {
		p, ok := d.data.Peers[q.notice.Peer]
		if !now.Before(q.ticket.Expires) || !ok || p.Fingerprint != q.pin || !p.allows("clipboard") {
			d.clipboardFileRequest = nil
			return nil
		}
	}
	return q
}

func (d *daemon) offerFileRequestTicketLocked(r *http.Request, o *clipboardOffer) *clipboardFileRequestTicket {
	if o.fileRef == nil || !peerRequestsFileTicket(r) || !d.data.Peers[o.peer].allows("clipboard") || d.clipboardFileRequestLocked(time.Now()) != nil {
		return nil
	}
	ticket := clipboardFileRequestTicket{Token: rand.Text(), Expires: o.expires}
	d.clipboardFileRequest = &clipboardFileRequest{ticket: ticket, notice: clipboardFileRequestNotice{ID: rand.Text(), Peer: o.peer, FileRef: *o.fileRef, Expires: o.expires}, pin: o.pin}
	return &ticket
}

func (d *daemon) receiveClipboardFileRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.NotFound(w, r)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if !decodeClipboardRequestLimit(w, r, &body, 512) {
		return
	}
	if !validClipboardRequestID(body.Token) {
		http.NotFound(w, r)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	d.mu.Lock()
	q := d.clipboardFileRequestLocked(time.Now())
	if q == nil || q.pin != pin || subtle.ConstantTimeCompare([]byte(q.ticket.Token), []byte(body.Token)) != 1 {
		d.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	q.requested = true // Idempotent; a retry never creates another notice.
	d.mu.Unlock()
	emit(w, map[string]bool{"requested": true})
}

func (d *daemon) controlClipboardFileRequests(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		d.mu.Lock()
		q := d.clipboardFileRequestLocked(time.Now())
		items := []clipboardFileRequestNotice{}
		if q != nil && q.requested {
			items = append(items, q.notice)
		}
		d.mu.Unlock()
		emit(w, items)
	case http.MethodDelete:
		var body struct {
			ID string `json:"id"`
		}
		if !decodeClipboardRequestLimit(w, r, &body, 512) {
			return
		}
		d.mu.Lock()
		q := d.clipboardFileRequestLocked(time.Now())
		dismissed := q != nil && q.requested && q.notice.ID == body.ID
		if dismissed {
			d.clipboardFileRequest = nil
		}
		d.mu.Unlock()
		emit(w, map[string]bool{"dismissed": dismissed})
	case http.MethodPost:
		d.sendClipboardFileRequest(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (d *daemon) sendClipboardFileRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Peer  string `json:"peer"`
		Pin   string `json:"target_fingerprint"`
		Token string `json:"token"`
	}
	if !decodeClipboardRequestLimit(w, r, &body, 1024) {
		return
	}
	if !validClipboardRequestID(body.Token) {
		http.Error(w, "invalid file request ticket", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	p, ok := d.data.Peers[body.Peer]
	d.mu.Unlock()
	if !ok || !p.allows("clipboard") || body.Pin != p.Fingerprint {
		http.Error(w, "choose an eligible paired peer and its current fingerprint", http.StatusConflict)
		return
	}
	raw, _ := json.Marshal(map[string]string{"token": body.Token})
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, peerURL(p.Address, peerClipboardFileRequestPath), bytes.NewReader(raw))
	if err != nil {
		http.Error(w, "file request peer unavailable", http.StatusBadGateway)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	c, t := d.clipboardPeerClient(p.Fingerprint)
	defer t.CloseIdleConnections()
	res, err := c.Do(req)
	if err != nil {
		http.Error(w, "file request peer unavailable", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		http.Error(w, "file request no longer available", http.StatusNotFound)
		return
	}
	receipt, err := io.ReadAll(io.LimitReader(res.Body, 129))
	var acknowledged struct {
		Requested bool `json:"requested"`
	}
	if err != nil || len(receipt) > 128 || json.Unmarshal(receipt, &acknowledged) != nil || !acknowledged.Requested {
		http.Error(w, "invalid clipboard request acknowledgment", http.StatusBadGateway)
		return
	}
	// This only acknowledges a notice. Neither peer has read or sent a file.
	emit(w, map[string]bool{"requested": true})
}

// approveClipboardFileRequest accepts bytes from the authenticated local
// sender, never a path or destination from either endpoint. The unchanged
// native sender delivers a privately staged file only after this commit.
func (d *daemon) approveClipboardFileRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	values := r.URL.Query()
	ids := values["id"]
	if len(values) != 1 || len(ids) != 1 || !validClipboardRequestID(ids[0]) {
		http.Error(w, "choose one valid file request ID", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	request := d.clipboardFileRequestLocked(time.Now())
	if request == nil || !request.requested || request.notice.ID != ids[0] {
		d.mu.Unlock()
		http.Error(w, "file request is unavailable", http.StatusNotFound)
		return
	}
	peer, name := request.notice.Peer, request.notice.FileRef.Name
	approval := streamApproval{
		size: request.notice.FileRef.SizeBytes, pin: request.pin,
		stillApproved: func() bool {
			return r.Context().Err() == nil && d.clipboardFileRequestLocked(time.Now()) == request && request.requested
		},
		consume: func() { d.clipboardFileRequest = nil },
	}
	d.mu.Unlock()
	d.receiveStream(w, r, peer, name, &approval)
}
