package core

import (
	"net/http"
	"slices"
	"time"
)

// Hidden records are forgotten this long after they were hidden.
const hiddenKept = 30 * 24 * time.Hour

// Forgetting drops the record only: saved files stay, and a record whose
// transfer may still be running is kept. Caller holds d.mu.
func (d *daemon) forgetHiddenLocked(now time.Time, all bool) (int, error) {
	before := slices.Clone(d.data.Inbox)
	busy := d.busyJobsLocked("")
	stamped := false
	for i := range d.data.Inbox {
		if it := &d.data.Inbox[i]; it.Dismissed && it.HiddenAt == 0 {
			// Hidden by an older version: its 30 days start now.
			it.HiddenAt, stamped = now.Unix(), true
		}
	}
	d.data.Inbox = slices.DeleteFunc(d.data.Inbox, func(it Item) bool {
		return it.Dismissed && !busy[transferJob(it.TransferKey)] && now.Sub(it.Received) > time.Minute &&
			(all || now.Sub(time.Unix(it.HiddenAt, 0)) > hiddenKept)
	})
	forgotten := len(before) - len(d.data.Inbox)
	if forgotten == 0 && !stamped {
		return 0, nil
	}
	d.receipts, d.receiptStoreReady = receiptIndex{}, false
	if err := d.save(); err != nil {
		d.data.Inbox, d.receipts = before, receiptIndex{}
		return 0, err
	}
	return forgotten, nil
}

func (d *daemon) controlInboxForget(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid inbox forget request", http.StatusBadRequest)
		return
	}
	var empty struct{}
	if !decode(w, r, &empty) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	forgotten, err := d.forgetHiddenLocked(time.Now(), true)
	if err != nil {
		http.Error(w, "hidden items could not be cleared", http.StatusInternalServerError)
		return
	}
	emit(w, struct {
		Forgotten int `json:"forgotten"`
	}{forgotten})
}
