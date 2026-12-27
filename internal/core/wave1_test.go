package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStoreFreshPersistAndReopen(t *testing.T) {
	dir := t.TempDir()
	receiving := filepath.Join(dir, "receive")
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := st.load()
	if err != nil {
		t.Fatal(err)
	}
	data.Peers["B"] = Peer{Name: "B", Fingerprint: "fp-b", Address: "127.0.0.1:1", Endpoints: []string{"127.0.0.1:2"}}
	data.Queue = []Job{{ID: "job1", Peer: "B", Kind: "text", Status: "queued", Text: "hello"}}
	data.Inbox = []Item{{TransferKey: "tk1", Path: "inbox/x", Name: "x.txt", Digest: "digest", Size: 5, Kind: "file"}}
	data.Grants["docs"] = SyncGrant{Name: "docs", Peer: "A", Root: "/tmp/docs", Revision: "r1"}
	data.Watches["w1"] = SyncWatch{ID: "w1", Peer: "B", Grant: "docs"}
	data.PeerBook.Favorites["B"] = "favorite"
	data.Config = DaemonConfig{
		Receiving: ReceivingSettings{ConflictPolicy: "rename", PreserveTimes: true},
		PerPeer:   map[string]PeerReceiving{"B": {ReceivingDir: receiving}},
	}
	if err := st.save(data); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Peers["B"].Fingerprint != "fp-b" || len(got.Peers["B"].Endpoints) != 1 {
		t.Fatalf("peer not persisted: %+v", got.Peers)
	}
	if len(got.Queue) != 1 || got.Queue[0].ID != "job1" || got.Queue[0].Status != "queued" {
		t.Fatalf("queue not persisted: %+v", got.Queue)
	}
	if len(got.Inbox) != 1 || got.Inbox[0].TransferKey != "tk1" || got.Inbox[0].Size != 5 {
		t.Fatalf("inbox not persisted: %+v", got.Inbox)
	}
	if got.Grants["docs"].Revision != "r1" || got.Watches["w1"].Grant != "docs" {
		t.Fatalf("sync state not persisted: %+v %+v", got.Grants, got.Watches)
	}
	if got.PeerBook.Favorites["B"] != "favorite" {
		t.Fatalf("peer book not persisted: %+v", got.PeerBook)
	}
	if got.Config.Receiving.ConflictPolicy != "rename" || !got.Config.Receiving.PreserveTimes || got.Config.PerPeer["B"].ReceivingDir != receiving {
		t.Fatalf("config not persisted: %+v", got.Config)
	}
	info, err := os.Stat(filepath.Join(dir, metadataDBName))
	if err != nil {
		t.Fatal(err)
	}
	// Windows FileMode does not expose ACLs. Keep the POSIX mode check on Unix.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatalf("metadata database is not owner-only: %v", info.Mode().Perm())
	}
}

func TestStoreMigratesLegacyJSONOnce(t *testing.T) {
	dir := t.TempDir()
	legacy := db{
		Peers: map[string]Peer{"B": {Name: "B", Fingerprint: "fp-b", Address: "127.0.0.1:1"}},
		Queue: []Job{{ID: "job1", Peer: "B", Kind: "text", Status: "queued", Text: "hello"}},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(dir, metadataLegacyName)
	if err := os.WriteFile(legacyPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy file was not moved after migration: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, metadataLegacyBackupName)); err != nil {
		t.Fatalf("legacy backup missing: %v", err)
	}
	got, err := st.load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Peers["B"].Fingerprint != "fp-b" || len(got.Queue) != 1 || got.Queue[0].Text != "hello" {
		t.Fatalf("legacy data not imported: %+v", got)
	}
	// Reopening must not re-import or duplicate state.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err = st.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Queue) != 1 || got.Peers["B"].Fingerprint != "fp-b" {
		t.Fatalf("reopen lost migrated data: %+v", got)
	}
}

func TestStoreRejectsCorruptLegacyJSON(t *testing.T) {
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, metadataLegacyName)
	if err := os.WriteFile(legacyPath, []byte(`{"peers":`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openStore(dir); err == nil {
		t.Fatal("corrupt legacy metadata was migrated")
	}
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("corrupt legacy file was removed: %v", err)
	}
}

type fakeKeychain struct {
	values  map[string]string
	failSet bool
}

func (f *fakeKeychain) key(service, account string) string { return service + "\x00" + account }

func (f *fakeKeychain) Get(service, account string) (string, error) {
	if f.values == nil {
		return "", errKeyNotFound
	}
	value, ok := f.values[f.key(service, account)]
	if !ok {
		return "", errKeyNotFound
	}
	return value, nil
}

func (f *fakeKeychain) Set(service, account, secret string) error {
	if f.failSet {
		return errors.New("keychain unavailable")
	}
	if f.values == nil {
		f.values = map[string]string{}
	}
	f.values[f.key(service, account)] = secret
	return nil
}

func (f *fakeKeychain) Delete(service, account string) error {
	if f.values != nil {
		delete(f.values, f.key(service, account))
	}
	return nil
}

func TestIdentityKeychainPersistAndReload(t *testing.T) {
	dir := t.TempDir()
	kc := &fakeKeychain{}
	first, err := loadIdentity(dir, kc)
	if err != nil {
		t.Fatal(err)
	}
	fp := fingerprint(first.Certificate[0])
	if _, err := os.Stat(filepath.Join(dir, identityKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("private key file created when keychain worked: %v", err)
	}
	if got, err := kc.Get(identityKeychainService, keychainAccount(fp)); err != nil || got == "" {
		t.Fatalf("key not stored in keychain: %q %v", got, err)
	}
	second, err := loadIdentity(dir, kc)
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint(second.Certificate[0]) != fp {
		t.Fatal("identity fingerprint changed on reload")
	}
}

func TestIdentityFileFallbackAndMissingKeyRecovery(t *testing.T) {
	dir := t.TempDir()
	first, err := loadIdentity(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	fp := fingerprint(first.Certificate[0])
	info, err := os.Stat(filepath.Join(dir, identityKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || !observedModeMatches(info.Mode(), 0600) {
		t.Fatalf("private key file mode: %v", info.Mode())
	}
	second, err := loadIdentity(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint(second.Certificate[0]) != fp {
		t.Fatal("identity fingerprint changed on reload")
	}
	if err := os.Remove(filepath.Join(dir, identityKeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := loadIdentity(dir, nil); err == nil {
		t.Fatal("missing key silently generated a new identity")
	}
	if _, err := os.Stat(filepath.Join(dir, identityKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("missing key recovery wrote a new key: %v", err)
	}
}

func TestIdentityLegacyMigration(t *testing.T) {
	src := t.TempDir()
	first, err := loadIdentity(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	fp := fingerprint(first.Certificate[0])
	certPEM, err := os.ReadFile(filepath.Join(src, identityCertFile))
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(src, identityKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, identityLegacyFile), append(certPEM, keyPEM...), 0600); err != nil {
		t.Fatal(err)
	}
	kc := &fakeKeychain{}
	got, err := loadIdentity(dir, kc)
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint(got.Certificate[0]) != fp {
		t.Fatal("legacy migration changed fingerprint")
	}
	if _, err := os.Stat(filepath.Join(dir, identityLegacyFile)); !os.IsNotExist(err) {
		t.Fatalf("legacy identity file not removed after migration: %v", err)
	}
	if _, err := kc.Get(identityKeychainService, keychainAccount(fp)); err != nil {
		t.Fatalf("migrated key missing from keychain: %v", err)
	}
}

func TestConfigControlRoutesAndValidation(t *testing.T) {
	dir := t.TempDir()
	stateRoot, err := canonicalTempDirLike(dir)
	if err != nil {
		t.Fatal(err)
	}
	receive, err := canonicalTempDirLike(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := openStore(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d := &daemon{dir: stateRoot, store: st}
	do := func(method, body string) (int, string) {
		r := httptest.NewRequest(method, "http://local/v1/config", strings.NewReader(body))
		w := httptest.NewRecorder()
		d.controlConfig(w, r)
		return w.Code, w.Body.String()
	}
	code, body := do("GET", "")
	if code != 200 {
		t.Fatalf("GET config: %d %s", code, body)
	}
	var cfg DaemonConfig
	if err := json.Unmarshal([]byte(body), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Receiving.ConflictPolicy != "reject" {
		t.Fatalf("default policy: %+v", cfg)
	}
	code, body = do("POST", `{"receiving":{"conflict_policy":"rename","default_dir":"`+jsonEscape(receive)+`","preserve_times":true,"preserve_permissions":true},"per_peer":{"B":{"receiving_dir":"`+jsonEscape(receive)+`"}}}`)
	if code != 200 {
		t.Fatalf("POST config: %d %s", code, body)
	}
	code, body = do("GET", "")
	if code != 200 || !strings.Contains(body, `"conflict_policy":"rename"`) {
		t.Fatalf("updated config not returned: %d %s", code, body)
	}
	// A restart must see the persisted configuration.
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	st2, err := openStore(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	loaded, err := st2.load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Config.Receiving.ConflictPolicy != "rename" || loaded.Config.PerPeer["B"].ReceivingDir != receive {
		t.Fatalf("config not persisted: %+v", loaded.Config)
	}

	bad := []string{
		`{"receiving":{"conflict_policy":"overwrite"}}`,
		`{"receiving":{"default_dir":"relative/path"}}`,
		`{"receiving":{"default_dir":"` + jsonEscape(stateRoot) + `"}}`,
		`{"receiving":{"default_dir":"` + jsonEscape(filepath.Join(receive, "missing")) + `"}}`,
		`{"per_peer":{"Bad\u0000Name":{"receiving_dir":"` + jsonEscape(receive) + `"}}}`,
	}
	for _, body := range bad {
		if code, out := do("POST", body); code != 400 {
			t.Errorf("invalid config accepted %s: %d %s", body, code, out)
		}
	}
	// A symlinked directory must be rejected.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(receive, link); err != nil {
		t.Skip(err)
	}
	if code, out := do("POST", `{"receiving":{"default_dir":"`+jsonEscape(link)+`"}}`); code != 400 {
		t.Fatalf("symlink receiving dir accepted: %d %s", code, out)
	}
}

func canonicalTempDirLike(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if canon, err := filepath.EvalSymlinks(abs); err == nil {
		return canon, nil
	}
	return abs, nil
}

func jsonEscape(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

func TestPublishReceivedConflictPolicies(t *testing.T) {
	digest := func(b []byte) []byte {
		h := sha256.Sum256(b)
		return h[:]
	}
	setup := func(t *testing.T, existing string) (*os.Root, string, string) {
		t.Helper()
		dir := t.TempDir()
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		if existing != "" {
			if err := os.WriteFile(filepath.Join(dir, "doc.txt"), []byte(existing), 0600); err != nil {
				t.Fatal(err)
			}
		}
		tmp := ".device-share-tmp"
		if err := os.WriteFile(filepath.Join(dir, tmp), []byte("incoming"), 0600); err != nil {
			t.Fatal(err)
		}
		return root, dir, tmp
	}

	// Default reject never overwrites.
	root, dir, tmp := setup(t, "existing")
	if _, err := publishReceived(root, tmp, "doc.txt", "reject", digest([]byte("incoming")), 8); !errors.Is(err, errReceiveConflict) {
		t.Fatalf("reject: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "doc.txt")); string(got) != "existing" {
		t.Fatalf("reject overwrote destination: %q", got)
	}

	// Rename creates a non-colliding name.
	root, dir, tmp = setup(t, "existing")
	out, err := publishReceived(root, tmp, "doc.txt", "rename", digest([]byte("incoming")), 8)
	if err != nil || out.result != "renamed" || out.storedName == "doc.txt" {
		t.Fatalf("rename: %+v %v", out, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, out.storedRel)); string(got) != "incoming" {
		t.Fatalf("renamed file missing: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "doc.txt")); string(got) != "existing" {
		t.Fatalf("rename overwrote destination: %q", got)
	}

	// Skip leaves destination alone and reports skipped.
	root, dir, tmp = setup(t, "existing")
	out, err = publishReceived(root, tmp, "doc.txt", "skip", digest([]byte("incoming")), 8)
	if err != nil || out.result != "skipped" {
		t.Fatalf("skip: %+v %v", out, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "doc.txt")); string(got) != "existing" {
		t.Fatalf("skip changed destination: %q", got)
	}

	// Compare with identical content reports present.
	root, dir, tmp = setup(t, "incoming")
	out, err = publishReceived(root, tmp, "doc.txt", "compare", digest([]byte("incoming")), 8)
	if err != nil || out.result != "present" {
		t.Fatalf("compare equal: %+v %v", out, err)
	}
	// Compare with different content renames instead of overwriting.
	root, dir, tmp = setup(t, "existing")
	out, err = publishReceived(root, tmp, "doc.txt", "compare", digest([]byte("incoming")), 8)
	if err != nil || out.result != "renamed" {
		t.Fatalf("compare different: %+v %v", out, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "doc.txt")); string(got) != "existing" {
		t.Fatalf("compare overwrote destination: %q", got)
	}

	// Replace only when explicitly configured, and never follows symlinks.
	root, dir, tmp = setup(t, "existing")
	out, err = publishReceived(root, tmp, "doc.txt", "replace", digest([]byte("incoming")), 8)
	if receiveReplaceSupported {
		if err != nil || out.result != "replaced" {
			t.Fatalf("replace: %+v %v", out, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "doc.txt")); string(got) != "incoming" {
			t.Fatalf("replace did not replace: %q", got)
		}
		if out.backupRel == "" {
			t.Fatal("replace created no backup")
		}
	} else {
		if !errors.Is(err, errReceiveConflict) {
			t.Fatalf("unsupported replacement did not fail closed: %+v %v", out, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "doc.txt")); string(got) != "existing" {
			t.Fatalf("unsupported replacement changed the destination: %q", got)
		}
	}
	root, dir, tmp = setup(t, "")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "doc.txt")); err != nil {
		t.Skip(err)
	}
	if _, err := publishReceived(root, tmp, "doc.txt", "replace", digest([]byte("incoming")), 8); !errors.Is(err, errReceiveConflict) {
		t.Fatalf("replace followed symlink: %v", err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "secret" {
		t.Fatalf("outside file changed: %q", got)
	}
}

func TestReceiveMetadataParsingAndApply(t *testing.T) {
	r := httptest.NewRequest("PUT", "/peer/v1/x", bytes.NewReader(nil))
	r.Header.Set("X-Mtime", "1700000000000000000")
	r.Header.Set("X-Mode", "755")
	meta, err := parseReceiveMetadata(r)
	if err != nil {
		t.Fatal(err)
	}
	if !meta.hasMtime || !meta.hasMode {
		t.Fatalf("metadata not parsed: %+v", meta)
	}
	settings := receiveSettings{preserveTimes: true, preservePermissions: true}
	if got := effectiveReceiveMode(meta, settings); got != 0755 {
		t.Fatalf("unsafe permission bits preserved: %o", got)
	}
	if got := effectiveReceiveMode(meta, receiveSettings{}); got != 0600 {
		t.Fatalf("default receive mode: %o", got)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := root.OpenFile("f", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	// Start read-only, so applying descriptor metadata changes an observable
	// bit on Windows too. Retain the original handle as in the receive path.
	if err := f.Chmod(0400); err != nil {
		t.Fatal(err)
	}
	if err := applyStagedMetadata(&flushGroup{}, root, "f", f, meta, settings); err != nil {
		t.Fatal(err)
	}
	info, err := root.Stat("f")
	if err != nil {
		t.Fatal(err)
	}
	if !observedModeMatches(info.Mode(), 0755) {
		t.Fatalf("mode not applied: %o", info.Mode().Perm())
	}
	want := time.Unix(0, 1700000000000000000).UTC()
	if !info.ModTime().Equal(want) {
		t.Fatalf("mtime not applied: %v != %v", info.ModTime(), want)
	}
	for _, raw := range []string{"-1", "abc", "999999999999999999999"} {
		bad := httptest.NewRequest("PUT", "/", nil)
		bad.Header.Set("X-Mtime", raw)
		if _, err := parseReceiveMetadata(bad); err == nil {
			t.Errorf("accepted mtime %q", raw)
		}
	}
	for _, raw := range []string{"4755", "6755", "1755"} {
		bad := httptest.NewRequest("PUT", "/", nil)
		bad.Header.Set("X-Mode", raw)
		if _, err := parseReceiveMetadata(bad); err == nil {
			t.Errorf("accepted mode %q", raw)
		}
	}
	_ = http.StatusOK
}
