package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

type IncomingPeerPolicyRow struct {
	Peer            string `json:"peer"`
	Fingerprint     string `json:"fingerprint"`
	Mode            string `json:"mode"`
	RequireApproval *bool  `json:"require_approval"`
}
type IncomingPolicyView struct {
	Revision               string                  `json:"revision"`
	DefaultRequireApproval *bool                   `json:"default_require_approval"`
	Peers                  []IncomingPeerPolicyRow `json:"peers"`
}

func validIncomingPolicyMode(mode string) bool {
	return mode == "inherit" || mode == "manual" || mode == "automatic"
}
func validIncomingPolicyRow(r IncomingPeerPolicyRow) bool {
	return r.Peer != "" && len(r.Peer) <= 100 && utf8.ValidString(r.Peer) && !strings.ContainsRune(r.Peer, 0) && validIncomingID(r.Fingerprint) && validIncomingPolicyMode(r.Mode) && r.RequireApproval != nil
}
func IncomingEffectivePolicy(mode string, defaultRequire bool) bool {
	switch mode {
	case "manual":
		return true
	case "automatic":
		return false
	default:
		return defaultRequire
	}
}
func ListIncomingPeerPolicies(ctx context.Context, state string) (IncomingPolicyView, error) {
	var v IncomingPolicyView
	raw, _, code, e := callWithReplyHeaders(ctx, state, http.MethodGet, "incoming/policy", nil, 1<<20, nil)
	if e != nil || code != http.StatusOK || !utf8.Valid(raw) || json.Unmarshal(raw, &v) != nil || !validIncomingID(v.Revision) || v.DefaultRequireApproval == nil || v.Peers == nil || len(v.Peers) > 1024 {
		return IncomingPolicyView{}, errors.New("incoming peer policy unavailable")
	}
	seen := map[string]bool{}
	for _, r := range v.Peers {
		if !validIncomingPolicyRow(r) || seen[r.Peer] || *r.RequireApproval != IncomingEffectivePolicy(r.Mode, *v.DefaultRequireApproval) {
			return IncomingPolicyView{}, errors.New("invalid incoming peer policy receipt")
		}
		seen[r.Peer] = true
	}
	return v, nil
}
func SetIncomingPeerPolicy(ctx context.Context, state string, v IncomingPolicyView, p IncomingPeerPolicyRow, mode string) error {
	if !validIncomingID(v.Revision) || v.DefaultRequireApproval == nil || !validIncomingPolicyRow(p) || !validIncomingPolicyMode(mode) {
		return errors.New("invalid reviewed incoming peer policy")
	}
	selected := false
	for _, r := range v.Peers {
		if validIncomingPolicyRow(r) && r.Peer == p.Peer && r.Fingerprint == p.Fingerprint && r.Mode == p.Mode && *r.RequireApproval == *p.RequireApproval {
			selected = true
			break
		}
	}
	if !selected {
		return errors.New("incoming peer policy selection changed")
	}
	raw, _, code, e := callWithReplyHeaders(ctx, state, http.MethodPost, "incoming/policy", map[string]string{"peer": p.Peer, "fingerprint": p.Fingerprint, "revision": v.Revision, "expected_mode": p.Mode, "mode": mode}, 4096, nil)
	var receipt struct {
		Revision string `json:"revision"`
		IncomingPeerPolicyRow
	}
	if e != nil || code != http.StatusOK || json.Unmarshal(raw, &receipt) != nil || !validIncomingID(receipt.Revision) || receipt.Revision == v.Revision || !validIncomingPolicyRow(receipt.IncomingPeerPolicyRow) || receipt.Peer != p.Peer || receipt.Fingerprint != p.Fingerprint || receipt.Mode != mode || *receipt.RequireApproval != IncomingEffectivePolicy(mode, *v.DefaultRequireApproval) {
		return errors.New("incoming peer policy not confirmed; reload before retrying")
	}
	return nil
}
