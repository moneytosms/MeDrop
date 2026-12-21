package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorReadOnlyDiagnostics(t *testing.T) {
	const secret = "fixture-token-or-private-path"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("unexpected diagnostics request: %s %s", r.Method, r.URL.Path)
		}
		var fixture string
		switch r.URL.Path {
		case "/v1/status":
			fixture = `{}`
		case "/v1/config":
			fixture = `{"receiving":{"conflict_policy":"reject","default_dir":"` + secret + `"},"per_peer":{},"clipboard":{"auto_sync":true,"paused":false}}`
		case "/v1/sync/grants":
			fixture = `[{"name":"docs","root":"` + secret + `","allow_delete":true},{"name":"photos"}]`
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, fixture)
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": secret} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if err := doctor(t.Context(), state, &b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), secret) {
		t.Fatal("diagnostics leaked a private config value")
	}
	var got doctorReport
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.DaemonReachable || got.StateDir != state || got.OS == "" || got.Arch == "" || len(got.OptionalTools) != 6 {
		t.Fatal("legacy fields changed")
	}
	if got.ConfigSnapshotShape != doctorRecognized || got.Clipboard.AutoSyncConfigured == nil || !*got.Clipboard.AutoSyncConfigured || got.Clipboard.AutoSyncPaused == nil || *got.Clipboard.AutoSyncPaused {
		t.Fatal("unexpected preferences")
	}
	if !got.SyncDelete.SenderFlagSupported || got.SyncDelete.LocalGrantSnapshot != doctorRecognized || got.SyncDelete.LocalGrantsAllowingDelete == nil || *got.SyncDelete.LocalGrantsAllowingDelete != 1 {
		t.Fatal("unexpected grant report")
	}
	b.Reset()
	if err := doctor(t.Context(), t.TempDir(), &b); err != nil {
		t.Fatal(err)
	}
	got = doctorReport{}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.DaemonReachable || got.ConfigSnapshotShape != doctorUnavailable || got.Clipboard.AutoSyncConfigured != nil || got.SyncDelete.LocalGrantsAllowingDelete != nil {
		t.Fatal("offline daemon reported as known")
	}
}
