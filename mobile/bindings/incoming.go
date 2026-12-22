package bindings

import (
	"encoding/json"
	"errors"
	"net/http"

	"deviceshare/internal/client"
)

func parseIncomingPolicy(raw []byte) (bool, error) {
	var cfg struct {
		Receiving map[string]json.RawMessage `json:"receiving"`
	}
	if json.Unmarshal(raw, &cfg) == nil {
		switch string(cfg.Receiving["require_approval"]) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
	}
	return false, errors.New("native incoming approval policy unavailable")
}

// Native incoming metadata is read only. No payload or peer connection is
// initiated from the Android bindings.
func (s *Session) IncomingRequests() (string, error) {
	rows, e := client.ListIncoming(s.ctx, s.state)
	if e != nil {
		return "", e
	}
	raw, e := json.Marshal(rows)
	return string(raw), e
}

func (s *Session) IncomingApprovalPolicy() (bool, error) {
	raw, e := client.Call(s.ctx, s.state, http.MethodGet, "config", nil)
	if e != nil {
		return false, errors.New("native incoming approval policy unavailable")
	}
	return parseIncomingPolicy(raw)
}

func (s *Session) SetIncomingApprovalPolicy(required bool) (bool, error) {
	raw, e := client.Call(s.ctx, s.state, http.MethodPost, "config", map[string]any{"receiving": map[string]bool{"require_approval": required}})
	if e != nil {
		return false, errors.New("incoming policy change unconfirmed")
	}
	actual, e := parseIncomingPolicy(raw)
	if e != nil || actual != required {
		return false, errors.New("incoming policy change unconfirmed")
	}
	return actual, nil
}

// A notice ID is an immutable exact local review binding, not peer trust.
// Check the expected state again before submission. Never fall back to an
// unpinned operation or replay an unconfirmed decision.
func (s *Session) DecideIncoming(id, action, expectedState string) (string, error) {
	rows, e := client.ListIncoming(s.ctx, s.state)
	if e != nil {
		return "", e
	}
	for _, n := range rows {
		if n.ID == id && n.State == expectedState {
			if e = client.DecideIncoming(s.ctx, s.state, n, action); e != nil {
				return "", e
			}
			switch action {
			case "approve":
				return "approved", nil
			case "decline":
				return "declined", nil
			}
		}
	}
	return "", errors.New("incoming request changed; reload requests")
}
