package core

import (
	"net/http"
	"time"
)

// Archived receipts are a reversible logical inbox view, not a filesystem
// trash. Expose no saved paths; the ledger remains complete for replay checks.
type archivedInboxReceipt struct {
	Key      string    `json:"transfer_key"`
	Digest   string    `json:"digest"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Sender   string    `json:"sender"`
	Size     int64     `json:"size"`
	Received time.Time `json:"received"`
}

func (d *daemon) controlInboxArchived(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.ForceQuery || r.URL.RawQuery != "" || r.Context().Err() != nil {
		http.Error(w, "invalid archived inbox request", 400)
		return
	}
	d.mu.Lock()
	// Expiry happens when the list is read, the only place it is seen. A
	// failed save is retried next time and the rows are still listed.
	_, _ = d.forgetHiddenLocked(time.Now(), false)
	rows := []archivedInboxReceipt{}
	for _, item := range d.data.Inbox {
		if item.Dismissed {
			rows = append(rows, archivedInboxReceipt{
				Key: item.TransferKey, Digest: item.Digest, Name: item.Name, Kind: item.Kind, Sender: item.Sender, Size: item.Size, Received: item.Received,
			})
		}
	}
	d.mu.Unlock()
	emit(w, rows)
}
