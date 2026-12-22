package core

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

const clipboardLimit = clipboard.MaxTextBytes
const clipboardWireLimit = clipboardLimit*6 + 1024
const clipboardLease = 60 * time.Second

type clipboardOffer struct {
	autoGeneration uint64
	// deliverSource is set only by a one-use explicit prepare-deliver ticket.
	deliverSource       bool
	id, peer, pin, text string
	pendingGeneration   string
	meta                clipboard.Metadata
	png                 []byte
	fileRef             *clipboardFileRef
	width, height       int
	expires             time.Time
	timer               *time.Timer
}

type clipboardReply struct {
	Text        string                      `json:"text,omitempty"`
	FileRef     *clipboardFileRef           `json:"file_ref,omitempty"`
	FileRequest *clipboardFileRequestTicket `json:"file_request,omitempty"`
	PNG         []byte                      `json:"png,omitempty"`
	Width       int                         `json:"width,omitempty"`
	Height      int                         `json:"height,omitempty"`
	clipboard.Metadata
}

// Caller holds d.mu. The offer is never persisted or read from the OS.
func (d *daemon) clearClipboardOffer() {
	if d.clipboardOffer != nil {
		if d.clipboardOffer.timer != nil {
			d.clipboardOffer.timer.Stop()
		}
		d.clipboardOffer = nil
	}
}

// Validate the raw JSON before decoding because encoding/json replaces
// malformed UTF-8 by default. Both byte bounds and unknown-field handling
// remain independent of the advertised format.
func decodeClipboardRequest(w http.ResponseWriter, r *http.Request, q any) bool {
	return decodeClipboardRequestLimit(w, r, q, clipboardWireLimit)
}

func decodeClipboardRequestLimit(w http.ResponseWriter, r *http.Request, q any, limit int) bool {
	r.Body = http.MaxBytesReader(w, r.Body, int64(limit))
	body, err := io.ReadAll(r.Body)
	if err == nil && utf8.Valid(body) && json.Valid(body) {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		if decoder.Decode(q) == nil {
			return true
		}
	}
	http.Error(w, "invalid clipboard payload", http.StatusBadRequest)
	return false
}

func (d *daemon) clipboardPeerClient(pin string) (*http.Client, *http.Transport) {
	t := &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert},
			InsecureSkipVerify: true, // Exact certificate pin is verified in the TLS handshake below.
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				if err := validCert(raw); err != nil {
					return err
				}
				if fingerprint(raw[0]) != pin {
					return errors.New("paired certificate mismatch")
				}
				return nil
			}},
		DialContext:         (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		DisableKeepAlives:   true,
	}
	c := &http.Client{Transport: t, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c, t
}

func (d *daemon) controlClipboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/v1/clipboard/cancel" {
		d.cancelClipboardOffer(w, r)
		return
	}
	if r.URL.Path == "/v1/clipboard/offer-png" {
		d.controlClipboardPNGOffer(w, r)
		return
	}
	if r.URL.Path == "/v1/clipboard/offer-file-ref" {
		d.controlClipboardFileRefOffer(w, r)
		return
	}
	var q struct {
		RequestableFileRef bool   `json:"requestable_file_ref,omitempty"`
		AcceptFileRef      bool   `json:"accept_file_ref,omitempty"`
		AcceptPNG          bool   `json:"accept_png,omitempty"`
		Peer               string `json:"peer"`
		TargetFingerprint  string `json:"target_fingerprint,omitempty"`
		Text               string `json:"text,omitempty"`
		Format             string `json:"format,omitempty"`
	}
	if !decodeClipboardRequest(w, r, &q) {
		return
	}
	if q.RequestableFileRef && !q.AcceptFileRef {
		http.Error(w, "file request negotiation requires explicit file reference acceptance", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	p, ok := d.data.Peers[q.Peer]
	if !ok || q.TargetFingerprint != "" && !strings.EqualFold(q.TargetFingerprint, p.Fingerprint) {
		d.mu.Unlock()
		http.Error(w, "peer not paired or identity changed", http.StatusConflict)
		return
	}
	if r.Context().Err() != nil {
		d.mu.Unlock()
		return
	}
	if r.URL.Path == "/v1/clipboard/offer" {
		if q.AcceptPNG || q.AcceptFileRef {
			d.mu.Unlock()
			http.Error(w, "format capabilities are only available when pulling", http.StatusBadRequest)
			return
		}
		meta, err := clipboard.Describe(q.Format, q.Text)
		if err != nil {
			d.mu.Unlock()
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		o := &clipboardOffer{id: rand.Text(), peer: p.Name, pin: p.Fingerprint, text: q.Text, meta: meta, expires: time.Now().Add(clipboardLease)}
		d.armClipboardOfferLocked(o)
		d.mu.Unlock()
		emit(w, struct {
			OfferID string    `json:"offer_id"`
			Expires time.Time `json:"expires"`
			clipboard.Metadata
		}{o.id, o.expires, meta})
		return
	}
	if q.Text != "" || q.Format != "" {
		d.mu.Unlock()
		http.Error(w, "pull does not accept clipboard payloads", http.StatusBadRequest)
		return
	}
	if !p.allows("clipboard") {
		d.mu.Unlock()
		http.Error(w, "incoming clipboard not permitted", http.StatusForbidden)
		return
	}
	capBytes := clipboardPNGCap(d.data.Config.Clipboard)
	d.mu.Unlock()
	wireLimit := clipboardWireLimit
	if q.AcceptPNG {
		wireLimit = max(wireLimit, pngWireLimit(capBytes))
	}

	c, t := d.clipboardPeerClient(p.Fingerprint)
	defer t.CloseIdleConnections()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, peerURL(p.Address, "/peer/v1/clipboard/pull"), nil)
	if err != nil {
		http.Error(w, "invalid peer endpoint", http.StatusBadGateway)
		return
	}
	if q.AcceptPNG {
		req.Header.Set(clipboardPNGHint, strconv.Itoa(capBytes))
	}
	if q.AcceptFileRef {
		req.Header.Set(clipboardFileRefHint, strconv.Itoa(min(capBytes, clipboardFileRefWireLimit)))
	}
	if q.RequestableFileRef {
		req.Header.Set(clipboardFileRequestHint, "1")
	}
	res, err := c.Do(req)
	if err != nil {
		http.Error(w, "clipboard peer unavailable", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		http.Error(w, "no available clipboard offer for this device", http.StatusNotFound)
		return
	}
	reply := clipboardReply{}
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(wireLimit)+1))
	if err != nil || len(body) > wireLimit || !utf8.Valid(body) || json.Unmarshal(body, &reply) != nil {
		http.Error(w, "invalid clipboard peer reply", http.StatusBadGateway)
		return
	}
	valid := validPulledClipboard(reply, q.AcceptPNG, capBytes)
	if reply.Format == clipboardFileRefFormat {
		valid = validPulledFileRef(reply, q.AcceptFileRef, capBytes)
	}
	if reply.FileRequest != nil && (!q.RequestableFileRef || reply.FileRef == nil || !validClipboardRequestID(reply.FileRequest.Token) || !time.Now().Before(reply.FileRequest.Expires) || reply.FileRequest.Expires.After(time.Now().Add(clipboardLease))) {
		valid = false
	}
	if !valid {
		http.Error(w, "invalid clipboard peer reply", http.StatusBadGateway)
		return
	}
	d.mu.Lock()
	current, ok := d.data.Peers[q.Peer]
	currentCap := clipboardPNGCap(d.data.Config.Clipboard)
	if !ok || current.Fingerprint != p.Fingerprint || !current.allows("clipboard") {
		d.mu.Unlock()
		http.Error(w, "peer identity or incoming permission changed", http.StatusForbidden)
		return
	}
	if len(reply.PNG) > currentCap || reply.FileRef != nil && reply.Size > currentCap {
		d.mu.Unlock()
		http.Error(w, "clipboard payload exceeds receiving limit", http.StatusBadGateway)
		return
	}
	if reply.FileRef == nil && len(reply.PNG) == 0 {
		d.clipboardSourceGate.ObserveRemote(time.Now(), reply.Text)
	}
	historyErr := d.recordClipboardPullLocked(r.Context(), current.Name, reply)
	d.mu.Unlock()
	if historyErr != nil {
		w.Header().Set("X-DeviceShare-Clipboard-History", "unavailable")
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
	emit(w, reply)
}

// Cancellation only affects the exact local offer receipt, never its replacement.
// A pull that already consumed the offer cannot be undone.
func (d *daemon) cancelClipboardOffer(w http.ResponseWriter, r *http.Request) {
	var q struct {
		OfferID string `json:"offer_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256)
	if !decode(w, r, &q) {
		return
	}
	if len(q.OfferID) < 26 || len(q.OfferID) > 128 || strings.ContainsFunc(q.OfferID, func(ch rune) bool {
		return !(ch >= 'A' && ch <= 'Z' || ch >= '2' && ch <= '7')
	}) {
		http.Error(w, "provide an offer ID from clip offer", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	if r.Context().Err() != nil {
		d.mu.Unlock()
		return
	}
	cancelled := false
	if o := d.clipboardOffer; o != nil {
		if !time.Now().Before(o.expires) {
			d.clearClipboardOffer()
		} else if o.id == q.OfferID {
			d.clearClipboardOffer()
			cancelled = true
		}
	}
	d.mu.Unlock()
	emit(w, map[string]bool{"cancelled": cancelled})
}

func (d *daemon) receiveClipboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.ContentLength != 0 || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.NotFound(w, r)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	d.mu.Lock()
	o := d.clipboardOffer
	if o != nil && !time.Now().Before(o.expires) {
		d.clearClipboardOffer()
		o = nil
	}
	if o == nil || o.pin != pin || d.data.Peers[o.peer].Fingerprint != pin {
		d.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if o.autoGeneration != 0 && !d.clipboardAutoPolicyAllowsLocked(clipboard.AutoTarget{Name: o.peer, Fingerprint: o.pin}, o.autoGeneration, len(o.text)) {
		d.clearClipboardOffer()
		d.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if len(o.png) != 0 && (len(o.png) > requestedPNGCap(r) || len(o.png) > clipboardPNGCap(d.data.Config.Clipboard)) {
		d.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if o.fileRef != nil && (o.meta.Size > requestedClipboardFileRefCap(r) || o.meta.Size > clipboardPNGCap(d.data.Config.Clipboard)) {
		d.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	ticket := d.offerFileRequestTicketLocked(r, o)
	d.clearClipboardOffer()
	d.mu.Unlock()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
	// Consume before responding, avoiding replay even when delivery is interrupted.
	emit(w, clipboardReply{Text: o.text, FileRef: o.fileRef, FileRequest: ticket, PNG: o.png, Width: o.width, Height: o.height, Metadata: o.meta})
}
