package core

import (
	"context"
	"encoding/json"
	"errors"
)

// The completed-transfer ledger is append-only. Dismiss/restore changes
// visibility, never the transfer key, stored path or position. Index the first
// position for each identity/path, including dismissed and legacy entries,
// to preserve the original ordered conflict checks even for legacy duplicates.
// Call only under the daemon lock. The index extends lazily after a committed
// append; failed appends are removed before it can observe them.
type receiptIndex struct {
	byKey  map[string]int
	byPath map[string]int
	count  int
}

func (r *receiptIndex) firstConflict(inbox []Item, transferKey, path string, checkPath bool) (item Item, sameKey, conflict bool) {
	if r.byKey == nil || r.count > len(inbox) {
		*r = receiptIndex{byKey: map[string]int{}, byPath: map[string]int{}}
	}
	for i := r.count; i < len(inbox); i++ {
		row := inbox[i]
		if _, exists := r.byKey[row.TransferKey]; !exists {
			r.byKey[row.TransferKey] = i
		}
		if _, exists := r.byPath[row.Path]; !exists {
			r.byPath[row.Path] = i
		}
	}
	r.count = len(inbox)
	keyIndex, hasKey := r.byKey[transferKey]
	if checkPath {
		if pathIndex, found := r.byPath[path]; found && (!hasKey || pathIndex < keyIndex) {
			return inbox[pathIndex], false, true
		}
	}
	if hasKey {
		return inbox[keyIndex], true, true
	}
	return Item{}, false, false
}

var errReceiptSnapshotRequired = errors.New("receipt append requires full metadata snapshot")

// appendReceiptLocked publishes only a previously unseen canonical receipt,
// after the caller has published verified bytes. The ordinary full-save path
// remains authoritative on startup and after failed saves. This preserves any
// pending in-memory changes and canonicalizes imported/legacy store rows before
// enabling incremental writes. Failure does not leave an in-memory receipt;
// the caller retains the existing filesystem rollback and failure response.
// The caller must hold d.mu.
func (d *daemon) appendReceiptLocked(item Item) error {
	position := len(d.data.Inbox)
	d.data.Inbox = append(d.data.Inbox, item)

	var err error
	if d.receiptStoreReady {
		d.storeMu.Lock()
		store := d.store
		d.storeMu.Unlock()
		if store == nil {
			err = errReceiptSnapshotRequired
		} else {
			err = store.appendInboxReceipt(item, position)
		}
		if errors.Is(err, errReceiptSnapshotRequired) {
			err = d.save()
		}
	} else {
		err = d.save()
	}
	if err != nil {
		d.data.Inbox = d.data.Inbox[:position]
		d.receiptStoreReady = false
	}
	return err
}

// appendInboxReceipt applies a single durable transaction using the same
// existing SQLite driver/settings (including synchronous=FULL). Only after
// Commit succeeds is the write cache extended, so subsequent snapshot saves
// see precisely the same canonical row and do not rewrite it.
func (s *sqliteStore) appendInboxReceipt(item Item, position int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("metadata store closed")
	}
	key := "item:" + item.TransferKey
	if item.TransferKey == "" || position != len(s.cache.inbox) {
		return errReceiptSnapshotRequired
	}
	if _, exists := s.cache.inbox[key]; exists {
		return errReceiptSnapshotRequired
	}
	payload, err := json.Marshal(item)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Do not overwrite an existing row, even if it somehow escaped the
	// daemon's index and write cache.
	if _, err := tx.Exec(`INSERT INTO inbox (transfer_key, position, path, payload) VALUES (?, ?, ?, ?)`, key, position, item.Path, payload); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.cache.inbox[key] = inboxRow{position: int64(position), path: item.Path, payload: payload}
	return nil
}
