package core

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	defaultClipboardPayload    = 64 << 10
	maxClipboardPayload        = 8 << 20
	defaultClipboardHistory    = 20
	maxClipboardHistory        = 200
	defaultClipboardHistoryTTL = 24 * 60 * 60
	minClipboardHistoryTTL     = 60
	maxClipboardHistoryTTL     = 30 * defaultClipboardHistoryTTL
	maxClipboardExcludedApps   = 32
	maxClipboardAppLabelBytes  = 128
)

// ClipboardSettings is local policy only. Recording these preferences does
// not start a clipboard watcher, grant a peer permission, or store payloads.
type ClipboardSettings struct {
	AutoTargetPeer        string   `json:"auto_target_peer,omitempty"`
	AutoTargetFingerprint string   `json:"auto_target_fingerprint,omitempty"`
	AutoSync              bool     `json:"auto_sync"`
	SyncImages            bool     `json:"sync_images"`
	SyncHTML              bool     `json:"sync_html"`
	SyncFileRefs          bool     `json:"sync_file_refs"`
	MaxPayloadBytes       int      `json:"max_payload_bytes"`
	HistoryEnabled        bool     `json:"history_enabled"`
	HistoryLimit          int      `json:"history_limit"`
	HistoryTTLSeconds     int      `json:"history_ttl_seconds"`
	ExcludedApps          []string `json:"excluded_apps"`
	Paused                bool     `json:"paused"`
}

// Older configuration rows have no clipboard object. A zero in a loaded
// numeric field is treated as missing; an explicit zero in a patch is rejected.
func normalizeClipboardConfig(c *ClipboardSettings) {
	if c.MaxPayloadBytes == 0 {
		c.MaxPayloadBytes = defaultClipboardPayload
	}
	if c.HistoryLimit == 0 {
		c.HistoryLimit = defaultClipboardHistory
	}
	if c.HistoryTTLSeconds == 0 {
		c.HistoryTTLSeconds = defaultClipboardHistoryTTL
	}
	if c.ExcludedApps == nil {
		c.ExcludedApps = []string{}
	}
}

func validateClipboardConfig(c ClipboardSettings) error {
	if c.MaxPayloadBytes < 1 || c.MaxPayloadBytes > maxClipboardPayload {
		return errors.New("clipboard max_payload_bytes must be between 1 and 8388608")
	}
	if c.HistoryLimit < 1 || c.HistoryLimit > maxClipboardHistory {
		return errors.New("clipboard history_limit must be between 1 and 200")
	}
	if c.HistoryTTLSeconds < minClipboardHistoryTTL || c.HistoryTTLSeconds > maxClipboardHistoryTTL {
		return errors.New("clipboard history_ttl_seconds must be between 60 and 2592000")
	}
	if len(c.ExcludedApps) > maxClipboardExcludedApps {
		return errors.New("clipboard excluded_apps supports at most 32 entries")
	}
	seen := make(map[string]bool, len(c.ExcludedApps))
	for _, app := range c.ExcludedApps {
		if app == "" || len(app) > maxClipboardAppLabelBytes || !utf8.ValidString(app) || strings.TrimSpace(app) != app || strings.ContainsFunc(app, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
		}) {
			return errors.New("clipboard excluded_apps contains an invalid app label")
		}
		key := strings.ToLower(app)
		if seen[key] {
			return errors.New("clipboard excluded_apps contains a duplicate app label")
		}
		seen[key] = true
	}
	if c.AutoTargetPeer != "" || c.AutoTargetFingerprint != "" {
		if validConfigPeerName(c.AutoTargetPeer) != nil || !validClipboardAutoPin(c.AutoTargetFingerprint) {
			return errors.New("clipboard auto-target requires a peer and full fingerprint")
		}
	}
	return nil
}

type clipboardConfigPatch struct {
	AutoSync          *bool     `json:"auto_sync"`
	SyncImages        *bool     `json:"sync_images"`
	SyncHTML          *bool     `json:"sync_html"`
	SyncFileRefs      *bool     `json:"sync_file_refs"`
	MaxPayloadBytes   *int      `json:"max_payload_bytes"`
	HistoryEnabled    *bool     `json:"history_enabled"`
	HistoryLimit      *int      `json:"history_limit"`
	HistoryTTLSeconds *int      `json:"history_ttl_seconds"`
	ExcludedApps      *[]string `json:"excluded_apps"`
	Paused            *bool     `json:"paused"`
}

func (p clipboardConfigPatch) apply(c *ClipboardSettings) {
	for _, f := range []struct{ to, from *bool }{
		{&c.AutoSync, p.AutoSync}, {&c.SyncImages, p.SyncImages}, {&c.SyncHTML, p.SyncHTML},
		{&c.SyncFileRefs, p.SyncFileRefs}, {&c.HistoryEnabled, p.HistoryEnabled}, {&c.Paused, p.Paused},
	} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	for _, f := range []struct{ to, from *int }{
		{&c.MaxPayloadBytes, p.MaxPayloadBytes}, {&c.HistoryLimit, p.HistoryLimit}, {&c.HistoryTTLSeconds, p.HistoryTTLSeconds},
	} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if p.ExcludedApps != nil {
		c.ExcludedApps = append([]string{}, (*p.ExcludedApps)...)
	}
}
