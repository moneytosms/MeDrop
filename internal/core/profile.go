package core

import (
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/discovery"
)

const maxDeviceLabelBytes = 63

func (d *daemon) selfLabel() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.selfLabelLocked()
}

func (d *daemon) selfLabelLocked() string {
	if d.data.Config.SelfName != "" {
		return d.data.Config.SelfName
	}
	if d.label != "" {
		return d.label
	}
	return d.defaultLabel
}

func peerDisplayLabel(p Peer) string {
	if p.Label != "" {
		return p.Label
	}
	if p.RemoteName != "" {
		return p.RemoteName
	}
	return p.Name
}

func validateSelfName(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if !utf8.ValidString(raw) {
		return "", errors.New("invalid name")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", errors.New("invalid name")
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxDeviceLabelBytes {
		return "", errors.New("invalid name")
	}
	cleaned := discovery.DisplayLabel(trimmed)
	if cleaned == "" || len(cleaned) > maxDeviceLabelBytes {
		return "", errors.New("invalid name")
	}
	if cleaned == "Device" && !strings.EqualFold(trimmed, "device") {
		return "", errors.New("invalid name")
	}
	return cleaned, nil
}

func validatePeerLabel(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if !utf8.ValidString(raw) {
		return "", errors.New("invalid label")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", errors.New("invalid label")
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxDeviceLabelBytes {
		return "", errors.New("invalid label")
	}
	return trimmed, nil
}

func (d *daemon) controlSelfName(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid name request", http.StatusBadRequest)
		return
	}
	var q struct {
		Name *string `json:"name"`
	}
	if !decode(w, r, &q) || q.Name == nil {
		if q.Name == nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
		}
		return
	}
	next, err := validateSelfName(*q.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	oldName := d.data.Config.SelfName
	oldLabel := d.label
	d.data.Config.SelfName = next
	if next != "" {
		d.label = next
	} else {
		d.label = d.defaultLabel
	}
	if err := d.save(); err != nil {
		d.data.Config.SelfName = oldName
		d.label = oldLabel
		d.mu.Unlock()
		http.Error(w, "could not save name", http.StatusInternalServerError)
		return
	}
	label := d.selfLabelLocked()
	d.mu.Unlock()
	d.auto.setLabel(d.runCtx, label)
	emit(w, struct {
		Name string `json:"name"`
	}{label})
}

func (d *daemon) controlPeerLabel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid label request", http.StatusBadRequest)
		return
	}
	var q struct {
		Peer        string  `json:"peer"`
		Fingerprint string  `json:"fingerprint"`
		Label       *string `json:"label"`
	}
	if !decode(w, r, &q) {
		return
	}
	if q.Label == nil || validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Fingerprint) {
		http.Error(w, "invalid label request", http.StatusBadRequest)
		return
	}
	label, err := validatePeerLabel(*q.Label)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.data.Peers[q.Peer]
	if !ok || p.Fingerprint != q.Fingerprint {
		http.Error(w, "paired device changed", http.StatusConflict)
		return
	}
	old := p
	p.Label = label
	d.data.Peers[q.Peer] = p
	if err := d.save(); err != nil {
		d.data.Peers[q.Peer] = old
		http.Error(w, "could not save label", http.StatusInternalServerError)
		return
	}
	emit(w, struct {
		Peer        string `json:"peer"`
		Fingerprint string `json:"fingerprint"`
		Label       string `json:"label"`
	}{p.Name, p.Fingerprint, peerDisplayLabel(p)})
}
