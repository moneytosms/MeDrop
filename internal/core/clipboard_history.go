package core

import (
	"context"
	"crypto/rand"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"deviceshare/internal/clipboard"
)

const (
	clipboardHistoryPath       = "/v1/clipboard/history"
	clipboardHistoryPreviewLen = 160
	clipboardHistoryByteLimit  = 32 << 20
)

type clipboardHistoryEntry struct {
	ID       string    `json:"id"`
	Format   string    `json:"format"`
	Size     int       `json:"size"`
	Digest   string    `json:"digest"`
	Peer     string    `json:"peer"`
	Received time.Time `json:"received"`
	Preview  string    `json:"preview,omitempty"`
	Width    int       `json:"width,omitempty"`
	Height   int       `json:"height,omitempty"`
}

type clipboardHistoryInsert struct {
	entry   clipboardHistoryEntry
	payload []byte
}

type clipboardHistoryList struct {
	Enabled bool                    `json:"enabled"`
	Entries []clipboardHistoryEntry `json:"entries"`
}

var historyURLWithSecrets = regexp.MustCompile(`(?i)https?://[^\s<>"']*[?#@]`)
var historySecretPattern = regexp.MustCompile(
	`(?i)\b(?:password|passwd|pwd|passphrase|secret|token|api[_ -]?key|access[_ -]?key|client[_ -]?secret|otp|pin)\s*["']?\s*[:=]\s*\S|` +
		`\bbearer\s+\S+|-----begin [^-]{0,100}private key-----|\b(?:ghp_|github_pat_|sk-|xox[baprs]-|akia)[a-z0-9_-]{12,}|` +
		`\beyj[a-z0-9_-]+\.[a-z0-9_-]+\.[a-z0-9_-]+|^[0-9]{4,10}$`)

// Best-effort filtering, not DLP or reliable app identification.
func clipboardHistorySensitive(format, text string) bool {
	switch format {
	case "html":
		text = html.UnescapeString(text)
	case "url":
		u, err := url.Parse(text)
		if err != nil || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
			return true
		}
		if decoded, err := url.PathUnescape(text); err == nil {
			text = decoded
		}
	}
	return historyURLWithSecrets.MatchString(text) || historySecretPattern.MatchString(strings.TrimSpace(text))
}

func clipboardHistoryPreview(text string) string {
	var b strings.Builder
	i := 0
	for _, r := range text {
		if i == clipboardHistoryPreviewLen {
			break
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			r = ' '
		}
		b.WriteRune(r)
		i++
	}
	return b.String()
}

// Do not persist offers or read the OS clipboard. Caller holds d.mu.
func (d *daemon) recordClipboardPullLocked(ctx context.Context, peer string, reply clipboardReply) error {
	if reply.FileRef != nil {
		return nil // File reference metadata is ephemeral.
	}
	settings := d.data.Config.Clipboard
	if !settings.HistoryEnabled || ctx.Err() != nil {
		return nil
	}
	now := time.Now().UTC()
	e := clipboardHistoryEntry{ID: rand.Text(), Peer: peer, Received: now, Width: reply.Width, Height: reply.Height}
	var data []byte
	if len(reply.PNG) != 0 {
		// Images are only stored under local opt-in, with no OCR.
		e.Format, e.Size, e.Digest = reply.Format, reply.Size, reply.Digest
		data = reply.PNG
	} else {
		if len(reply.Text) > settings.MaxPayloadBytes || clipboardHistorySensitive(reply.Format, reply.Text) {
			return nil
		}
		format := reply.Format
		if format == "" {
			format = "text"
		}
		m, err := clipboard.Describe(format, reply.Text)
		if err != nil {
			return nil
		}
		e.Format, e.Size, e.Digest = m.Format, m.Size, m.Digest
		e.Preview = clipboardHistoryPreview(reply.Text)
		data = []byte(reply.Text)
	}
	if len(data) == 0 || len(data) > settings.MaxPayloadBytes {
		return nil
	}
	return d.store.insertClipboardHistory(ctx, settings, now, clipboardHistoryInsert{e, data})
}

func validClipboardHistoryID(id string) bool {
	return len(id) >= 16 && len(id) <= 80 && !strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	})
}

func (d *daemon) controlClipboardHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	id := strings.TrimPrefix(r.URL.Path, clipboardHistoryPath+"/")
	collection := r.URL.Path == clipboardHistoryPath
	if !collection && !validClipboardHistoryID(id) {
		http.NotFound(w, r)
		return
	}
	switch {
	case collection && r.Method == http.MethodGet:
		d.mu.Lock()
		settings := d.data.Config.Clipboard
		entries := []clipboardHistoryEntry{}
		var err error
		if settings.HistoryEnabled {
			entries, err = d.store.listClipboardHistory(r.Context(), settings, time.Now())
		}
		d.mu.Unlock()
		if err != nil {
			http.Error(w, "clipboard history unavailable", 500)
			return
		}
		emit(w, clipboardHistoryList{Enabled: settings.HistoryEnabled, Entries: entries})
	case r.Method == http.MethodDelete:
		if collection {
			id = ""
		}
		d.mu.Lock()
		removed, err := d.store.deleteClipboardHistory(r.Context(), d.data.Config.Clipboard, time.Now(), id)
		d.mu.Unlock()
		if err != nil {
			http.Error(w, "clipboard history unavailable", 500)
			return
		}
		if !collection && removed == 0 {
			http.NotFound(w, r)
			return
		}
		emit(w, map[string]int64{"deleted": removed})
	default:
		allow := "DELETE"
		if collection {
			allow = "GET, DELETE"
		}
		w.Header().Set("Allow", allow)
		http.Error(w, "method not allowed", 405)
	}
}

func (d *daemon) sweepClipboardHistory(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			d.mu.Lock()
			settings := d.data.Config.Clipboard
			if settings.HistoryEnabled {
				_ = d.store.pruneClipboardHistory(ctx, settings, now)
			}
			d.mu.Unlock()
		}
	}
}
