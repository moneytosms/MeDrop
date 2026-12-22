package core

import (
	"context"
	"crypto/rand"
	"net"
	"net/http"
	"sync"
	"time"

	"deviceshare/internal/paircard"
)

// Ephemeral control-only state. Nothing is added to the peer book.
type remotePairingControl struct {
	ctx       context.Context
	mu        sync.Mutex
	id        string
	lease     *remotePairLease
	stop      context.CancelFunc
	nextStart time.Time
}
type remotePairingOfferView struct {
	ID      string    `json:"id"`
	Card    string    `json:"offer_card"`
	Code    string    `json:"code"`
	QRPNG   []byte    `json:"qr_png,omitempty"`
	Expires time.Time `json:"expires_at"`
}
type remotePairingStatusView struct {
	Status  string         `json:"status"`
	Peer    *paircard.Card `json:"peer,omitempty"`
	Expires time.Time      `json:"expires_at,omitempty"`
}

func (p *remotePairingControl) clearLocked() {
	if p.stop != nil {
		p.stop()
	}
	if p.lease != nil {
		p.lease.close()
	}
	p.id, p.lease, p.stop = "", nil, nil
}
func (p *remotePairingControl) activeLocked(now time.Time) bool {
	if p.lease == nil {
		return false
	}
	if !now.Before(p.lease.deadline) {
		p.clearLocked()
		return false
	}
	return true
}
func pairingIdentity(self Peer) paircard.Card {
	return paircard.Card{Name: self.Name, Address: self.Address, Fingerprint: self.Fingerprint}
}
func (d *daemon) startRemotePairing(self Peer, ttl time.Duration, showQR bool) (remotePairingOfferView, int) {
	p := &d.remotePairing
	bind, err := remotePairBind(self.Address)
	if err != nil || p.ctx == nil || p.ctx.Err() != nil {
		return remotePairingOfferView{}, http.StatusBadRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if p.activeLocked(now) {
		return remotePairingOfferView{}, http.StatusConflict
	}
	if now.Before(p.nextStart) {
		return remotePairingOfferView{}, http.StatusTooManyRequests
	}
	p.nextStart = now.Add(pairingCreateDelay)
	raw, err := net.Listen("tcp", bind)
	if err != nil {
		return remotePairingOfferView{}, http.StatusServiceUnavailable
	}
	offer := paircard.RemoteOfferCard{Identity: pairingIdentity(self), ClaimAddress: raw.Addr().String(), Code: newPairingCode(), ExpiresAt: now.Add(ttl).Truncate(time.Second)}
	card, err := paircard.EncodeRemoteOffer(offer)
	if err != nil {
		_ = raw.Close()
		return remotePairingOfferView{}, http.StatusBadRequest
	}
	var qr []byte
	if showQR {
		qr, err = paircard.RemoteOfferPNG(offer)
		if err != nil {
			_ = raw.Close()
			return remotePairingOfferView{}, http.StatusServiceUnavailable
		}
	}
	lease, err := newRemotePairLease(d.cert, card, now)
	if err != nil {
		_ = raw.Close()
		return remotePairingOfferView{}, http.StatusServiceUnavailable
	}
	ctx, stop := context.WithCancel(p.ctx)
	if _, err = servePairingLease(ctx, raw, d.cert, lease); err != nil {
		stop()
		return remotePairingOfferView{}, http.StatusServiceUnavailable
	}
	id := rand.Text()
	p.id, p.lease, p.stop = id, lease, stop
	return remotePairingOfferView{ID: id, Card: card, Code: offer.Code, Expires: offer.ExpiresAt, QRPNG: qr}, http.StatusCreated
}

func (d *daemon) controlRemotePairing(w http.ResponseWriter, r *http.Request, self Peer) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, remotePairBodyLimit)
	switch r.URL.Path {
	case "/v1/pair/remote/start":
		var q struct {
			Allow  bool `json:"allow_private_listener"`
			TTL    *int `json:"ttl_seconds,omitempty"`
			ShowQR bool `json:"show_qr,omitempty"`
		}
		if !decode(w, r, &q) {
			return
		}
		ttl := 180
		if q.TTL != nil {
			ttl = *q.TTL
		}
		if !q.Allow || ttl < 30 || ttl > 300 {
			http.Error(w, "Explicit private listener approval and a 30–300 second expiry are required.", 400)
			return
		}
		offer, status := d.startRemotePairing(self, time.Duration(ttl)*time.Second, q.ShowQR)
		if status != http.StatusCreated {
			http.Error(w, "Could not start a private pairing offer. Check the private transfer bind or cancel the current offer.", status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		emit(w, offer)
	case "/v1/pair/remote/redeem":
		var q struct {
			Allow bool   `json:"allow_private_connection"`
			Card  string `json:"offer_card"`
		}
		if !decode(w, r, &q) {
			return
		}
		offer, err := paircard.ParseRemoteOffer(q.Card)
		ownBind, ownErr := remotePairBind(self.Address)
		remoteBind, remoteErr := remotePairBind(offer.Identity.Address)
		claimBind, claimErr := remotePairBind(offer.ClaimAddress)
		if !q.Allow || err != nil || ownErr != nil || ownBind == "" || remoteErr != nil || claimErr != nil || remoteBind != claimBind {
			http.Error(w, "Choose a valid private pairing offer and explicitly allow the connection.", 400)
			return
		}
		peer, err := redeemRemotePairVia(r.Context(), d.cert, q.Card, pairingIdentity(self), d.routePolicy.Dialer(remotePairTimeout))
		if err != nil {
			http.Error(w, "Private pairing claim unavailable.", http.StatusConflict)
			return
		}
		emit(w, remotePairingStatusView{Status: "verify_fingerprints_on_both_devices", Peer: &peer})
	case "/v1/pair/remote/status", "/v1/pair/remote/cancel":
		var q struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &q) {
			return
		}
		p := &d.remotePairing
		p.mu.Lock()
		defer p.mu.Unlock()
		now := time.Now()
		if !p.activeLocked(now) || q.ID != p.id {
			http.Error(w, "Private pairing offer unavailable.", 404)
			return
		}
		if r.URL.Path == "/v1/pair/remote/cancel" {
			p.clearLocked()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		view := remotePairingStatusView{Status: "waiting", Expires: p.lease.deadline}
		if peer, ok := p.lease.pendingIdentity(now); ok {
			view.Status, view.Peer = "verify_fingerprints_on_both_devices", &peer
		} else {
			p.lease.mu.Lock()
			if p.lease.code == "" {
				view.Status = "unavailable"
			}
			p.lease.mu.Unlock()
		}
		emit(w, view)
	default:
		http.NotFound(w, r)
	}
}
