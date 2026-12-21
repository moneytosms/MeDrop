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
		if r.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("unexpected diagnostics request: %s %s", r.Method, r.URL.Path)
		}
		var fixture string
		if r.URL.Path != "/v1/clipboard/auto" && r.Method != http.MethodGet {
			t.Errorf("non-read request on %s: %s", r.URL.Path, r.Method)
		}
		switch r.URL.Path {
		case "/v1/status":
			fixture = `{}`
		case "/v1/config":
			fixture = `{"receiving":{"conflict_policy":"reject","default_dir":"` + secret + `"},"per_peer":{},"clipboard":{"auto_sync":true,"paused":false}}`
		case "/v1/clipboard/auto":
			const action = `{"action":"status"}`
			body, err := io.ReadAll(io.LimitReader(r.Body, int64(len(action)+2)))
			if err != nil || r.Method != http.MethodPost || strings.TrimSpace(string(body)) != action {
				t.Errorf("unexpected runtime probe: method=%s body=%q err=%v", r.Method, body, err)
			}
			fixture = `{"runtime":"not_implemented","runtime_reason":"source_provenance_unavailable","peer":"` + secret + `","fingerprint":"` + secret + `"}`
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
	if got.Clipboard.AutoSyncRuntime != "not_implemented" || got.Clipboard.AutoSyncRuntimeReason != "source_provenance_unavailable" {
		t.Fatal("saved preferences were not separated from actual runtime")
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
	if got.DaemonReachable || got.ConfigSnapshotShape != doctorUnavailable || got.Clipboard.AutoSyncConfigured != nil || got.Clipboard.AutoSyncRuntime != "unknown" || got.Clipboard.AutoSyncRuntimeReason != "" || got.SyncDelete.LocalGrantsAllowingDelete != nil {
		t.Fatal("offline daemon reported as known")
	}
}

func TestDoctorUnknownClipboardRuntime(t *testing.T) {
	for _, tc := range []struct {
		name  string
		code  int
		reply string
	}{
		{"older daemon", http.StatusNotFound, "private response details"},
		{"no runtime", http.StatusOK, `{"auto_sync":true,"paused":false}`},
		{"unknown values", http.StatusOK, `{"runtime":"private response details","runtime_reason":"source_provenance_unavailable"}`},
		{"malformed", http.StatusOK, `{"runtime":"not_implemented"`},
		{"oversized", http.StatusOK, `{"runtime":"not_implemented","unexpected":"` + strings.Repeat("x", 4096) + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/clipboard/auto" {
					w.WriteHeader(tc.code)
					_, _ = io.WriteString(w, tc.reply)
					return
				}
				_, _ = io.WriteString(w, "{}")
			}))
			defer s.Close()
			var out bytes.Buffer
			if err := doctor(t.Context(), transferTestState(t, s), &out); err != nil {
				t.Fatal(err)
			}
			var report doctorReport
			if err := json.Unmarshal(out.Bytes(), &report); err != nil || !report.DaemonReachable || report.Clipboard.AutoSyncRuntime != "unknown" ||
				report.Clipboard.AutoSyncRuntimeReason != "" || strings.Contains(out.String(), "private response details") {
				t.Fatalf("wrong fallback: %v %s", err, out.String())
			}
		})
	}
}
