package client

import (
	"context"
	"deviceshare/internal/peerinfo"
	"encoding/json"
	"errors"
	"net/http"
)

func ProbePeerDeviceInfo(ctx context.Context, state, name, pin string) (peerinfo.Observation, error) {
	var out peerinfo.Observation
	if name == "" || len(name) > 100 || !validProbePin(pin) {
		return out, errors.New("choose an exact paired peer and full fingerprint")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "networks/device-info", map[string]string{"peer": name, "target_fingerprint": pin}, 4096)
	if err != nil || json.Unmarshal(raw, &out) != nil || out.Peer != name || out.Fingerprint != pin || out.ObservedAt.IsZero() || !out.SelfReported || !out.Info.Valid() {
		return peerinfo.Observation{}, errors.New("device info unavailable; no trust or permission changed")
	}
	return out, nil
}
