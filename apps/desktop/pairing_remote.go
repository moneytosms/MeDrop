package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var desktopRemotePairID = regexp.MustCompile(`^[A-Z2-7]{16,80}$`)
var desktopRemotePairPin = regexp.MustCompile(`^[0-9a-f]{64}$`)

type PrivatePairingOffer struct {
	ID      string    `json:"id"`
	Card    string    `json:"offer_card"`
	Code    string    `json:"code"`
	QRPNG   string    `json:"qr_png,omitempty"`
	Expires time.Time `json:"expires_at"`
}
type PrivatePairingStatus struct {
	Status  string           `json:"status"`
	Peer    *PairCardPreview `json:"peer,omitempty"`
	Expires time.Time        `json:"expires_at,omitempty"`
}

// These methods only exchange pending identities. They do not commit trust.
func (a *App) StartPrivatePairing(allow bool) (PrivatePairingOffer, error) {
	var v PrivatePairingOffer
	if !allow {
		return v, errors.New("confirm before opening a temporary private pairing listener")
	}
	if a.request(context.Background(), http.MethodPost, "pair/remote/start", map[string]any{"allow_private_listener": true, "ttl_seconds": 180, "show_qr": true}, &v) != nil {
		return PrivatePairingOffer{}, errors.New("could not start private pairing; check the private bind or cancel the previous offer")
	}
	if !desktopRemotePairID.MatchString(v.ID) || !pairingOfferCode.MatchString(v.Code) || !privatePairingCardInput(v.Card) || !v.Expires.After(time.Now()) || !validPrivateQR(v.QRPNG) {
		if desktopRemotePairID.MatchString(v.ID) {
			_ = a.CancelPrivatePairing(v.ID)
		}
		return PrivatePairingOffer{}, errors.New("invalid or expired private pairing offer")
	}
	return v, nil
}
func validPrivateQR(encoded string) bool {
	if encoded == "" {
		return true
	} // Text fallback.
	if len(encoded) > 32768 {
		return false
	}
	png, err := base64.StdEncoding.DecodeString(encoded)
	return err == nil && len(png) >= 8 && string(png[:8]) == "\x89PNG\r\n\x1a\n"
}
func privatePairingCardInput(raw string) bool {
	return len(raw) <= 1024 && strings.HasPrefix(raw, "deviceshare://pair?")
}
func (a *App) RedeemPrivatePairing(raw string, allow bool) (PrivatePairingStatus, error) {
	raw = strings.TrimSpace(raw)
	if !allow || !privatePairingCardInput(raw) {
		return PrivatePairingStatus{}, errors.New("choose a private pairing card and confirm before connecting")
	}
	v, err := a.privatePairingStatus("redeem", map[string]any{"allow_private_connection": true, "offer_card": raw})
	if err != nil || v.Status != "verify_fingerprints_on_both_devices" {
		return PrivatePairingStatus{}, errors.New("private pairing claim unavailable")
	}
	return v, nil
}
func (a *App) PrivatePairingStatus(id string) (PrivatePairingStatus, error) {
	if !desktopRemotePairID.MatchString(id) {
		return PrivatePairingStatus{}, errors.New("invalid private pairing offer ID")
	}
	return a.privatePairingStatus("status", map[string]string{"id": id})
}
func (a *App) privatePairingStatus(action string, payload any) (PrivatePairingStatus, error) {
	var v PrivatePairingStatus
	unavailable := errors.New("private pairing offer unavailable")
	if a.request(context.Background(), http.MethodPost, "pair/remote/"+action, payload, &v) != nil {
		return PrivatePairingStatus{}, unavailable
	}
	switch v.Status {
	case "waiting", "unavailable":
		if v.Peer != nil || !v.Expires.After(time.Now()) {
			return PrivatePairingStatus{}, unavailable
		}
	case "verify_fingerprints_on_both_devices":
		if v.Peer == nil || !desktopRemotePairPin.MatchString(v.Peer.Fingerprint) || v.Peer.Name == "" || len(v.Peer.Name) > 100 ||
			(action == "status" && !v.Expires.After(time.Now())) {
			return PrivatePairingStatus{}, unavailable
		}
		if host, port, err := net.SplitHostPort(v.Peer.Address); err != nil || host == "" || port == "" {
			return PrivatePairingStatus{}, unavailable
		}
	default:
		return PrivatePairingStatus{}, unavailable
	}
	return v, nil
}
func (a *App) CancelPrivatePairing(id string) error {
	if !desktopRemotePairID.MatchString(id) {
		return errors.New("invalid private pairing offer ID")
	}
	if a.call(context.Background(), http.MethodPost, "pair/remote/cancel", map[string]string{"id": id}, nil, requestOptions{accept: map[int]bool{http.StatusNotFound: true}}) != nil {
		return errors.New("could not cancel the private pairing offer")
	}
	return nil
}
