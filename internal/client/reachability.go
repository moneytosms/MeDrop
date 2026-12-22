package client

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type RouteObservation struct {
	Endpoint   string    `json:"endpoint"`
	Status     string    `json:"status"`
	ObservedAt time.Time `json:"observed_at"`
	LatencyMS  *int64    `json:"latency_ms,omitempty"`
}

type PeerObservation struct {
	Peer        string             `json:"peer"`
	Fingerprint string             `json:"fingerprint"`
	ObservedAt  time.Time          `json:"observed_at"`
	LastSeen    *time.Time         `json:"last_seen,omitempty"`
	Status      string             `json:"status"`
	Stale       bool               `json:"stale"`
	Routes      []RouteObservation `json:"routes"`
}

func validProbePin(pin string) bool {
	if len(pin) != 64 || pin != strings.ToLower(pin) {
		return false
	}
	_, err := hex.DecodeString(pin)
	return err == nil
}

// Probe exact stored endpoints of one explicitly reviewed paired pin only.
// An unreachable or stale observation is never a trust change.
func ProbePeerReachability(ctx context.Context, state, name, pin string) (PeerObservation, error) {
	var v PeerObservation
	if name == "" || !validProbePin(pin) {
		return v, errors.New("choose an exact paired peer and full fingerprint")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "networks/reachability", map[string]string{"peer": name, "target_fingerprint": pin}, 32<<10)
	if err != nil || json.Unmarshal(raw, &v) != nil || v.Peer != name || v.Fingerprint != pin || v.ObservedAt.IsZero() || v.Stale || !validObservation(v) {
		return PeerObservation{}, errors.New("reachability probe not confirmed; refresh paired devices")
	}
	return v, nil
}

func validObservation(v PeerObservation) bool {
	switch v.Status {
	case "reachable", "offline", "auth_mismatch", "auth_rejected", "probe_unavailable", "unknown":
	default:
		return false
	}
	if !validProbePin(v.Fingerprint) || v.Peer == "" || v.ObservedAt.IsZero() || len(v.Routes) < 1 || len(v.Routes) > 8 || v.Stale && v.Status != "unknown" {
		return false
	}
	if v.LastSeen != nil && (v.LastSeen.IsZero() || v.LastSeen.After(v.ObservedAt)) {
		return false
	}
	reachable := false
	for _, r := range v.Routes {
		switch r.Status {
		case "reachable":
			reachable = true
			if r.LatencyMS == nil || *r.LatencyMS < 0 {
				return false
			}
		case "offline", "auth_mismatch", "auth_rejected", "probe_unavailable", "unknown", "not_probed":
			if r.LatencyMS != nil {
				return false
			}
		default:
			return false
		}
		if r.Endpoint == "" || r.ObservedAt.IsZero() {
			return false
		}
	}
	return v.Stale || (v.Status == "reachable") == reachable && (!reachable || v.LastSeen != nil && !v.LastSeen.IsZero())
}

func ReadPeerReachability(ctx context.Context, state string) ([]PeerObservation, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "networks/reachability", nil, 512<<10)
	var rows []PeerObservation
	if err != nil || json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 128 {
		return nil, errors.New("reachability cache unavailable")
	}
	seen := map[string]bool{}
	for _, v := range rows {
		if seen[v.Peer] || !validObservation(v) {
			return nil, errors.New("invalid reachability observations")
		}
		seen[v.Peer] = true
	}
	return rows, nil
}
