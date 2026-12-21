package core

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// History uses the existing private SQLite database. Opted-in data is
// plaintext locally; removing history is not guaranteed secure erasure.
const clipboardHistorySchema = `CREATE TABLE IF NOT EXISTS clipboard_history (
 position INTEGER PRIMARY KEY,
 id TEXT NOT NULL UNIQUE,
 received_ms INTEGER NOT NULL,
 peer TEXT NOT NULL,
 format TEXT NOT NULL,
 size INTEGER NOT NULL CHECK(size > 0 AND size <= 8388608),
 digest TEXT NOT NULL,
 preview TEXT NOT NULL,
 width INTEGER NOT NULL,
 height INTEGER NOT NULL,
 payload BLOB NOT NULL CHECK(length(payload) = size)
)`

func trimClipboardHistory(ctx context.Context, tx *sql.Tx, settings ClipboardSettings, now time.Time) error {
	if !settings.HistoryEnabled {
		_, err := tx.ExecContext(ctx, `DELETE FROM clipboard_history`)
		return err
	}
	cutoff := now.Add(-time.Duration(settings.HistoryTTLSeconds) * time.Second).UnixMilli()
	if _, err := tx.ExecContext(ctx, `DELETE FROM clipboard_history WHERE received_ms <= ? OR size > ?`, cutoff, settings.MaxPayloadBytes); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM clipboard_history WHERE position IN (
   SELECT position FROM (SELECT position,row_number() OVER (ORDER BY position DESC) AS row_n,
     sum(size) OVER (ORDER BY position DESC) AS byte_total FROM clipboard_history)
   WHERE row_n > ? OR byte_total > ?
 )`, settings.HistoryLimit, clipboardHistoryByteLimit)
	return err
}

func (s *sqliteStore) runClipboardHistoryTx(ctx context.Context, op func(*sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("metadata store closed")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = op(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *sqliteStore) pruneClipboardHistory(ctx context.Context, settings ClipboardSettings, now time.Time) error {
	return s.runClipboardHistoryTx(ctx, func(tx *sql.Tx) error { return trimClipboardHistory(ctx, tx, settings, now) })
}

func (s *sqliteStore) insertClipboardHistory(ctx context.Context, settings ClipboardSettings, now time.Time, record clipboardHistoryInsert) error {
	if !settings.HistoryEnabled {
		return nil
	}
	return s.runClipboardHistoryTx(ctx, func(tx *sql.Tx) error {
		if err := trimClipboardHistory(ctx, tx, settings, now); err != nil {
			return err
		}
		var peer, format, digest string
		err := tx.QueryRowContext(ctx, `SELECT peer,format,digest FROM clipboard_history ORDER BY position DESC LIMIT 1`).Scan(&peer, &format, &digest)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		e := record.entry
		if peer == e.Peer && format == e.Format && digest == e.Digest {
			return nil
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO clipboard_history
    (id,received_ms,peer,format,size,digest,preview,width,height,payload) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			e.ID, e.Received.UnixMilli(), e.Peer, e.Format, e.Size, e.Digest, e.Preview, e.Width, e.Height, record.payload); err != nil {
			return err
		}
		return trimClipboardHistory(ctx, tx, settings, now)
	})
}

func (s *sqliteStore) listClipboardHistory(ctx context.Context, settings ClipboardSettings, now time.Time) ([]clipboardHistoryEntry, error) {
	out := []clipboardHistoryEntry{}
	err := s.runClipboardHistoryTx(ctx, func(tx *sql.Tx) error {
		if err := trimClipboardHistory(ctx, tx, settings, now); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,received_ms,peer,format,size,digest,preview,width,height
     FROM clipboard_history ORDER BY position DESC LIMIT ?`, settings.HistoryLimit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e clipboardHistoryEntry
			var ms int64
			if err = rows.Scan(&e.ID, &ms, &e.Peer, &e.Format, &e.Size, &e.Digest, &e.Preview, &e.Width, &e.Height); err != nil {
				return err
			}
			e.Received = time.UnixMilli(ms).UTC()
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

func (s *sqliteStore) deleteClipboardHistory(ctx context.Context, settings ClipboardSettings, now time.Time, id string) (int64, error) {
	var deleted int64
	err := s.runClipboardHistoryTx(ctx, func(tx *sql.Tx) error {
		if err := trimClipboardHistory(ctx, tx, settings, now); err != nil {
			return err
		}
		var res sql.Result
		var err error
		if id == "" {
			res, err = tx.ExecContext(ctx, `DELETE FROM clipboard_history`)
		} else {
			res, err = tx.ExecContext(ctx, `DELETE FROM clipboard_history WHERE id=?`, id)
		}
		if err != nil {
			return err
		}
		deleted, err = res.RowsAffected()
		return err
	})
	return deleted, err
}
