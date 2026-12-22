package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const fileApprovalMode = "Approve clipboard file request"
const fileApprovalMax int64 = 512 << 20

type fileApproval struct {
	phase, path, noticeText string
	notice                  client.ClipboardRequestNotice
	info                    *client.ReviewedClipboardRequestFile
	page                    int
	prepareCancel           context.CancelFunc
}
type fileApprovalReply struct {
	id        int
	initial   bool
	notice    client.ClipboardRequestNotice
	text      string
	prepared  *client.ReviewedClipboardRequestFile
	selection bool
}

func reviewableFileNotice(n client.ClipboardRequestNotice, now time.Time) bool {
	name := n.FileRef.Name
	return n.ID != "" && n.Peer != "" && len(n.Peer) <= 100 &&
		name != "" && len(name) <= 240 && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:\x00") &&
		n.FileRef.SizeBytes >= 0 && n.FileRef.SizeBytes <= fileApprovalMax && n.Expires.After(now)
}

func matchingFileNotice(a, b client.ClipboardRequestNotice) bool {
	return a.ID == b.ID && a.Peer == b.Peer && a.FileRef == b.FileRef && a.Expires.Equal(b.Expires)
}

func (m screen) openFileApproval() (screen, tea.Cmd) {
	m.request++
	m.mode, m.choices = fileApprovalMode, nil
	m.fileApproval = fileApproval{phase: "loading"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		rows, err := client.ClipboardRequestNotices(c, state)
		r := fileApprovalReply{id: id, initial: true}
		if err != nil {
			r.text = "Could not load the request. Nothing was sent."
		} else if len(rows) == 1 && reviewableFileNotice(rows[0], time.Now()) {
			r.notice = rows[0]
		}
		return r
	}
}

func (m screen) onFileApproval(r fileApprovalReply) screen {
	if m.mode != fileApprovalMode || m.request != r.id {
		return m
	}
	if r.selection && m.fileApproval.phase == "preparing" {
		a := &m.fileApproval
		a.prepareCancel = nil
		if r.prepared == nil || !reviewableFileNotice(a.notice, time.Now()) {
			a.phase, a.noticeText = "path", "Could not review current local file. Choose it again."
			return m
		}
		a.info, a.phase, a.noticeText, a.page = r.prepared, "confirm", "", 0
		return m
	}
	if r.initial && m.fileApproval.phase == "loading" && r.text == "" && reviewableFileNotice(r.notice, time.Now()) {
		m.fileApproval = fileApproval{phase: "path", notice: r.notice}
		return m
	}
	if r.text == "" {
		r.text = "No current file request can be approved."
	}
	m.fileApproval = fileApproval{phase: "result", noticeText: r.text}
	return m
}

func (m screen) sendApprovedFile() (screen, tea.Cmd) {
	a := m.fileApproval
	if a.phase != "confirm" || a.info == nil || !reviewableFileNotice(a.notice, time.Now()) {
		m.fileApproval = fileApproval{phase: "result", noticeText: "The request expired. Refresh before trying again."}
		return m, nil
	}
	m.request++
	m.fileApproval = fileApproval{phase: "working"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithDeadline(ctx, a.notice.Expires)
		defer cancel()
		read, stop := context.WithTimeout(c, 2*time.Second)
		rows, err := client.ClipboardRequestNotices(read, state)
		stop()
		if err != nil || len(rows) != 1 || !matchingFileNotice(a.notice, rows[0]) {
			return fileApprovalReply{id: id, text: "Could not verify the same request. No file was submitted."}
		}
		if _, err = client.ApproveClipboardRequestFile(c, state, a.notice, a.path, a.info); err != nil {
			return fileApprovalReply{id: id, text: "Could not confirm queuing. Check the queue before retrying."}
		}
		return fileApprovalReply{id: id, text: "Queued for transfer. Not yet delivered or saved."}
	}
}

func (m screen) fileApprovalKey(k tea.KeyMsg) (screen, tea.Cmd) {
	a := &m.fileApproval
	if k.Type == tea.KeyCtrlC {
		if a.prepareCancel != nil {
			a.prepareCancel()
		}
		return m, tea.Quit
	}
	if a.phase == "working" || k.Alt {
		return m, nil
	}
	if k.Type == tea.KeyEsc {
		if a.prepareCancel != nil {
			a.prepareCancel()
		}
		m.request++
		m.fileApproval = fileApproval{}
		return m.loadClipboardFileRequests()
	}
	switch a.phase {
	case "path":
		switch k.Type {
		case tea.KeyBackspace, tea.KeyCtrlH:
			if len(a.path) > 0 {
				_, n := utf8.DecodeLastRuneInString(a.path)
				a.path = a.path[:len(a.path)-n]
			}
		case tea.KeyCtrlU:
			a.path = ""
		case tea.KeyRunes, tea.KeySpace:
			add := string(k.Runes)
			if k.Type == tea.KeySpace {
				add = " "
			}
			if len(a.path)+len(add) <= 4096 && !strings.ContainsFunc(add, func(r rune) bool {
				return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
			}) {
				a.path += add
			}
		case tea.KeyEnter:
			a.noticeText = "Choose a matching absolute path to a regular local file."
			if !filepath.IsAbs(a.path) || filepath.Clean(a.path) != a.path || filepath.Base(a.path) != a.notice.FileRef.Name {
				return m, nil
			}
			if k.Paste {
				return m, nil
			}
			c, cancel := context.WithDeadline(m.ctx, a.notice.Expires)
			path, notice := a.path, a.notice
			m.request++
			id := m.request
			a.phase, a.prepareCancel, a.noticeText = "preparing", cancel, ""
			return m, func() tea.Msg {
				defer cancel()
				info, err := client.PrepareClipboardRequestFile(c, notice, path)
				if err != nil {
					info = nil
				}
				return fileApprovalReply{id: id, selection: true, prepared: info}
			}
		}
	case "confirm":
		if k.Paste || m.width < 42 || m.height < 10 {
			return m, nil
		}
		n := m.fileApprovalHeight()
		rows := m.fileApprovalDetails()
		last := max(0, len(rows)-n)
		a.page = min(a.page, last)
		switch k.String() {
		case "n":
			a.phase, a.info, a.page = "path", nil, 0
		case "j", "down":
			a.page = min(a.page+1, last)
		case "k", "up":
			a.page = max(0, a.page-1)
		case "y":
			if a.page >= last {
				return m.sendApprovedFile()
			}
		}
	}
	return m, nil
}

func (m screen) fileApprovalHeight() int {
	if m.height > 0 {
		return max(1, m.height-4)
	}
	return 16
}

func (m screen) fileApprovalDetails() []string {
	a := m.fileApproval
	lines := []string{
		"Send the selected file to this requester?",
		"Requester: " + strconv.QuoteToASCII(a.notice.Peer),
		"Requested name: " + strconv.QuoteToASCII(a.notice.FileRef.Name),
		fmt.Sprintf("Size: %d bytes", a.notice.FileRef.SizeBytes),
		"Expires: " + a.notice.Expires.UTC().Format(time.RFC3339),
		"Local file: " + strconv.QuoteToASCII(a.path),
	}
	if a.info != nil {
		lines = append(lines, "SHA256: "+a.info.Digest())
	}
	width := m.width
	if width <= 0 {
		width = 80
	}
	var wrapped []string
	for _, s := range lines {
		for len(s) > width {
			wrapped = append(wrapped, s[:width])
			s = s[width:]
		}
		wrapped = append(wrapped, s)
	}
	return wrapped
}

func (m screen) fileApprovalView() string {
	a := m.fileApproval
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(fileApprovalMode)
	switch a.phase {
	case "loading":
		line("Reading current request...")
	case "preparing":
		line("Reviewing selected file identity and digest...")
	case "working":
		line("Confirming queue result...")
		return b.String()
	case "path":
		line("Requester: " + strconv.QuoteToASCII(a.notice.Peer))
		line("Name: " + strconv.QuoteToASCII(a.notice.FileRef.Name))
		line(fmt.Sprintf("Size: %d bytes", a.notice.FileRef.SizeBytes))
		line("Type a local absolute file path:")
		shown := strconv.QuoteToASCII(a.path)
		if n := m.width - 3; n > 0 && len(shown) > m.width {
			shown = "..." + shown[len(shown)-n:]
		}
		line(shown)
		line(a.noticeText)
		line("Enter Review  ctrl+u Clear")
	case "confirm":
		rows, n := m.fileApprovalDetails(), m.fileApprovalHeight()
		start := min(a.page, max(0, len(rows)-n))
		for _, r := range rows[start:min(len(rows), start+n)] {
			line(r)
		}
		if start+n >= len(rows) {
			line("y Queue file   n Edit")
		} else {
			line("Scroll to review file")
		}
		line("j/k Scroll")
	case "result":
		line(a.noticeText)
	}
	line("esc Back")
	return b.String()
}
