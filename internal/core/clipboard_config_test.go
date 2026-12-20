package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestClipboardConfigControlDefaultsAndAtomicPatch(t *testing.T) {
	a, _ := startDaemonPair(t)
	get := func() (DaemonConfig, []byte) {
		t.Helper()
		code, body := callControl(a, http.MethodGet, "/v1/config", nil)
		var cfg DaemonConfig
		if code != 200 || json.Unmarshal(body, &cfg) != nil {
			t.Fatalf("get config: %d %q", code, body)
		}
		return cfg, body
	}
	cfg, _ := get()
	if got := cfg.Clipboard; !reflect.DeepEqual(got, ClipboardSettings{
		MaxPayloadBytes: 65536, HistoryLimit: 20, HistoryTTLSeconds: 86400, ExcludedApps: []string{},
	}) {
		t.Fatalf("unsafe or missing defaults: %+v", got)
	}
	unauth := *a
	unauth.token = ""
	if code, _ := callControl(&unauth, http.MethodPost, "/v1/config", []byte(`{"clipboard":{"auto_sync":true}}`)); code != 403 {
		t.Fatalf("unauthenticated update: %d", code)
	}
	postRaw := func(payload string, want int) {
		t.Helper()
		if code, body := callControl(a, http.MethodPost, "/v1/config", []byte(payload)); code != want {
			t.Fatalf("post config: %d %q, want %d", code, body, want)
		}
	}
	postRaw(`{"clipboard":{"auto_sync":true,"sync_html":true,"history_limit":40,"excluded_apps":["com.example.vault"]},"receiving":{"conflict_policy":"skip"}}`, 200)
	postRaw(`{"clipboard":{"paused":true,"history_enabled":true}}`, 200)
	cfg, before := get()
	if !cfg.Clipboard.AutoSync || !cfg.Clipboard.SyncHTML || !cfg.Clipboard.Paused || !cfg.Clipboard.HistoryEnabled ||
		cfg.Clipboard.HistoryLimit != 40 || !reflect.DeepEqual(cfg.Clipboard.ExcludedApps, []string{"com.example.vault"}) ||
		cfg.Receiving.ConflictPolicy != "skip" {
		t.Fatalf("partial patch lost settings: %+v", cfg)
	}
	for _, change := range []string{
		`"max_payload_bytes":0`, `"max_payload_bytes":8388609`, `"history_limit":201`,
		`"history_ttl_seconds":59`, `"history_ttl_seconds":2592001`, `"paused":"yes"`,
		`"excluded_apps":["com.example.vault","COM.EXAMPLE.VAULT"]`, `"excluded_apps":[" bad"]`,
		`"excluded_apps":["hidden\u202e"]`, `"excluded_apps":["` + strings.Repeat("a", 129) + `"]`,
		`"unknown_option":true`,
	} {
		postRaw(`{"receiving":{"conflict_policy":"reject"},"clipboard":{"sync_images":true,`+change+`}}`, 400)
		if _, after := get(); !bytes.Equal(before, after) {
			t.Fatalf("rejected request changed live config for %s", change)
		}
	}
	postRaw(`{"clipboard":{"excluded_apps":[],"auto_sync":false,"history_enabled":false}}`, 200)
	cfg, _ = get()
	if cfg.Clipboard.ExcludedApps == nil || len(cfg.Clipboard.ExcludedApps) != 0 || cfg.Clipboard.AutoSync || cfg.Clipboard.HistoryEnabled {
		t.Fatal("could not explicitly clear or disable clipboard preferences")
	}
}

func TestClipboardConfigExistingSQLiteRowAndReopen(t *testing.T) {
	dir := t.TempDir()
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.save(db{}); err != nil {
		t.Fatal(err)
	}
	old := `{"receiving":{"conflict_policy":"rename"},"per_peer":{}}`
	if _, err := st.db.Exec(`INSERT OR REPLACE INTO config (id,payload) VALUES (1,?)`, []byte(old)); err != nil {
		t.Fatal(err)
	}
	data, err := st.load()
	if err != nil || data.Config.Clipboard.MaxPayloadBytes != 65536 || data.Config.Receiving.ConflictPolicy != "rename" {
		t.Fatalf("Wave 1 configuration not preserved: %+v, %v", data.Config, err)
	}
	d := &daemon{dir: dir, store: st, data: data}
	res := httptest.NewRecorder()
	d.controlConfig(res, httptest.NewRequest(http.MethodPost, "/v1/config", strings.NewReader(
		`{"clipboard":{"max_payload_bytes":8388608,"history_ttl_seconds":2592000,"excluded_apps":["vault"],"paused":true}}`,
	)))
	if res.Code != 200 {
		t.Fatalf("save config: %d %s", res.Code, res.Body.String())
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	persisted, err := reopened.load()
	if err != nil || !reflect.DeepEqual(persisted.Config, d.data.Config) {
		t.Fatalf("reopen changed configuration: %+v, %v", persisted.Config, err)
	}
}
