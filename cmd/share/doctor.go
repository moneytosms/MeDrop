package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"runtime"
	"time"

	"deviceshare/internal/client"
)

const (
	doctorUnavailable  = "unavailable"
	doctorUnrecognized = "unrecognized"
	doctorRecognized   = "recognized"
)

type doctorClipboard struct {
	TextReaderCandidates []string `json:"text_reader_candidates_on_path"`
	AutoSyncConfigured   *bool    `json:"auto_sync_configured,omitempty"`
	AutoSyncPaused       *bool    `json:"auto_sync_paused,omitempty"`
}

type doctorSyncDelete struct {
	SenderFlagSupported       bool   `json:"sender_flag_supported"`
	LocalGrantSnapshot        string `json:"local_grant_snapshot"`
	LocalGrantsAllowingDelete *int   `json:"local_grants_allowing_delete,omitempty"`
}

type doctorReport struct {
	StateDir            string           `json:"state_dir"`
	DaemonReachable     bool             `json:"daemon_reachable"`
	OptionalTools       map[string]bool  `json:"optional_tools"`
	OS                  string           `json:"os"`
	Arch                string           `json:"arch"`
	ConfigSnapshotShape string           `json:"config_snapshot_shape"`
	Clipboard           doctorClipboard  `json:"clipboard"`
	SyncDelete          doctorSyncDelete `json:"sync_delete"`
}

// Report local diagnostics without launching tools, reading a clipboard or
// contacting a remote peer. Only recognized preference flags and counts are shown.
func doctor(ctx context.Context, state string, out io.Writer) error {
	diagnosticCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	report := doctorReport{
		StateDir: state, OptionalTools: map[string]bool{}, OS: runtime.GOOS, Arch: runtime.GOARCH,
		ConfigSnapshotShape: doctorUnavailable,
		SyncDelete:          doctorSyncDelete{SenderFlagSupported: true, LocalGrantSnapshot: doctorUnavailable},
	}
	for _, tool := range []string{"scp", "rsync", "wl-paste", "xclip", "pbpaste", "powershell.exe"} {
		_, err := exec.LookPath(tool)
		report.OptionalTools[tool] = err == nil
	}
	report.Clipboard.TextReaderCandidates = doctorReaderCandidates(runtime.GOOS, os.Getenv("WAYLAND_DISPLAY") != "", os.Getenv("DISPLAY") != "", report.OptionalTools)
	_, err := client.Call(diagnosticCtx, state, "GET", "status", nil)
	report.DaemonReachable = err == nil
	if report.DaemonReachable {
		if raw, err := client.Call(diagnosticCtx, state, "GET", "config", nil); err == nil {
			report.readConfigSnapshot(raw)
		}
		if raw, err := client.Call(diagnosticCtx, state, "GET", "sync/grants", nil); err == nil {
			report.SyncDelete.readGrants(raw)
		}
	}
	return json.NewEncoder(out).Encode(report)
}

func doctorReaderCandidates(goos string, wayland, x11 bool, available map[string]bool) []string {
	candidates := []string{}
	add := func(name string) {
		if available[name] {
			candidates = append(candidates, name)
		}
	}
	switch goos {
	case "darwin":
		add("pbpaste")
	case "windows":
		add("powershell.exe")
	default:
		if wayland {
			add("wl-paste")
		}
		if x11 {
			add("xclip")
		}
	}
	return candidates
}

// Recognize the current snapshot shape, not OS permissions or watcher health.
func (r *doctorReport) readConfigSnapshot(raw json.RawMessage) {
	r.ConfigSnapshotShape = doctorUnrecognized
	var config struct {
		Receiving *struct {
			ConflictPolicy string `json:"conflict_policy"`
		} `json:"receiving"`
		PerPeer   map[string]json.RawMessage `json:"per_peer"`
		Clipboard *struct {
			AutoSync *bool `json:"auto_sync"`
			Paused   *bool `json:"paused"`
		} `json:"clipboard"`
	}
	if json.Unmarshal(raw, &config) != nil || config.Receiving == nil || config.PerPeer == nil || config.Clipboard == nil || config.Clipboard.AutoSync == nil || config.Clipboard.Paused == nil {
		return
	}
	switch config.Receiving.ConflictPolicy {
	case "reject", "rename", "skip", "replace", "compare":
		r.ConfigSnapshotShape = doctorRecognized
		r.Clipboard.AutoSyncConfigured = config.Clipboard.AutoSync
		r.Clipboard.AutoSyncPaused = config.Clipboard.Paused
	}
}

// Count only local opt-in grants, without asserting remote delete support.
func (d *doctorSyncDelete) readGrants(raw json.RawMessage) {
	d.LocalGrantSnapshot = doctorUnrecognized
	var grants []struct {
		Name        string `json:"name"`
		AllowDelete bool   `json:"allow_delete"`
	}
	if json.Unmarshal(raw, &grants) != nil || grants == nil {
		return
	}
	allowed := 0
	for _, grant := range grants {
		if grant.Name == "" {
			return
		}
		if grant.AllowDelete {
			allowed++
		}
	}
	d.LocalGrantSnapshot = doctorRecognized
	d.LocalGrantsAllowingDelete = &allowed
}
