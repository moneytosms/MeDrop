package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"deviceshare/internal/discovery"
)

// ListTailscaleCandidates reads display-only hints from the authenticated local
// daemon. It never probes, pairs with or sends to any candidate.
func ListTailscaleCandidates(ctx context.Context, state string) (discovery.TailscaleInventory, error) {
	var out discovery.TailscaleInventory
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "discovery/tailscale", nil, 256<<10)
	if err != nil || json.Unmarshal(raw, &out) != nil || out.Candidates == nil || len(out.Candidates) > 512 {
		return discovery.TailscaleInventory{}, errors.New("Tailscale device list unavailable")
	}
	return out, nil
}
