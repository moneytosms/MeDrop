package core

import (
	"net/http"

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
	if err != nil {
		http.Error(w, "Invalid or unsupported pairing card.", http.StatusBadRequest)
		return
	}
	emit(w, card)
}
