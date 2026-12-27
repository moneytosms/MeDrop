package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"
)

// The SQLite metadata database is the canonical persistent store. Legacy
// metadata.json files are imported once, transactionally, and then renamed to
// a backup. Writes always replace/update entity rows inside a single
// transaction so a crash cannot leave a half-written snapshot.
const (
	metadataDBName           = "metadata.db"
	metadataLegacyName       = "metadata.json"
	metadataLegacyBackupName = "metadata.json.pre-sqlite.bak"
	storeSchemaVersion       = 2
)

type storeCache struct {
	peers        map[string][]byte
	blockedPeers map[string][]byte
	jobs         map[string]jobRow
	inbox        map[string]inboxRow
	items        []Item // what the inbox rows were written from, unless just loaded
	inboxKept    bool   // the inbox is the one already stored
	grants       map[string][]byte
	watches      map[string][]byte
	peerBook     []byte
	hasBook      bool
	config       []byte
	hasConfig    bool
}

type jobRow struct {
	position int64
	status   string
	payload  []byte
}

type inboxRow struct {
	position int64
	path     string
	payload  []byte
}

func newStoreCache() *storeCache {
	return &storeCache{
		peers:        map[string][]byte{},
		blockedPeers: map[string][]byte{},
		jobs:         map[string]jobRow{},
		inbox:        map[string]inboxRow{},
		grants:       map[string][]byte{},
		watches:      map[string][]byte{},
	}
}

type sqliteStore struct {
	db    *sql.DB
	path  string
	mu    sync.Mutex
	cache *storeCache
}

func portableMetadataDSN(path string) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(FULL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Set("_txlock", "immediate")
	return metadataFileURI(path, q)
}

func metadataFileURI(path string, q url.Values) string {
	uriPath := filepath.ToSlash(path)
	// SQLite expects file:///C:/..., not file://C:/..., which it reads
	// as a URI with the invalid authority C:. Leave UNC paths intact.
	if len(filepath.VolumeName(path)) == 2 && len(uriPath) >= 3 && uriPath[1:3] == ":/" {
		uriPath = "/" + uriPath
	}
	return (&url.URL{Scheme: "file", Path: uriPath, RawQuery: q.Encode()}).String()
}

// openStore opens (creating if necessary) the SQLite metadata database in dir
// and imports legacy metadata.json when the database has no state yet.
func openStore(dir string) (*sqliteStore, error) {
	if dir == "" {
		return nil, errors.New("state directory required")
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, errors.New("state must be a real directory")
	}
	path, err := filepath.Abs(filepath.Join(dir, metadataDBName))
	if err != nil {
		return nil, fmt.Errorf("resolve metadata store path: %w", err)
	}
	// Create with owner-only permissions before SQLite opens the file, so the
	// database never gets a permissive mode based on the process umask.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open metadata store: %w", err)
	}
	if err = f.Close(); err != nil {
		return nil, fmt.Errorf("open metadata store: %w", err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		return nil, fmt.Errorf("protect metadata store: %w", err)
	}
	sqlDB, err := sql.Open(metadataDriver, metadataDSN(path))
	if err != nil {
		return nil, fmt.Errorf("open metadata store: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	if err = sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("open metadata store: %w", err)
	}
	st := &sqliteStore{db: sqlDB, path: path, cache: newStoreCache()}
	if err = st.ensureSchema(); err != nil {
		st.Close()
		return nil, err
	}
	if err = st.migrateLegacy(dir); err != nil {
		st.Close()
		return nil, err
	}
	// WAL/SHM side files inherit SQLite defaults; the state directory is 0700,
	// but keep the files owner-only as defense in depth where present.
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Chmod(path+suffix, 0600)
	}
	return st, nil
}

func (s *sqliteStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	// Fold the WAL back into the main file where possible for a clean shutdown.
	_, _ = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	err := s.db.Close()
	s.db = nil
	return err
}

func (s *sqliteStore) ensureSchema() error {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return fmt.Errorf("metadata schema: %w", err)
	}
	defer tx.Rollback()
	statements := []string{
		`CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS peers (name TEXT PRIMARY KEY, payload BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS blocked_peers (fingerprint TEXT PRIMARY KEY, payload BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS jobs (id TEXT PRIMARY KEY, position INTEGER NOT NULL, status TEXT NOT NULL, payload BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS inbox (transfer_key TEXT PRIMARY KEY, position INTEGER NOT NULL, path TEXT NOT NULL, payload BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS grants (name TEXT PRIMARY KEY, payload BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS watches (id TEXT PRIMARY KEY, payload BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS peer_book (id INTEGER PRIMARY KEY, payload BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS config (id INTEGER PRIMARY KEY, payload BLOB NOT NULL)`,
		clipboardHistorySchema,
		syncCreateResultSchema,
	}
	for _, statement := range statements {
		if _, err = tx.Exec(statement); err != nil {
			return fmt.Errorf("metadata schema: %w", err)
		}
	}
	var version int
	if err = tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("metadata schema version: %w", err)
	}
	if version > storeSchemaVersion {
		return fmt.Errorf("metadata store schema version %d is newer than supported %d", version, storeSchemaVersion)
	}
	if version < storeSchemaVersion {
		if _, err = tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, storeSchemaVersion)); err != nil {
			return fmt.Errorf("metadata schema version: %w", err)
		}
	}
	return tx.Commit()
}

func (s *sqliteStore) migrateLegacy(dir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var initialized string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'initialized'`).Scan(&initialized)
	if err == nil && initialized == "1" {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("metadata store state: %w", err)
	}
	legacyPath := filepath.Join(dir, metadataLegacyName)
	raw, err := os.ReadFile(legacyPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read legacy metadata: %w", err)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("legacy metadata.json is not a JSON object; refusing to migrate")
	}
	var legacy db
	if err = json.Unmarshal(trimmed, &legacy); err != nil {
		return fmt.Errorf("legacy metadata.json is invalid: %w", err)
	}
	normalizeLoadedDB(&legacy)
	if err = validateBlockedPeers(legacy); err != nil {
		return fmt.Errorf("invalid legacy blocked identities: %w", err)
	}
	if err = validateStoredConfig(legacy.Config); err != nil {
		return fmt.Errorf("legacy metadata.json configuration is invalid: %w", err)
	}
	digest := sha256.Sum256(raw)
	meta := map[string]string{
		"initialized":              "1",
		"legacy_metadata_sha256":   hex.EncodeToString(digest[:]),
		"legacy_metadata_imported": time.Now().UTC().Format(time.RFC3339),
	}
	if err = s.importLocked(legacy, meta); err != nil {
		return fmt.Errorf("migrate legacy metadata: %w", err)
	}
	// The database commit succeeded. Keep the old file as a backup; if the
	// rename fails the initialized marker still prevents a second import.
	backup := filepath.Join(dir, metadataLegacyBackupName)
	if err = os.Rename(legacyPath, backup); err == nil {
		_ = os.Chmod(backup, 0600)
	}
	return nil
}

func normalizeLoadedDB(data *db) {
	if data.BlockedPeers == nil {
		data.BlockedPeers = map[string]BlockedPeer{}
	}
	if data.Peers == nil {
		data.Peers = map[string]Peer{}
	}
	if data.Grants == nil {
		data.Grants = map[string]SyncGrant{}
	}
	if data.Watches == nil {
		data.Watches = map[string]SyncWatch{}
	}
	if data.PeerBook.Favorites == nil {
		data.PeerBook.Favorites = map[string]string{}
	}
	if data.PeerBook.Groups == nil {
		data.PeerBook.Groups = map[string]map[string]string{}
	}
	normalizeConfig(&data.Config)
	for name, policy := range data.Config.IncomingPeerPolicies {
		if p, ok := data.Peers[name]; !ok || p.Fingerprint != policy.Fingerprint {
			delete(data.Config.IncomingPeerPolicies, name)
		}
	}
}

func (s *sqliteStore) importLocked(data db, meta map[string]string) error {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows := buildStoreCache(data, newStoreCache())
	if err = syncAllTables(tx, newStoreCache(), rows); err != nil {
		return err
	}
	for key, value := range meta {
		if _, err = tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.cache = rows
	return nil
}

// load reads the full state snapshot and primes the write diff cache.
func (s *sqliteStore) load() (db, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out db
	var initialized string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'initialized'`).Scan(&initialized)
	if errors.Is(err, sql.ErrNoRows) || err == nil && initialized != "1" {
		normalizeLoadedDB(&out)
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("read metadata store state: %w", err)
	}
	cache := newStoreCache()
	out.Peers = map[string]Peer{}
	rows, err := s.db.Query(`SELECT name, payload FROM peers`)
	if err != nil {
		return out, fmt.Errorf("read peers: %w", err)
	}
	for rows.Next() {
		var name string
		var payload []byte
		if err = rows.Scan(&name, &payload); err != nil {
			rows.Close()
			return out, fmt.Errorf("read peers: %w", err)
		}
		var p Peer
		if err = json.Unmarshal(payload, &p); err != nil {
			rows.Close()
			return out, fmt.Errorf("corrupt peer %q: %w", name, err)
		}
		out.Peers[name] = p
		cache.peers[name] = append([]byte(nil), payload...)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, fmt.Errorf("read peers: %w", err)
	}
	rows.Close()
	if out.BlockedPeers, cache.blockedPeers, err = loadSimpleMap[BlockedPeer](s.db, "blocked_peers", "fingerprint"); err != nil {
		return out, err
	}
	if err = validateBlockedPeers(out); err != nil {
		return out, err
	}

	if err = loadJobRows(s.db, &out, cache); err != nil {
		return out, err
	}
	if err = loadInboxRows(s.db, &out, cache); err != nil {
		return out, err
	}
	if out.Grants, cache.grants, err = loadSimpleMap[SyncGrant](s.db, "grants", "name"); err != nil {
		return out, err
	}
	if out.Watches, cache.watches, err = loadSimpleWatchMap(s.db); err != nil {
		return out, err
	}
	var payload []byte
	err = s.db.QueryRow(`SELECT payload FROM peer_book WHERE id = 1`).Scan(&payload)
	if err == nil {
		if err = json.Unmarshal(payload, &out.PeerBook); err != nil {
			return out, fmt.Errorf("corrupt peer book: %w", err)
		}
		cache.peerBook = append([]byte(nil), payload...)
		cache.hasBook = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, fmt.Errorf("read peer book: %w", err)
	}
	err = s.db.QueryRow(`SELECT payload FROM config WHERE id = 1`).Scan(&payload)
	if err == nil {
		if err = json.Unmarshal(payload, &out.Config); err != nil {
			return out, fmt.Errorf("corrupt configuration: %w", err)
		}
		cache.config = append([]byte(nil), payload...)
		cache.hasConfig = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, fmt.Errorf("read configuration: %w", err)
	}
	normalizeLoadedDB(&out)
	if err = validateStoredConfig(out.Config); err != nil {
		return out, fmt.Errorf("invalid stored configuration: %w", err)
	}
	s.cache = cache
	return out, nil
}

func loadJobRows(sqlDB *sql.DB, out *db, cache *storeCache) error {
	rows, err := sqlDB.Query(`SELECT id, position, status, payload FROM jobs ORDER BY position, id`)
	if err != nil {
		return fmt.Errorf("read queue: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, status string
		var position int64
		var payload []byte
		if err = rows.Scan(&key, &position, &status, &payload); err != nil {
			return fmt.Errorf("read queue: %w", err)
		}
		var job Job
		if err = json.Unmarshal(payload, &job); err != nil {
			return fmt.Errorf("corrupt queue entry %q: %w", key, err)
		}
		out.Queue = append(out.Queue, job)
		cache.jobs[key] = jobRow{position: position, status: status, payload: append([]byte(nil), payload...)}
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("read queue: %w", err)
	}
	return nil
}

func loadInboxRows(sqlDB *sql.DB, out *db, cache *storeCache) error {
	rows, err := sqlDB.Query(`SELECT transfer_key, position, path, payload FROM inbox ORDER BY position, transfer_key`)
	if err != nil {
		return fmt.Errorf("read inbox: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, path string
		var position int64
		var payload []byte
		if err = rows.Scan(&key, &position, &path, &payload); err != nil {
			return fmt.Errorf("read inbox: %w", err)
		}
		var item Item
		if err = json.Unmarshal(payload, &item); err != nil {
			return fmt.Errorf("corrupt inbox entry %q: %w", key, err)
		}
		out.Inbox = append(out.Inbox, item)
		cache.inbox[key] = inboxRow{position: position, path: path, payload: append([]byte(nil), payload...)}
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("read inbox: %w", err)
	}
	return nil
}

func loadSimpleMap[T any](sqlDB *sql.DB, table, keyColumn string) (map[string]T, map[string][]byte, error) {
	out := map[string]T{}
	cache := map[string][]byte{}
	rows, err := sqlDB.Query(`SELECT ` + keyColumn + `, payload FROM ` + table)
	if err != nil {
		return out, cache, fmt.Errorf("read %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var payload []byte
		if err = rows.Scan(&key, &payload); err != nil {
			return out, cache, fmt.Errorf("read %s: %w", table, err)
		}
		var value T
		if err = json.Unmarshal(payload, &value); err != nil {
			return out, cache, fmt.Errorf("corrupt %s entry %q: %w", table, key, err)
		}
		out[key] = value
		cache[key] = append([]byte(nil), payload...)
	}
	if err = rows.Err(); err != nil {
		return out, cache, fmt.Errorf("read %s: %w", table, err)
	}
	return out, cache, nil
}

func loadSimpleWatchMap(sqlDB *sql.DB) (map[string]SyncWatch, map[string][]byte, error) {
	return loadSimpleMap[SyncWatch](sqlDB, "watches", "id")
}

// buildStoreCache encodes every row, except those known to be stored already:
// a full inbox or a long history must not slow down each small change.
func buildStoreCache(data db, stored *storeCache) *storeCache {
	c := newStoreCache()
	for pin, blocked := range data.BlockedPeers {
		payload, _ := json.Marshal(blocked)
		c.blockedPeers[pin] = payload
	}
	for name, peer := range data.Peers {
		payload, _ := json.Marshal(peer)
		c.peers[name] = payload
	}
	idCounts := map[string]int{}
	for _, job := range data.Queue {
		if job.ID != "" {
			idCounts[job.ID]++
		}
	}
	for i, job := range data.Queue {
		key := "pos:" + strconv.Itoa(i)
		if job.ID != "" && idCounts[job.ID] == 1 {
			key = "id:" + job.ID
		}
		payload := stored.jobs[key].payload
		// Nothing may edit a complete job: it is not encoded again.
		if job.Status != "complete" || stored.jobs[key].status != "complete" || job.ID == "" {
			payload, _ = json.Marshal(job)
		}
		c.jobs[key] = jobRow{position: int64(i), status: job.Status, payload: payload}
	}
	if len(stored.items) == len(stored.inbox) && slices.Equal(stored.items, data.Inbox) {
		c.inbox, c.items, c.inboxKept = stored.inbox, stored.items, true
	} else {
		c.items = slices.Clone(data.Inbox)
		transferCounts := map[string]int{}
		for _, item := range data.Inbox {
			if item.TransferKey != "" {
				transferCounts[item.TransferKey]++
			}
		}
		for i, item := range data.Inbox {
			key := "pos:" + strconv.Itoa(i)
			if item.TransferKey != "" && transferCounts[item.TransferKey] == 1 {
				key = "item:" + item.TransferKey
			}
			payload, _ := json.Marshal(item)
			c.inbox[key] = inboxRow{position: int64(i), path: item.Path, payload: payload}
		}
	}
	for name, grant := range data.Grants {
		payload, _ := json.Marshal(grant)
		c.grants[name] = payload
	}
	for id, watch := range data.Watches {
		payload, _ := json.Marshal(watch)
		c.watches[id] = payload
	}
	if payload, err := json.Marshal(data.PeerBook); err == nil {
		c.peerBook = payload
		c.hasBook = true
	}
	cfg := cloneConfig(data.Config)
	normalizeConfig(&cfg)
	if payload, err := json.Marshal(cfg); err == nil {
		c.config = payload
		c.hasConfig = true
	}
	return c
}

func (s *sqliteStore) save(data db) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(data)
}

func (s *sqliteStore) saveLocked(data db) error {
	if s.db == nil {
		return errors.New("metadata store closed")
	}
	rows := buildStoreCache(data, s.cache)
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = syncAllTables(tx, s.cache, rows); err != nil {
		return err
	}
	if !bytes.Equal(s.cache.config, rows.config) {
		cfg := cloneConfig(data.Config)
		normalizeConfig(&cfg)
		if err := trimClipboardHistory(context.Background(), tx, cfg.Clipboard, time.Now()); err != nil {
			return err
		}
	}

	if _, err = tx.Exec(`INSERT INTO meta (key, value) VALUES ('initialized', '1') ON CONFLICT(key) DO UPDATE SET value = excluded.value`); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.cache = rows
	return nil
}

func syncAllTables(tx *sql.Tx, old, next *storeCache) error {
	if err := syncSimpleTable(tx, "blocked_peers", "fingerprint", old.blockedPeers, next.blockedPeers); err != nil {
		return err
	}
	if err := syncSimpleTable(tx, "peers", "name", old.peers, next.peers); err != nil {
		return err
	}
	if err := syncJobTable(tx, old.jobs, next.jobs); err != nil {
		return err
	}
	if !next.inboxKept {
		if err := syncInboxTable(tx, old.inbox, next.inbox); err != nil {
			return err
		}
	}
	if err := syncSimpleTable(tx, "grants", "name", old.grants, next.grants); err != nil {
		return err
	}
	if err := syncSimpleTable(tx, "watches", "id", old.watches, next.watches); err != nil {
		return err
	}
	if err := syncSingleton(tx, "peer_book", old.peerBook, old.hasBook, next.peerBook, next.hasBook); err != nil {
		return err
	}
	if err := syncSingleton(tx, "config", old.config, old.hasConfig, next.config, next.hasConfig); err != nil {
		return err
	}
	return nil
}

func syncSimpleTable(tx *sql.Tx, table, keyColumn string, old, next map[string][]byte) error {
	if old == nil {
		old = map[string][]byte{}
	}
	keys := make([]string, 0, len(old))
	for key := range old {
		if _, ok := next[key]; !ok {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE `+keyColumn+` = ?`, key); err != nil {
			return err
		}
	}
	for key, payload := range next {
		if previous, ok := old[key]; ok && bytes.Equal(previous, payload) {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO `+table+` (`+keyColumn+`, payload) VALUES (?, ?) ON CONFLICT(`+keyColumn+`) DO UPDATE SET payload = excluded.payload`, key, payload); err != nil {
			return err
		}
	}
	return nil
}

func syncJobTable(tx *sql.Tx, old, next map[string]jobRow) error {
	for key := range old {
		if _, ok := next[key]; !ok {
			if _, err := tx.Exec(`DELETE FROM jobs WHERE id = ?`, key); err != nil {
				return err
			}
		}
	}
	for key, row := range next {
		if previous, ok := old[key]; ok && previous.position == row.position && previous.status == row.status && bytes.Equal(previous.payload, row.payload) {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO jobs (id, position, status, payload) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET position = excluded.position, status = excluded.status, payload = excluded.payload`, key, row.position, row.status, row.payload); err != nil {
			return err
		}
	}
	return nil
}

func syncInboxTable(tx *sql.Tx, old, next map[string]inboxRow) error {
	for key := range old {
		if _, ok := next[key]; !ok {
			if _, err := tx.Exec(`DELETE FROM inbox WHERE transfer_key = ?`, key); err != nil {
				return err
			}
		}
	}
	for key, row := range next {
		if previous, ok := old[key]; ok && previous.position == row.position && previous.path == row.path && bytes.Equal(previous.payload, row.payload) {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO inbox (transfer_key, position, path, payload) VALUES (?, ?, ?, ?) ON CONFLICT(transfer_key) DO UPDATE SET position = excluded.position, path = excluded.path, payload = excluded.payload`, key, row.position, row.path, row.payload); err != nil {
			return err
		}
	}
	return nil
}

func syncSingleton(tx *sql.Tx, table string, old []byte, hasOld bool, next []byte, hasNext bool) error {
	if !hasNext {
		if hasOld {
			_, err := tx.Exec(`DELETE FROM ` + table + ` WHERE id = 1`)
			return err
		}
		return nil
	}
	if hasOld && bytes.Equal(old, next) {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO `+table+` (id, payload) VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET payload = excluded.payload`, next)
	return err
}
