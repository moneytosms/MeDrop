package core

import (
	"net/http"
	"time"

	"deviceshare/internal/paircard"
)

// The authenticated local control route only parses a card. It never contacts
// the nominated peer or changes trust.
func previewPairCard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 6*paircard.MaxCard+128)
	var request struct {
		Card string `json:"card"`
	}
	if !decode(w, r, &request) {
		return
	}
	card, err := paircard.Parse(request.Card)
	if err == nil {
		emit(w, card)
		return
	}
	offer, err := paircard.ParseOffer(request.Card)
	if err != nil {
		http.Error(w, "Invalid or unsupported pairing card.", http.StatusBadRequest)
		return
	}
	// Do not return or record the single-use code in a preview. The client
	// keeps the original card if the operator later elects to redeem it.
	emit(w, struct {
		paircard.Card
		Version   int       `json:"version"`
		ExpiresAt time.Time `json:"expires_at"`
	}{offer.Identity, 2, offer.ExpiresAt})
}
