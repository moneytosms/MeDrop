package tui

import (
	"context"
	"encoding/hex"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/browser"
	tea "github.com/charmbracelet/bubbletea"
)

type browserUploadPrepared struct {
	id        int
	directory *browser.UploadDirectory
}

func validBrowserShareLinks(preview, upload, bind string, enabled bool) bool {
	if !validReviewedBrowserCapability(preview, bind) {
		return false
	}
	if !enabled {
		return upload == ""
	}
	if bind == "" || upload == "" {
		return false
	}
	p, e := url.Parse(preview)
	if e != nil {
		return false
	}
	u, e := url.Parse(upload)
	if e != nil || u.Scheme != "https" || u.Host != p.Host || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || !strings.HasPrefix(u.Path, "/upload/") {
		return false
	}
	token := strings.TrimPrefix(u.Path, "/upload/")
	if len(token) != 48 || strings.ToLower(token) != token || token == strings.TrimPrefix(p.Path, "/") {
		return false
	}
	_, e = hex.DecodeString(token)
	return e == nil
}
func (d *browserShareDraft) clearUpload() {
	if d.uploadDirectory != nil {
		_ = d.uploadDirectory.Close()
		d.uploadDirectory = nil
	}
	d.uploadPath = ""
}
func (m screen) browserUploadKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.browserShare
	switch k.Type {
	case tea.KeyCtrlU:
		if !k.Paste {
			d.uploadPath = ""
		}
	case tea.KeyBackspace:
		if !k.Paste && d.uploadPath != "" {
			_, n := utf8.DecodeLastRuneInString(d.uploadPath)
			d.uploadPath = d.uploadPath[:len(d.uploadPath)-n]
		}
	case tea.KeyRunes, tea.KeySpace:
		s := string(k.Runes)
		if k.Type == tea.KeySpace {
			s = " "
		}
		if len(d.uploadPath)+len(s) <= 4096 && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n") {
			d.uploadPath += s
			d.notice = ""
		} else {
			d.uploadPath = ""
			d.notice = "Invalid or oversized directory selection cleared."
		}
	case tea.KeyEnter:
		if k.Paste || d.identity == nil {
			return m, nil
		}
		path := d.uploadPath
		if path == "" {
			d.notice = "Choose an existing absolute canonical local directory."
			return m, nil
		}
		c, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		m.request++
		id := m.request
		d.phase, d.cancel, d.notice = "upload-preparing", cancel, ""
		return m, func() tea.Msg {
			defer cancel()
			dir, _ := browser.PrepareUploadDirectory(c, path)
			if c.Err() != nil && dir != nil {
				_ = dir.Close()
				dir = nil
			}
			return browserUploadPrepared{id: id, directory: dir}
		}
	}
	return m, nil
}
func (m screen) onBrowserUploadPrepared(r browserUploadPrepared) screen {
	if m.mode != browserShareMode || m.request != r.id || m.browserShare.phase != "upload-preparing" {
		if r.directory != nil {
			_ = r.directory.Close()
		}
		return m
	}
	d := &m.browserShare
	d.cancel = nil
	if r.directory == nil {
		d.phase, d.notice = "upload-path", "Could not hold the selected canonical local directory. No upload enabled."
		return m
	}
	d.uploadDirectory, d.uploadPath, d.phase, d.offset, d.notice = r.directory, "", "review", 0, ""
	return m
}
