package core

import (
	"crypto/rand"
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"deviceshare/internal/paircard"
)

const (
	pairingCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	pairingCreateDelay  = 5 * time.Second
	pairingMaxFailures  = 5
)

type pairingOffer struct {
	ID        string    `json:"id"`
	Code      string    `json:"code"`
	Card      string    `json:"card"`
	OfferCard string    `json:"offer_card"`
	QRPNG     []byte    `json:"qr_png"`
	ExpiresAt time.Time `json:"expires_at"`
}

// pairingOffers is separate from persistent device state. Only the local
// control handler owns it, and a successful claim never saves a peer.
type pairingOffers struct {
	mu         sync.Mutex
	offer      pairingOffer
	failures   int
	nextCreate time.Time
}

func (p *pairingOffers) active(now time.Time) bool {
	if p.offer.ID == "" || !now.Before(p.offer.ExpiresAt) {
		p.offer = pairingOffer{}
		return false
	}
	return true
}

func (p *pairingOffers) create(now time.Time, ttl time.Duration, identity paircard.Card) (pairingOffer, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active(now) {
		return pairingOffer{}, http.StatusConflict
	}
	if now.Before(p.nextCreate) {
		return pairingOffer{}, http.StatusTooManyRequests
	}
	card, err := paircard.Encode(identity)
	if err != nil {
		return pairingOffer{}, http.StatusBadRequest
	}

	expires := now.Add(ttl)
	payload := paircard.OfferCard{Identity: identity, Code: newPairingCode(), ExpiresAt: expires}
	qrCard, err := paircard.EncodeOffer(payload)
	if err != nil {
		return pairingOffer{}, http.StatusBadRequest
	}
	qr, err := paircard.OfferPNG(payload)
	if err != nil {
		return pairingOffer{}, http.StatusInternalServerError
	}
	p.offer = pairingOffer{ID: rand.Text(), Code: payload.Code, Card: card, ExpiresAt: expires}
	result := p.offer
	result.OfferCard, result.QRPNG = qrCard, qr
	p.failures = 0
	p.nextCreate = now.Add(pairingCreateDelay)
	return result, http.StatusCreated
}

func (p *pairingOffers) claim(now time.Time, code string) (string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.active(now) {
		return "", http.StatusNotFound
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(p.offer.Code)) != 1 {
		p.failures++
		if p.failures >= pairingMaxFailures {
			p.offer = pairingOffer{}
			p.nextCreate = now.Add(pairingCreateDelay)
			return "", http.StatusTooManyRequests
		}
		return "", http.StatusNotFound
	}
	card := p.offer.Card
	p.offer = pairingOffer{}
	return card, http.StatusOK
}

func (p *pairingOffers) cancel(now time.Time, id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.active(now) || p.offer.ID != id {
		return false
	}
	p.offer = pairingOffer{}
	return true
}

func (d *daemon) controlPairingOffers(w http.ResponseWriter, r *http.Request, self Peer) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 6*paircard.MaxCard+256)
	switch r.Method + " " + r.URL.Path {
	case "POST /v1/pair/offers":
		var request struct {
			TTL *int `json:"ttl_seconds"`
		}
		if !decode(w, r, &request) {
			return
		}
		ttl := 180
		if request.TTL != nil {
			ttl = *request.TTL
		}
		if ttl < 30 || ttl > 300 {
			http.Error(w, "Choose a pairing expiry between 30 and 300 seconds.", http.StatusBadRequest)
			return
		}
		identity := paircard.Card{Name: self.Name, Address: self.Address, Fingerprint: self.Fingerprint}
		offer, status := d.pairingOffers.create(time.Now(), time.Duration(ttl)*time.Second, identity)
		if status == http.StatusBadRequest || status == http.StatusInternalServerError {
			http.Error(w, "This device has no usable pairing offer card.", status)
			return
		}
		if status == http.StatusConflict {
			http.Error(w, "Cancel the current offer before starting another.", status)
			return
		}
		if status != http.StatusCreated {
			w.Header().Set("Retry-After", strconv.Itoa(int(pairingCreateDelay/time.Second)))
			http.Error(w, "Wait before starting another pairing offer.", status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		emit(w, offer)
	case "POST /v1/pair/claim":
		var request struct {
			Code string `json:"code"`
			Card string `json:"card"`
		}
		if !decode(w, r, &request) {
			return
		}
		peer, err := paircard.Parse(request.Card)
		if err != nil || peer.Fingerprint == self.Fingerprint {
			http.Error(w, "Choose a valid card from another device.", http.StatusBadRequest)
			return
		}
		card, status := d.pairingOffers.claim(time.Now(), strings.ToUpper(strings.TrimSpace(request.Code)))
		if status != http.StatusOK {
			http.Error(w, "Pairing code unavailable. Ask for a new offer if needed.", status)
			return
		}
		emit(w, struct {
			Status string        `json:"status"`
			Card   string        `json:"card"`
			Peer   paircard.Card `json:"peer"`
		}{"verify_fingerprints_on_both_devices", card, peer})
	case "POST /v1/pair/offers/cancel":
		var request struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &request) {
			return
		}
		if !d.pairingOffers.cancel(time.Now(), request.ID) {
			http.Error(w, "Pairing offer unavailable.", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func newPairingCode() string {
	var entropy [10]byte
	_, _ = rand.Read(entropy[:]) // crypto/rand.Read always fills the buffer or terminates.
	var code [11]byte
	code[5] = '-'
	for i, b := range entropy {
		slot := i
		if slot >= 5 {
			slot++
		}
		code[slot] = pairingCodeAlphabet[b&31]
	}
	return string(code[:])
}
