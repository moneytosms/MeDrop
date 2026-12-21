package core

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	syncCreateResultTTL      = 24 * time.Hour
	syncCreateResultLimit    = 512
	syncCreateResultPinLimit = 64
)

// Kept outside snapshot tables: no path, filename, bytes, content digest or
// write capability. Expiry is a lookup bound, not secure erasure.
const syncCreateResultSchema = `CREATE TABLE IF NOT EXISTS sync_create_receipts (
 id TEXT PRIMARY KEY CHECK(length(id)=32),
 sender_pin TEXT NOT NULL CHECK(length(sender_pin)=64),
 revision TEXT NOT NULL CHECK(length(revision)=64),
 created_ms INTEGER NOT NULL
)`

func (s *sqliteStore) insertSyncCreateResult(ctx context.Context, id, pin, revision string, now time.Time) error {
	if !validSyncCreateResultID(id) || !validReceivingFingerprint(pin) || !validReceivingFingerprint(revision) {
		return errors.New("invalid create receipt")
	}
	if !s.mu.TryLock() {
		return errors.New("metadata store busy")
	}
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("metadata store closed")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = pruneSyncCreateResults(ctx, tx, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO sync_create_receipts (id,sender_pin,revision,created_ms) VALUES (?,?,?,?)`,
		id, pin, revision, now.UnixMilli()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sync_create_receipts WHERE id IN (
 SELECT id FROM sync_create_receipts WHERE sender_pin=? ORDER BY created_ms DESC, id DESC LIMIT -1 OFFSET ?
 )`, pin, syncCreateResultPinLimit); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sync_create_receipts WHERE id IN (
 SELECT id FROM sync_create_receipts ORDER BY created_ms DESC, id DESC LIMIT -1 OFFSET ?
 )`, syncCreateResultLimit); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *sqliteStore) lookupSyncCreateResult(ctx context.Context, id, pin string, now time.Time) (string, error) {
	if !s.mu.TryLock() {
		return "", errors.New("metadata store busy")
	}
	defer s.mu.Unlock()
	if s.db == nil {
		return "", errors.New("metadata store closed")
	}
	var revision string
	err := s.db.QueryRowContext(ctx, `SELECT revision FROM sync_create_receipts WHERE id=? AND sender_pin=? AND created_ms>? AND created_ms<=?`,
		id, pin, now.Add(-syncCreateResultTTL).UnixMilli(), now.UnixMilli()).Scan(&revision)
	return revision, err
}

type syncCreateReceiptExec interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func pruneSyncCreateResults(ctx context.Context, e syncCreateReceiptExec, now time.Time) error {
	_, err := e.ExecContext(ctx, `DELETE FROM sync_create_receipts WHERE created_ms<=?`,
		now.Add(-syncCreateResultTTL).UnixMilli())
	return err
}

func (s *sqliteStore) sweepSyncCreateResults(ctx context.Context) {
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	for {
		if s.mu.TryLock() {
			if s.db != nil {
				step, cancel := context.WithTimeout(ctx, syncCreateResultTimeout)
				_ = pruneSyncCreateResults(step, s.db, time.Now())
				cancel()
			}
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
