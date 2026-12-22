package core

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

const clipboardAutoPath = "/v1/clipboard/auto"

func validClipboardAutoPin(pin string) bool {
	if len(pin) != 64 || strings.ToLower(pin) != pin {
		return false
	}
	_, err := hex.DecodeString(pin)
	return err == nil
}

type clipboardAutoStatus struct {
	Enabled        bool   `json:"auto_sync"`
	Paused         bool   `json:"paused"`
	Peer           string `json:"peer,omitempty"`
	Fingerprint    string `json:"fingerprint,omitempty"`
	Eligible       bool   `json:"target_eligible"`
	Runtime        string `json:"runtime"`
	RuntimeReason  string `json:"runtime_reason,omitempty"`
	ExplicitSource bool   `json:"explicit_text_source"`
}

// Caller holds d.mu. Discovery is never an eligibility source.
func (d *daemon) clipboardAutoEligible(peer, pin string) bool {
	p, ok := d.data.Peers[peer]
	return peer != "" && validClipboardAutoPin(pin) && ok && p.Fingerprint == pin && p.allows("clipboard")
}
func (d *daemon) controlClipboardAuto(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", 405)
		return
	}
	action, peer, pin, ok := decodeClipboardAutoAction(http.MaxBytesReader(w, r.Body, 2048))
	if !ok {
		http.Error(w, "invalid clipboard policy action", 400)
		return
	}
	if action != "select" && action != "resume-reviewed" && (peer != "" || pin != "") {
		http.Error(w, "target fields require select or resume-reviewed", 400)
		return
	}
	if action == "resume-reviewed" && (validConfigPeerName(peer) != nil || !validClipboardAutoPin(pin)) {
		http.Error(w, "review a paired device and its full fingerprint", 400)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	prior := d.data.Config.Clipboard
	next := prior
	switch action {
	case "status":
	case "select":
		if validConfigPeerName(peer) != nil || !validClipboardAutoPin(pin) {
			http.Error(w, "choose a paired device and its full fingerprint", 400)
			return
		}
		if !d.clipboardAutoEligible(peer, pin) {
			http.Error(w, "paired clipboard target unavailable or changed", 409)
			return
		}
		next.AutoTargetPeer, next.AutoTargetFingerprint, next.Paused = peer, pin, true
	case "clear":
		next.AutoTargetPeer, next.AutoTargetFingerprint, next.Paused = "", "", true
	case "pause":
		next.Paused = true
	case "resume":
		if !prior.AutoSync || !d.clipboardAutoEligible(prior.AutoTargetPeer, prior.AutoTargetFingerprint) {
			http.Error(w, "enable auto sync and select an eligible target first", 409)
			return
		}
		next.Paused = false
	case "resume-reviewed":
		if !prior.AutoSync || !prior.Paused || prior.AutoTargetPeer != peer || prior.AutoTargetFingerprint != pin ||
			!d.clipboardAutoEligible(peer, pin) {
			http.Error(w, "paused clipboard target unavailable or changed", 409)
			return
		}
		next.Paused = false
	default:
		http.Error(w, "choose status, select, clear, pause, resume, or resume-reviewed", 400)
		return
	}
	if prior.Paused != next.Paused || prior.AutoTargetPeer != next.AutoTargetPeer || prior.AutoTargetFingerprint != next.AutoTargetFingerprint {
		d.data.Config.Clipboard = next
		if err := d.save(); err != nil {
			d.data.Config.Clipboard = prior
			http.Error(w, "could not save clipboard policy", 500)
			return
		}
	}
	d.invalidateClipboardAutoLocked(prior)
	emit(w, clipboardAutoStatus{Enabled: next.AutoSync, Paused: next.Paused, Peer: next.AutoTargetPeer, Fingerprint: next.AutoTargetFingerprint, Eligible: d.clipboardAutoEligible(next.AutoTargetPeer, next.AutoTargetFingerprint), Runtime: "not_implemented", RuntimeReason: "source_provenance_unavailable", ExplicitSource: true})
}

// Parse one object containing unique action and optional target fields. Duplicate
// action keys cannot disguise a reviewed request as an ordinary resume.
func decodeClipboardAutoAction(body io.Reader) (action, peer, pin string, ok bool) {
	d := json.NewDecoder(body)
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return "", "", "", false
	}
	fields := map[string]*string{"action": &action, "peer": &peer, "fingerprint": &pin}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, _ := token.(string)
		dst := fields[key]
		if err != nil || dst == nil || seen[key] {
			return "", "", "", false
		}
		var value *string
		if d.Decode(&value) != nil || value == nil {
			return "", "", "", false
		}
		*dst, seen[key] = *value, true
	}
	end, err := d.Token()
	ok = seen["action"] && err == nil && end == json.Delim('}') && d.Decode(new(any)) == io.EOF
	return
}
