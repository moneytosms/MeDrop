package core

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// A dismissed item remains in the durable completed-transfer ledger. Hiding an
// inbox row neither deletes its file nor allows its original transfer to replay.
func (d *daemon) controlInboxClear(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid inbox clear request", http.StatusBadRequest)
		return
	}
	var empty struct{}
	if !decode(w, r, &empty) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var changed []int
	for i := range d.data.Inbox {
		if !d.data.Inbox[i].Dismissed {
			d.data.Inbox[i].Dismissed, d.data.Inbox[i].HiddenAt = true, time.Now().Unix()
			changed = append(changed, i)
		}
	}
	if len(changed) > 0 {
		if err := d.save(); err != nil {
			for _, i := range changed {
				d.data.Inbox[i].Dismissed, d.data.Inbox[i].HiddenAt = false, 0
			}
			http.Error(w, "inbox visibility could not be saved", http.StatusInternalServerError)
			return
		}
	}
	emit(w, struct {
		Cleared int `json:"cleared"`
	}{len(changed)})
}

func (d *daemon) controlInboxDismiss(w http.ResponseWriter, r *http.Request) {
	d.controlInboxVisibility(w, r, true)
}
func (d *daemon) controlInboxRestore(w http.ResponseWriter, r *http.Request) {
	d.controlInboxVisibility(w, r, false)
}
func (d *daemon) controlInboxVisibility(w http.ResponseWriter, r *http.Request, dismiss bool) {
	w.Header().Set("Cache-Control", "no-store")
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	key, digest, ok := parseInboxDismiss(http.MaxBytesReader(w, r.Body, 1024))
	if !ok || r.URL.ForceQuery || r.URL.RawQuery != "" || r.Context().Err() != nil {
		http.Error(w, "invalid inbox visibility request", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.Context().Err() != nil {
		http.Error(w, "cancelled", http.StatusRequestTimeout)
		return
	}
	index := -1
	for i, item := range d.data.Inbox {
		if item.TransferKey != key {
			continue
		}
		if index != -1 || item.Digest != digest {
			http.Error(w, "inbox record changed or ambiguous", http.StatusConflict)
			return
		}
		index = i
	}
	if index < 0 {
		http.Error(w, "inbox record unavailable", http.StatusNotFound)
		return
	}
	if d.data.Inbox[index].Dismissed != dismiss {
		before := d.data.Inbox[index]
		d.data.Inbox[index].Dismissed, d.data.Inbox[index].HiddenAt = dismiss, 0
		if dismiss {
			d.data.Inbox[index].HiddenAt = time.Now().Unix()
		}
		if err := d.save(); err != nil {
			d.data.Inbox[index] = before
			http.Error(w, "inbox visibility could not be saved", http.StatusInternalServerError)
			return
		}
	}
	if dismiss {
		emit(w, struct {
			Dismissed bool `json:"dismissed"`
		}{true})
	} else {
		emit(w, struct {
			Restored bool `json:"restored"`
		}{true})
	}
}

func parseInboxDismiss(body io.Reader) (key, digest string, valid bool) {
	dec := json.NewDecoder(body)
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return "", "", false
	}
	var haveKey, haveDigest bool
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return "", "", false
		}
		switch token {
		case "transfer_key":
			if haveKey || dec.Decode(&key) != nil {
				return "", "", false
			}
			haveKey = true
		case "expected_digest":
			if haveDigest || dec.Decode(&digest) != nil {
				return "", "", false
			}
			haveDigest = true
		default:
			return "", "", false
		}
	}
	end, err := dec.Token()
	if err != nil || end != json.Delim('}') || dec.Decode(new(any)) != io.EOF ||
		!haveKey || !haveDigest || !validReceivingFingerprint(digest) {
		return "", "", false
	}
	if !validInboxTransferKey(key) {
		return "", "", false
	}
	return key, digest, true
}

func validInboxTransferKey(key string) bool {
	peer, rest, a := strings.Cut(key, "-")
	job, seq, b := strings.Cut(rest, "-")
	n, err := strconv.Atoi(seq)
	return a && b && validReceivingFingerprint(peer) && validReceivingFingerprint(job) &&
		err == nil && n >= 0 && n < 10000 && strconv.Itoa(n) == seq
}
