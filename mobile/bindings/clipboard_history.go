package bindings

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

const historyEntryCap = 200

var errHistoryUnavailable = errors.New("clipboard history unavailable")
var errHistoryUnconfirmed = errors.New("clipboard history change not confirmed; reload before retrying")

type historyEntry struct {
	ID       string    `json:"id"`
	Format   string    `json:"format"`
	Size     int64     `json:"size"`
	Digest   string    `json:"digest"`
	Peer     string    `json:"peer"`
	Received time.Time `json:"received"`
	Preview  string    `json:"preview,omitempty"`
	Width    int       `json:"width,omitempty"`
	Height   int       `json:"height,omitempty"`
}
type historyView struct {
	Enabled *bool          `json:"enabled"`
	Entries []historyEntry `json:"entries"`
}
type historySettings struct {
	Enabled bool  `json:"history_enabled"`
	Limit   int64 `json:"history_limit"`
	TTL     int64 `json:"history_ttl_seconds"`
}

func historyID(id string) bool {
	return len(id) >= 16 && len(id) <= 80 && !strings.ContainsFunc(id, func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7') })
}
func historyDigest(digest string) bool {
	if len(digest) != 64 || strings.ToLower(digest) != digest {
		return false
	}
	_, e := hex.DecodeString(digest)
	return e == nil
}
func historyEntryValid(row historyEntry) bool {
	if !historyID(row.ID) || !historyDigest(row.Digest) || row.Peer == "" || len(row.Peer) > 100 || !utf8.ValidString(row.Peer) || row.Size <= 0 || row.Received.IsZero() ||
		!utf8.ValidString(row.Preview) || utf8.RuneCountInString(row.Preview) > 160 ||
		strings.ContainsFunc(row.Preview, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }) {
		return false
	}
	switch row.Format {
	case "png":
		return row.Size <= clipboard.MaxPNGBytes && row.Preview == "" && row.Width > 0 && row.Height > 0 && row.Width <= clipboard.MaxPNGDimension && row.Height <= clipboard.MaxPNGDimension && row.Width*row.Height <= clipboard.MaxPNGPixels
	case "url":
		return row.Size <= 2048 && row.Width == 0 && row.Height == 0
	case "text", "html":
		return row.Size <= clipboard.MaxTextBytes && row.Width == 0 && row.Height == 0
	default:
		return false
	}
}
func decodeHistoryView(raw []byte) (historyView, error) {
	var v historyView
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !utf8.Valid(raw) || d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF || v.Enabled == nil || v.Entries == nil || len(v.Entries) > historyEntryCap || !(*v.Enabled) && len(v.Entries) != 0 {
		return historyView{}, errHistoryUnavailable
	}
	seen := map[string]bool{}
	for _, row := range v.Entries {
		if !historyEntryValid(row) || seen[row.ID] {
			return historyView{}, errHistoryUnavailable
		}
		seen[row.ID] = true
	}
	return v, nil
}
func historySettingsValid(s historySettings) bool {
	return s.Limit >= 1 && s.Limit <= historyEntryCap && s.TTL >= 60 && s.TTL <= 30*24*60*60
}
func decodeHistorySettings(raw []byte) (historySettings, error) {
	var w struct {
		Clipboard struct {
			Enabled *bool  `json:"history_enabled"`
			Limit   *int64 `json:"history_limit"`
			TTL     *int64 `json:"history_ttl_seconds"`
		} `json:"clipboard"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &w) != nil || w.Clipboard.Enabled == nil || w.Clipboard.Limit == nil || w.Clipboard.TTL == nil {
		return historySettings{}, errHistoryUnavailable
	}
	s := historySettings{*w.Clipboard.Enabled, *w.Clipboard.Limit, *w.Clipboard.TTL}
	if !historySettingsValid(s) {
		return historySettings{}, errHistoryUnavailable
	}
	return s, nil
}
func (s *Session) historyAvailable() bool { return s != nil && s.ctx != nil && s.ctx.Err() == nil }
func (s *Session) readClipboardHistory() (historyView, error) {
	if !s.historyAvailable() {
		return historyView{}, errHistoryUnavailable
	}
	raw, e := s.callResponse(s.ctx, http.MethodGet, "clipboard/history", "", 512<<10, 8*time.Second)
	if e != nil {
		return historyView{}, errHistoryUnavailable
	}
	return decodeHistoryView(raw)
}
func (s *Session) readHistorySettings() (historySettings, error) {
	if !s.historyAvailable() {
		return historySettings{}, errHistoryUnavailable
	}
	raw, e := s.callResponse(s.ctx, http.MethodGet, "config", "", 2<<20, 8*time.Second)
	if e != nil {
		return historySettings{}, errHistoryUnavailable
	}
	return decodeHistorySettings(raw)
}

// ClipboardHistory reads bounded saved metadata/excerpts only. It neither
// reads the system clipboard nor returns full history payloads.
func (s *Session) ClipboardHistory() (string, error) {
	v, e := s.readClipboardHistory()
	if e != nil {
		return "", e
	}
	raw, e := json.Marshal(v)
	return string(raw), e
}
func (s *Session) ClipboardHistorySettings() (string, error) {
	v, e := s.readHistorySettings()
	if e != nil {
		return "", e
	}
	raw, e := json.Marshal(v)
	return string(raw), e
}

// SetClipboardHistorySettings changes only explicitly reviewed local history
// settings. Compare expected values before the write and confirm receipt and
// readback; this is not an atomic compare-and-swap against other local clients.
func (s *Session) SetClipboardHistorySettings(oldEnabled bool, oldLimit, oldTTL int64, enabled bool, limit, ttl int64) (string, error) {
	expected, want := historySettings{oldEnabled, oldLimit, oldTTL}, historySettings{enabled, limit, ttl}
	if !historySettingsValid(expected) || !historySettingsValid(want) || !s.historyAvailable() || !s.historyAction.TryLock() {
		return "", errHistoryUnconfirmed
	}
	defer s.historyAction.Unlock()
	current, e := s.readHistorySettings()
	if e != nil || current != expected {
		return "", errHistoryUnconfirmed
	}
	if current == want {
		raw, e := json.Marshal(current)
		return string(raw), e
	}
	patch := map[string]any{}
	if expected.Enabled != enabled {
		patch["history_enabled"] = enabled
	}
	if expected.Limit != limit {
		patch["history_limit"] = limit
	}
	if expected.TTL != ttl {
		patch["history_ttl_seconds"] = ttl
	}
	body, e := json.Marshal(map[string]any{"clipboard": patch})
	if e != nil {
		return "", errHistoryUnconfirmed
	}
	raw, e := s.callResponse(s.ctx, http.MethodPost, "config", string(body), 2<<20, 8*time.Second)
	if e != nil {
		return "", errHistoryUnconfirmed
	}
	confirmed, e := decodeHistorySettings(raw)
	if e != nil || confirmed != want {
		return "", errHistoryUnconfirmed
	}
	actual, e := s.readHistorySettings()
	if e != nil || actual != want {
		return "", errHistoryUnconfirmed
	}
	encoded, e := json.Marshal(actual)
	return string(encoded), e
}
func decodeHistoryDeleted(raw []byte) (int64, bool) {
	var reply struct {
		Deleted *int64 `json:"deleted"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !utf8.Valid(raw) || d.Decode(&reply) != nil || d.Decode(new(any)) != io.EOF || reply.Deleted == nil || *reply.Deleted < 0 || *reply.Deleted > historyEntryCap {
		return 0, false
	}
	var compact bytes.Buffer
	expected, _ := json.Marshal(map[string]int64{"deleted": *reply.Deleted})
	if json.Compact(&compact, raw) != nil || !bytes.Equal(compact.Bytes(), expected) {
		return 0, false
	}
	return *reply.Deleted, true
}

// RemoveClipboardHistory removes only the exact currently visible metadata
// record ID and digest. No payload is copied, opened, or returned.
func (s *Session) RemoveClipboardHistory(id, digest string) (bool, error) {
	if !historyID(id) || !historyDigest(digest) || !s.historyAvailable() || !s.historyAction.TryLock() {
		return false, errHistoryUnconfirmed
	}
	defer s.historyAction.Unlock()
	v, e := s.readClipboardHistory()
	if e != nil || v.Enabled == nil || !*v.Enabled {
		return false, errHistoryUnconfirmed
	}
	found := false
	for _, row := range v.Entries {
		if row.ID == id && row.Digest == digest {
			found = true
			break
		}
	}
	if !found {
		return false, errHistoryUnconfirmed
	}
	raw, e := s.callResponse(s.ctx, http.MethodDelete, "clipboard/history/"+id, "", 1024, 8*time.Second)
	if e != nil {
		return false, errHistoryUnconfirmed
	}
	count, ok := decodeHistoryDeleted(raw)
	if !ok || count != 1 {
		return false, errHistoryUnconfirmed
	}
	return true, nil
}

// ClearClipboardHistory deletes saved records; it does not touch the system
// clipboard or change history settings and is not guaranteed secure erasure.
func (s *Session) ClearClipboardHistory() (int64, error) {
	if !s.historyAvailable() || !s.historyAction.TryLock() {
		return 0, errHistoryUnconfirmed
	}
	defer s.historyAction.Unlock()
	raw, e := s.callResponse(s.ctx, http.MethodDelete, "clipboard/history", "", 1024, 8*time.Second)
	if e != nil {
		return 0, errHistoryUnconfirmed
	}
	count, ok := decodeHistoryDeleted(raw)
	if !ok {
		return 0, errHistoryUnconfirmed
	}
	return count, nil
}
