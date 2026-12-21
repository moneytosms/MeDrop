package core

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const syncGrantRevokePath = "/v1/sync/revoke-grant"

// The distinct route lets clients require revision enforcement without falling
// through to an unconditional DELETE on an older daemon.
func (d *daemon) controlSyncGrantRevoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	name, rev, valid := parseSyncGrantRevoke(http.MaxBytesReader(w, r.Body, 1024))
	if r.URL.ForceQuery || r.URL.RawQuery != "" || !valid || r.Context().Err() != nil {
		http.Error(w, "invalid grant revocation", http.StatusBadRequest)
		return
	}
	d.revokeSyncGrant(w, r, name, rev)
}

func parseSyncGrantRevoke(body io.Reader) (name, revision string, valid bool) {
	d := json.NewDecoder(body)
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return "", "", false
	}
	var haveName, haveRevision bool
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return "", "", false
		}
		switch token {
		case "name":
			if haveName || d.Decode(&name) != nil {
				return "", "", false
			}
			haveName = true
		case "expected_revision":
			if haveRevision || d.Decode(&revision) != nil {
				return "", "", false
			}
			haveRevision = true
		default:
			return "", "", false
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF ||
		!haveName || !grantName.MatchString(name) || !haveRevision || !validReceivingFingerprint(revision) {
		return "", "", false
	}
	return name, revision, true
}
