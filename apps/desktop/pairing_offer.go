package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type PairingOfferView struct {
	ID        string    `json:"id"`
	Code      string    `json:"code"`
	OfferCard string    `json:"offer_card"`
	QRPNG     string    `json:"qr_png"`
	ExpiresAt time.Time `json:"expires_at"`
}

var pairingOfferCode = regexp.MustCompile("^[23456789ABCDEFGHJKLMNPQRSTUVWXYZ]{5}-[23456789ABCDEFGHJKLMNPQRSTUVWXYZ]{5}$")

func (a *App) StartPairingOffer() (PairingOfferView, error) {
	var offer PairingOfferView
	if err := a.request(context.Background(), http.MethodPost, "pair/offers", map[string]int{"ttl_seconds": 180}, &offer); err != nil {
		return PairingOfferView{}, err
	}
	if len(offer.ID) < 1 || len(offer.ID) > 128 || !pairingOfferCode.MatchString(offer.Code) ||
		len(offer.OfferCard) > 1024 || !strings.HasPrefix(offer.OfferCard, "deviceshare://pair?") ||
		len(offer.QRPNG) > 32768 || !offer.ExpiresAt.After(time.Now()) {
		return PairingOfferView{}, errors.New("invalid or expired local pairing offer")
	}
	png, err := base64.StdEncoding.DecodeString(offer.QRPNG)
	if err != nil || len(png) < 8 || string(png[:8]) != "\x89PNG\r\n\x1a\n" {
		return PairingOfferView{}, errors.New("invalid local pairing QR image")
	}
	return offer, nil
}

func (a *App) CancelPairingOffer(id string) error {
	if len(id) < 1 || len(id) > 128 {
		return errors.New("invalid pairing offer ID")
	}
	return a.call(context.Background(), http.MethodPost, "pair/offers/cancel", map[string]string{"id": id}, nil,
		requestOptions{accept: map[int]bool{http.StatusNotFound: true}})
}
