package bindings

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"deviceshare/internal/paircard"
)

var privatePairID = regexp.MustCompile(`^[A-Z2-7]{16,80}$`)
var privatePairUnavailable = errors.New("private pairing operation unavailable")

// InspectPrivatePairCard is local-only and returns only reviewable identity
// fields. Importing a card does not contact a peer or change trust.
func InspectPrivatePairCard(raw string) (string, error) {
	card, err := paircard.ParseRemoteOffer(raw)
	if err != nil {
		return "", errors.New("invalid private pairing card")
	}
	return privatePairJSON(struct {
		Name        string    `json:"name"`
		Address     string    `json:"address"`
		Fingerprint string    `json:"fingerprint"`
		Expires     time.Time `json:"expires_at"`
	}{card.Identity.Name, card.Identity.Address, card.Identity.Fingerprint, card.ExpiresAt})
}

func privatePairJSON(v any) (string, error) { b, e := json.Marshal(v); return string(b), e }
func (s *Session) privatePairCall(operation string, payload any) (string, error) {
	raw, err := privatePairJSON(payload)
	if err != nil {
		return "", privatePairUnavailable
	}
	out, err := s.call(http.MethodPost, "pair/remote/"+operation, raw)
	if err != nil {
		return "", privatePairUnavailable
	} // Never return daemon text containing a card or code.
	return out, nil
}

type privatePairOffer struct {
	ID      string    `json:"id"`
	Card    string    `json:"offer_card"`
	Code    string    `json:"code"`
	Expires time.Time `json:"expires_at"`
}
type privatePairStatus struct {
	Status  string         `json:"status"`
	Peer    *paircard.Card `json:"peer,omitempty"`
	Expires time.Time      `json:"expires_at,omitempty"`
}

// StartPrivatePairing opens the daemon's temporary private listener only after
// explicit UI consent. It cannot change the transfer bind or add a trusted peer.
func (s *Session) StartPrivatePairing(allow bool) (string, error) {
	if !allow {
		return "", errors.New("confirm before opening private pairing")
	}
	raw, err := s.privatePairCall("start", map[string]any{"allow_private_listener": true, "ttl_seconds": 180})
	if err != nil {
		return "", err
	}
	var out privatePairOffer
	if json.Unmarshal([]byte(raw), &out) != nil {
		return "", privatePairUnavailable
	}
	card, err := paircard.ParseRemoteOffer(out.Card)
	if !privatePairID.MatchString(out.ID) || err != nil || out.Code != card.Code || !out.Expires.Equal(card.ExpiresAt) || !out.Expires.After(time.Now()) {
		if privatePairID.MatchString(out.ID) {
			_ = s.CancelPrivatePairing(out.ID)
		}
		return "", privatePairUnavailable
	}
	return privatePairJSON(out)
}

// RedeemPrivatePairing only exchanges pending identities. Full fingerprint
// confirmation is a separate action for both users.
func (s *Session) RedeemPrivatePairing(raw string, allow bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if !allow {
		return "", errors.New("confirm before connecting to a private pairing offer")
	}
	card, err := paircard.ParseRemoteOffer(raw)
	if err != nil || !card.ExpiresAt.After(time.Now()) {
		return "", errors.New("invalid or expired private pairing card")
	}
	return s.privatePairResult("redeem", map[string]any{"allow_private_connection": true, "offer_card": raw})
}

func (s *Session) PrivatePairingStatus(id string) (string, error) {
	if !privatePairID.MatchString(id) {
		return "", errors.New("invalid private pairing offer ID")
	}
	return s.privatePairResult("status", map[string]string{"id": id})
}

func (s *Session) privatePairResult(action string, request any) (string, error) {
	raw, err := s.privatePairCall(action, request)
	if err != nil {
		return "", err
	}
	var out privatePairStatus
	if json.Unmarshal([]byte(raw), &out) != nil {
		return "", privatePairUnavailable
	}
	switch out.Status {
	case "waiting", "unavailable":
		if action != "status" || out.Peer != nil || !out.Expires.After(time.Now()) {
			return "", privatePairUnavailable
		}
	case "verify_fingerprints_on_both_devices":
		if out.Peer == nil || action == "status" && !out.Expires.After(time.Now()) {
			return "", privatePairUnavailable
		}
		if _, err := paircard.Encode(*out.Peer); err != nil {
			return "", privatePairUnavailable
		}
	default:
		return "", privatePairUnavailable
	}
	return privatePairJSON(out)
}

func (s *Session) CancelPrivatePairing(id string) error {
	if !privatePairID.MatchString(id) {
		return errors.New("invalid private pairing offer ID")
	}
	_, err := s.privatePairCall("cancel", map[string]string{"id": id})
	return err
}
