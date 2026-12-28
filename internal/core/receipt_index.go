package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	inboxLimit = 10000
	inboxSpare = 1000 // extra records dropped at once, so it happens rarely
)

// transferJob is the job in <sender>-<job>-<index>, which names both records
// and the staged files in .partial.
func transferJob(key string) string {
	if i := strings.LastIndexByte(key, '-'); i >= 0 {
		key = key[:i]
	}
	return key[strings.LastIndexByte(key, '-')+1:]
}

// busyJobsLocked is the job of key and every job still running or waiting.
func (d *daemon) busyJobsLocked(key string) map[string]bool {
	busy := map[string]bool{transferJob(key): true}
	staged, _ := os.ReadDir(filepath.Join(d.dir, ".partial"))
	for _, f := range staged {
		busy[transferJob(strings.TrimSuffix(f.Name(), ".digest"))] = true
	}
	for k := range d.incomingApprovals {
		busy[transferJob(k)] = true
	}
	for job := range d.incomingGrants {
		busy[transferJob(job+"-0")] = true
	}
	return busy
}

// oldReceiptsLocked picks up to limit records that may be forgotten to make
// room, by position. Files in a folder come first, cleared ones before others:
// they are found without MeDrop. Then cleared items kept inside MeDrop. An
// item kept inside MeDrop that was not cleared is never forgotten, nor is one
// of a transfer that is still running or waiting for an answer.
func (d *daemon) oldReceiptsLocked(limit int, key string) map[int]bool {
	busy := d.busyJobsLocked(key)
	old := map[int]bool{}
	for _, wanted := range []func(Item) bool{
		func(it Item) bool { return it.Dismissed && filepath.IsAbs(it.Path) },
		func(it Item) bool { return filepath.IsAbs(it.Path) },
		func(it Item) bool { return it.Dismissed },
	} {
		for i, it := range d.data.Inbox {
			if len(old) >= limit {
				return old
			}
			// The minute covers the pause between two files of one transfer.
			if wanted(it) && !busy[transferJob(it.TransferKey)] && time.Since(it.Received) > time.Minute {
				old[i] = true
			}
		}
	}
	return old
}

// inboxFullLocked tells whether files more records do not fit, even after
// forgetting old ones.
func (d *daemon) inboxFullLocked(files int, key string) bool {
	over := len(d.data.Inbox) + files - inboxLimit
	return over > 0 && len(d.oldReceiptsLocked(over, key)) < over
}

// The completed-transfer ledger is append-only until it is full. Dismiss/restore changes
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

// flushPlaced puts recorded receipts on disk together with the new name of the
// file one of them is about.
func (d *daemon) flushPlaced(flush flusher, root *os.Root, rel string) error {
	// Windows keeps names in its journal and cannot flush a file it only reads.
	if runtime.GOOS != "windows" {
		if f, err := root.Open(rel); err == nil {
			defer f.Close()
			return d.flushReceipts(flush, f)
		}
	}
	return d.flushReceipts(flush)
}

// flushReceipts puts recorded receipts on disk, sharing the flush with others.
func (d *daemon) flushReceipts(flush flusher, placed ...*os.File) error {
	d.storeMu.Lock()
	store := d.store
	d.storeMu.Unlock()
	if store == nil {
		return errReceiptSnapshotRequired
	}
	wal, err := os.OpenFile(store.path+"-wal", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer wal.Close()
	return flush.sync(append(placed, wal)...)
}

// appendReceiptLocked publishes only a previously unseen canonical receipt,
// after the caller has published verified bytes. The ordinary full-save path
// remains authoritative on startup and after failed saves. This preserves any
// pending in-memory changes and canonicalizes imported/legacy store rows before
// enabling incremental writes. Failure does not leave an in-memory receipt;
// the caller retains the existing filesystem rollback and failure response.
// It does not wait for the disk: the caller, which must hold d.mu, calls
// flushPlaced or flushReceipts without it before acknowledging the receipt.
func (d *daemon) appendReceiptLocked(item Item) error {
	before := d.data.Inbox
	if over := len(before) + 1 - inboxLimit; over > 0 {
		old := d.oldReceiptsLocked(over+inboxSpare, item.TransferKey)
		d.data.Inbox = make([]Item, 0, inboxLimit)
		for i, it := range before {
			if !old[i] {
				d.data.Inbox = append(d.data.Inbox, it)
			}
		}
		d.receipts = receiptIndex{}
		d.receiptStoreReady = false // one full save drops the old and adds the new
	}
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
		if len(before) != position {
			d.receipts = receiptIndex{}
		}
		d.data.Inbox = before
		d.receiptStoreReady = false
	}
	return err
}

// appendInboxReceipt adds one row in a transaction that flushReceipts makes
// durable. Only after Commit succeeds is the write cache extended, so subsequent
// snapshot saves see precisely the same canonical row and do not rewrite it.
func (s *sqliteStore) appendInboxReceipt(item Item, position int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("metadata store closed")
	}
	key := "item:" + item.TransferKey
	if item.TransferKey == "" || position != len(s.cache.inbox) || position != len(s.cache.items) {
		return errReceiptSnapshotRequired
	}
	if _, exists := s.cache.inbox[key]; exists {
		return errReceiptSnapshotRequired
	}
	payload, err := json.Marshal(item)
	if err != nil {
		return err
	}
	// The store has one connection, held here so that the relaxed setting
	// cannot reach any other write.
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "PRAGMA synchronous=NORMAL"); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "PRAGMA synchronous=FULL")
	tx, err := conn.BeginTx(context.Background(), nil)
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
	s.cache.items = append(s.cache.items, item)
	return nil
}
