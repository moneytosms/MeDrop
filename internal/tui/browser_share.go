package tui

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/browser"
	tea "github.com/charmbracelet/bubbletea"
)

const browserShareMode = "Temporary browser share"
const browserShareLifetime = 10 * time.Minute

type browserShareDraft struct {
	uploadDirectory                         *browser.UploadDirectory
	uploadPath, uploadLink                  string
	uploadEnabled                           bool
	identity                                *browser.TLSIdentity
	tlsAddr, tlsInput, certPath, secureAddr string
	qrPath                                  string
	shareCtx                                context.Context
	snapshot                                *browserFileSnapshot
	phase, kind, value, notice, link        string
	offset                                  int
	expiry                                  time.Time
	cancel                                  context.CancelFunc
}
type browserFilePrepared struct {
	id       int
	snapshot *browserFileSnapshot
}
type browserShareStarted struct {
	uploadLink string
	id         int
	link       string
	done       <-chan error
	err        bool
}
type browserShareEnded struct {
	id     int
	failed bool
}

func (m screen) openBrowserShare() (screen, tea.Cmd) {
	m.browserShare.clearUpload()
	m.request++
	m.mode, m.title, m.choices = browserShareMode, browserShareMode, nil
	m.browserShare = browserShareDraft{phase: "choose"}
	return m, nil
}
func validBrowserDraft(kind, value string) bool {
	if value == "" || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return false
	}
	if kind == "text" {
		return len(value) <= 64<<10
	}
	if kind != "url" || len(value) > 2<<10 || strings.ContainsRune(value, '\\') || strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	u, e := url.Parse(value)
	return e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}
func validLoopbackCapability(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || u.Hostname() != "127.0.0.1" {
		return false
	}
	host, port, e := net.SplitHostPort(u.Host)
	if e != nil || host != "127.0.0.1" {
		return false
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		return false
	}
	if len(u.Path) != 49 || u.Path[0] != '/' || strings.ToLower(u.Path) != u.Path {
		return false
	}
	_, e = hex.DecodeString(u.Path[1:])
	return e == nil
}
func (m screen) browserReviewRows() ([]string, bool) {
	d := m.browserShare
	if m.width < 42 || m.height < 10 || (d.kind == "file" && d.snapshot == nil || d.kind != "file" && !validBrowserDraft(d.kind, d.value)) {
		return nil, false
	}
	values := []string{"Unencrypted loopback-only capability; no LAN or public listener.", "Only this device can access it. Anyone with this private link on this device can read the content.", "Expires after at most 10 minutes, or immediately when stopped."}
	if d.identity != nil {
		values = []string{"Explicit HTTPS bind: " + d.identity.Address(), "Certificate verified for IP SAN: " + d.identity.SAN(), "Certificate SHA256: " + d.identity.Fingerprint(), "Certificate valid until: " + d.identity.Expires().UTC().Format(time.RFC3339), "Recipient must already trust this certificate; no certificate trust is added.", "Anyone who can reach this exact address and has the private link can read this content.", "Expires after at most 10 minutes (or earlier certificate expiry/stop)."}
		if bindIsLoopback(d.identity.Address()) {
			values = append(values, "HTTPS loopback is accessible only on this device.")
		}
	}
	if d.kind == "file" {
		values = append(values, "Frozen private snapshot (16 MiB max); original will not be reopened or changed.", "Selected original: "+strconv.QuoteToASCII(d.snapshot.path), "Snapshot name: "+strconv.QuoteToASCII(d.snapshot.name), fmt.Sprintf("Snapshot bytes: %d", len(d.snapshot.data)), "SHA256: "+d.snapshot.digest, "Private temporary copy created only after approval, cleaned on normal stop/expiry. ")
	} else {
		values = append(values, "No OS clipboard access, URL fetch or browser launch.", fmt.Sprintf("Share %s (%d UTF-8 bytes):", d.kind, len(d.value)), strconv.QuoteToASCII(d.value))
	}
	if d.uploadDirectory != nil {
		if d.identity == nil {
			return nil, false
		}
		values = append(values, "Receive upload: enabled only for this HTTPS share.", "Exact held destination: "+strconv.QuoteToASCII(d.uploadDirectory.Path()), "Separate private upload link accepts one successful file up to 64 MiB; expires with share.", "No overwrite; randomized inert filename, never executed. QR encodes preview link only.", "Directory identity rechecked before bind; uploads use the original held directory object even if renamed after start.")
	} else {
		values = append(values, "Receive uploads: disabled.")
	}
	return browserWrapRows(values, m.width), true
}
func (m screen) startBrowserShare() (screen, tea.Cmd) {
	d := m.browserShare
	if d.uploadDirectory != nil && d.identity == nil || d.kind == "file" && d.snapshot == nil || d.kind != "file" && !validBrowserDraft(d.kind, d.value) {
		return m, nil
	}
	content := browser.ShareContent{}
	if d.kind == "text" {
		content.Text = d.value
	} else if d.kind == "url" {
		content.URL = d.value
	}
	expiry := time.Now().Add(browserShareLifetime)
	secureAddr := ""
	if d.identity != nil {
		secureAddr = d.identity.Address()
		if d.identity.Expires().Before(expiry) {
			expiry = d.identity.Expires()
		}
	}
	ctx, cancel := context.WithDeadline(m.ctx, expiry)
	expiry, _ = ctx.Deadline()
	m.request++
	id := m.request
	m.browserShare = browserShareDraft{phase: "starting", expiry: expiry, cancel: cancel, shareCtx: ctx, secureAddr: secureAddr, uploadEnabled: d.uploadDirectory != nil}
	return m, func() tea.Msg {
		announced := make(chan [2]string, 1)
		done := make(chan error, 1)
		go func() {
			defer cancel()
			if d.uploadDirectory != nil {
				defer d.uploadDirectory.Close()
			}
			publish := func(preview, upload string) error {
				if !validBrowserShareLinks(preview, upload, secureAddr, d.uploadDirectory != nil) || ctx.Err() != nil {
					return errors.New("unexpected browser capability")
				}
				announced <- [2]string{preview, upload}
				return nil
			}
			cleanup := func() {}
			if d.kind == "file" {
				staged, stop, e := stageBrowserFile(ctx, d.snapshot)
				if e != nil {
					done <- e
					return
				}
				content.File = staged
				cleanup = stop
			}
			var err error
			if d.identity != nil && d.uploadDirectory != nil {
				err = browser.ServeContentWithIdentityAndUpload(ctx, content, d.identity, d.uploadDirectory, publish)
			} else if d.identity != nil {
				err = browser.ServeContentWithIdentity(ctx, content, d.identity, publish)
			} else {
				err = browser.ServeContent(ctx, content, browser.ShareOptions{}, publish)
			}
			cleanup()
			done <- err
		}()

		select {
		case link := <-announced:
			return browserShareStarted{id: id, link: link[0], uploadLink: link[1], done: done}
		case <-done:
			return browserShareStarted{id: id, err: true}
		}
	}
}
func (m screen) onBrowserFilePrepared(r browserFilePrepared) screen {
	if m.mode != browserShareMode || m.request != r.id || m.browserShare.phase != "preparing" {
		return m
	}
	d := &m.browserShare
	d.cancel = nil
	if r.snapshot == nil {
		d.phase, d.notice = "edit", "Could not freeze selected local file."
		return m
	}
	d.snapshot, d.phase, d.offset, d.notice = r.snapshot, "review", 0, ""
	return m
}
func (m screen) onBrowserShareStarted(r browserShareStarted) (screen, tea.Cmd) {
	if m.mode != browserShareMode || m.request != r.id {
		return m, nil
	}
	d := &m.browserShare
	if r.err || r.done == nil || !validBrowserShareLinks(r.link, r.uploadLink, d.secureAddr, d.uploadEnabled) {
		if d.cancel != nil {
			d.cancel()
		}
		d.phase, d.link, d.uploadLink, d.notice = "result", "", "", "Could not start the reviewed browser share."
		return m, nil
	}
	if d.phase == "starting" {
		d.phase, d.link, d.uploadLink = "active", r.link, r.uploadLink
	}
	return m, func() tea.Msg { e := <-r.done; return browserShareEnded{id: r.id, failed: e != nil} }
}
func (m screen) onBrowserShareEnded(r browserShareEnded) screen {
	if m.mode != browserShareMode || m.request != r.id {
		return m
	}
	m.browserShare = browserShareDraft{phase: "result", notice: "Share stopped or expired. Capability no longer active."}
	if r.failed {
		m.browserShare.notice = "Share ended unexpectedly. Start a new reviewed share if needed."
	}
	return m
}
func (m screen) browserShareKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.browserShare
	if k.Alt || k.Paste && d.phase != "edit" && d.phase != "qr-path" && d.phase != "tls-address" && d.phase != "tls-cert" && d.phase != "tls-key" && d.phase != "upload-path" {
		return m, nil
	}
	if !k.Paste {
		switch k.String() {
		case "esc", "ctrl+c":
			if k.String() == "esc" && (d.phase == "upload-path" || d.phase == "upload-preparing") {
				if d.cancel != nil {
					d.cancel()
					d.cancel = nil
				}
				m.request++
				d.clearUpload()
				d.phase, d.offset, d.notice = "review", 0, ""
				return m, nil
			}
			if k.String() == "esc" && (d.phase == "qr-path" || d.phase == "qr-review") {
				d.phase, d.qrPath, d.notice, d.offset = "active", "", "", 0
				return m, nil
			}
			if d.phase == "qr-path" || d.phase == "qr-review" || d.phase == "qr-saving" || d.phase == "starting" || d.phase == "active" || d.phase == "stopping" {
				if d.cancel != nil {
					d.cancel()
				}
				d.phase, d.link, d.uploadLink = "stopping", "", ""
				/* While stopping, wait for listener closure and private snapshot cleanup. */
				return m, nil
			}
			if d.cancel != nil {
				d.cancel()
			}
			d.clearUpload()
			m.request++
			m.browserShare = browserShareDraft{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			if k.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m, nil
		}
	}
	switch d.phase {
	case "choose":
		if k.String() == "t" || k.String() == "u" || k.String() == "f" {
			d.phase = "edit"
			if k.String() == "t" {
				d.kind = "text"
			} else if k.String() == "u" {
				d.kind = "url"
			} else {
				d.kind = "file"
			}
		}
	case "edit":
		switch k.Type {
		case tea.KeyCtrlU:
			if !k.Paste {
				d.value = ""
			}
		case tea.KeyBackspace:
			if !k.Paste && d.value != "" {
				_, n := utf8.DecodeLastRuneInString(d.value)
				d.value = d.value[:len(d.value)-n]
			}
		case tea.KeyEnter:
			if !k.Paste && d.kind == "file" {
				c, cancel := context.WithTimeout(m.ctx, 15*time.Second)
				path := d.value
				m.request++
				id := m.request
				d.phase, d.cancel, d.snapshot = "preparing", cancel, nil
				return m, func() tea.Msg {
					defer cancel()
					snapshot, _ := freezeBrowserFile(c, path)
					return browserFilePrepared{id: id, snapshot: snapshot}
				}
			}
			if !k.Paste && validBrowserDraft(d.kind, d.value) {
				d.phase, d.offset, d.notice = "review", 0, ""
			} else if !k.Paste {
				d.notice = "Choose valid bounded text or an HTTP(S) URL without credentials."
			}
		case tea.KeyRunes, tea.KeySpace:
			s := string(k.Runes)
			if k.Type == tea.KeySpace {
				s = " "
			}
			limit := 64 << 10
			if d.kind == "url" {
				limit = 2 << 10
			} else if d.kind == "file" {
				limit = 4096
			}
			if len(d.value)+len(s) <= limit && utf8.ValidString(s) && !strings.ContainsRune(s, 0) {
				d.value += s
				d.notice = ""
			} else {
				d.value = ""
				d.notice = "Invalid or oversized input cleared."
			}
		}
	case "tls-address", "tls-cert", "tls-key":
		return m.browserTLSKey(k)
	case "upload-path":
		return m.browserUploadKey(k)
	case "review":
		rows, ok := m.browserReviewRows()
		if !ok {
			return m, nil
		}
		h := m.browserPanelHeight()
		if d.identity != nil {
			h = max(1, h-1)
		}
		last := max(0, len(rows)-h)
		switch k.String() {
		case "j", "down":
			d.offset = min(last, d.offset+1)
		case "k", "up":
			d.offset = max(0, d.offset-1)
		case "pgdown":
			d.offset = min(last, d.offset+h)
		case "pgup":
			d.offset = max(0, d.offset-h)
		case "u":
			if d.identity != nil {
				d.clearUpload()
				d.phase, d.notice = "upload-path", ""
			}
		case "d":
			if d.uploadDirectory != nil {
				d.clearUpload()
				d.offset = 0
			}
		case "h":
			d.clearUpload()
			d.phase, d.tlsInput, d.tlsAddr, d.certPath, d.notice, d.identity = "tls-address", "", "", "", "", nil
		case "n", "enter":
			d.clearUpload()
			d.phase, d.offset, d.snapshot, d.identity = "edit", 0, nil, nil
		case "y":
			if d.offset == last && k.Type == tea.KeyRunes && len(k.Runes) == 1 {
				return m.startBrowserShare()
			}
		}
	case "qr-path":
		switch k.Type {
		case tea.KeyCtrlU:
			if !k.Paste {
				d.qrPath = ""
			}
		case tea.KeyBackspace:
			if !k.Paste && d.qrPath != "" {
				_, n := utf8.DecodeLastRuneInString(d.qrPath)
				d.qrPath = d.qrPath[:len(d.qrPath)-n]
			}
		case tea.KeyEnter:
			if !k.Paste && validBrowserQRPath(d.qrPath) && d.capabilityLive() {
				d.phase, d.notice, d.offset = "qr-review", "", 0
			} else if !k.Paste {
				d.notice = "Choose a clean absolute local .png path and an active share."
			}
		case tea.KeyRunes, tea.KeySpace:
			input := string(k.Runes)
			if k.Type == tea.KeySpace {
				input = " "
			}
			if len(d.qrPath)+len(input) <= 4096 && utf8.ValidString(input) && !strings.ContainsAny(input, "\x00\r\n") {
				d.qrPath += input
			} else {
				d.qrPath = ""
				d.notice = "Invalid or oversized path cleared."
			}
		}
	case "qr-review":
		rows, ok := m.browserQRReviewRows()
		if !ok {
			return m, nil
		}
		h := m.browserPanelHeight()
		last := max(0, len(rows)-h)
		switch k.String() {
		case "j", "down":
			d.offset = min(last, d.offset+1)
		case "k", "up":
			d.offset = max(0, d.offset-1)
		case "pgdown":
			d.offset = min(last, d.offset+h)
		case "pgup":
			d.offset = max(0, d.offset-h)
		case "n", "enter":
			d.phase, d.offset = "qr-path", 0
		case "y":
			if d.offset == last && k.Type == tea.KeyRunes && len(k.Runes) == 1 {
				return m.saveBrowserQR()
			}
		}
	case "active":
		if k.String() == "q" && d.capabilityLive() && m.width >= 42 && m.height >= 10 {
			d.phase, d.qrPath, d.notice, d.offset = "qr-path", "", "", 0
			return m, nil
		}
		if k.String() == "s" {
			if d.cancel != nil {
				d.cancel()
			}
			d.phase, d.link, d.uploadLink = "stopping", "", ""
		}
	case "result":
		if k.String() == "r" {
			return m.openBrowserShare()
		}
	}
	return m, nil
}
func (m screen) browserShareView() string {
	d := m.browserShare
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(browserShareMode)
	switch d.phase {
	case "choose":
		line("t Text  u HTTP(S) URL  f File snapshot (16 MiB max)")
		line("Loopback default; explicit private HTTPS available in review.")
		line("Use CLI share for larger files.")
	case "edit":
		if d.kind == "file" {
			line("Enter absolute local file path (16 MiB max).")
		} else {
			line("Enter " + d.kind + " to share; paste is allowed as input.")
		}
		shown := strconv.QuoteToASCII(d.value)
		if len(shown) > max(1, m.width-2) {
			shown = "..." + shown[len(shown)-max(1, m.width-5):]
		}
		line(shown)
		line(d.notice)
		line("Enter Review  Ctrl+U Clear")
	case "tls-address":
		line("Explicit private HTTPS address (assigned local IP:port):")
		line(strconv.QuoteToASCII(d.tlsInput))
		line("Port 0 selects an ephemeral port.")
		line("Enter Stage address")
		line(d.notice)
	case "tls-cert":
		line("Enter absolute local certificate PEM path (hidden).")
		if d.tlsInput != "" {
			line("Selection entered.")
		}
		line("Enter Stage certificate")
		line(d.notice)
	case "tls-key":
		line("Enter absolute local private key PEM path (hidden).")
		if d.tlsInput != "" {
			line("Selection entered.")
		}
		line("Enter Prepare TLS identity")
		line(d.notice)
	case "tls-preparing":
		line("Preparing in-memory TLS identity and verifying selected IP SAN...")
	case "upload-path":
		line("Optional one-use upload receive folder (HTTPS only)")
		line("Existing canonical absolute directory:")
		shown := strconv.QuoteToASCII(d.uploadPath)
		if len(shown) > max(1, m.width-2) {
			shown = "..." + shown[len(shown)-max(1, m.width-5):]
		}
		line(shown)
		line(d.notice)
		line("Enter Stage directory  Ctrl+U Clear")
	case "upload-preparing":
		line("Holding the selected local directory identity...")
	case "review":
		rows, ok := m.browserReviewRows()
		if !ok {
			line("Enlarge terminal to review all content.")
			break
		}
		h := m.browserPanelHeight()
		if d.identity != nil {
			h = max(1, h-1)
		}
		start := min(d.offset, max(0, len(rows)-h))
		end := min(len(rows), start+h)
		for _, r := range rows[start:end] {
			line(r)
		}
		if end == len(rows) {
			if d.identity != nil {
				line("y Start reviewed HTTPS share  n Edit (default No)")
			} else {
				line("y Start loopback share  n Edit (default No)")
			}
		} else {
			line("Scroll through the complete content")
		}
		if len(rows) > h {
			line("j/k Scroll  PgUp/PgDn Page")
		}
		line("h Configure explicit private HTTPS")
		if d.identity != nil {
			if d.uploadDirectory == nil {
				line("u Choose upload-receive directory")
			} else {
				line("u Change directory  d Disable planned upload")
			}
		}
	case "preparing":
		line("Freezing selected file bytes and computing SHA256...")
	case "starting":
		if d.secureAddr != "" {
			line("Starting reviewed HTTPS listener...")
		} else {
			line("Starting loopback-only listener...")
		}
	case "qr-path":
		line("Export current browser link as local QR PNG")
		line("Absolute new .png destination:")
		shown := strconv.QuoteToASCII(d.qrPath)
		if len(shown) > max(1, m.width-2) {
			shown = "..." + shown[len(shown)-max(1, m.width-5):]
		}
		line(shown)
		line(d.notice)
		line("Enter Review  Ctrl+U Clear")
	case "qr-review":
		rows, ok := m.browserQRReviewRows()
		if !ok {
			line("Enlarge terminal or check the active share.")
			break
		}
		h := m.browserPanelHeight()
		start := min(d.offset, max(0, len(rows)-h))
		end := min(len(rows), start+h)
		for _, r := range rows[start:end] {
			line(r)
		}
		if end == len(rows) {
			line("y Save QR  n Edit (default No)")
		} else {
			line("Scroll through the complete QR review")
		}
		if len(rows) > h {
			line("j/k Scroll  PgUp/PgDn Page")
		}
	case "qr-saving":
		line("Saving private QR without overwrite...")
		line("Esc Stop share")
		return b.String()
	case "active":
		if d.secureAddr != "" {
			line("Private HTTPS preview link (recipient must trust certificate):")
		} else {
			line("Private link (plain HTTP, this device only):")
		}
		if m.width >= len(d.link) && m.height >= 8 && d.capabilityLive() {
			line(d.link)
		} else {
			line("Enlarge terminal to display the full private link.")
		}
		if d.uploadEnabled {
			line("Separate private upload link (one successful file, up to 64 MiB):")
			if d.capabilityLive() && validBrowserShareLinks(d.link, d.uploadLink, d.secureAddr, true) && m.width >= len(d.uploadLink) && m.height >= 12 {
				line(d.uploadLink)
			} else {
				line("Enlarge terminal to display the full upload link.")
			}
		}
		line("Expires: " + d.expiry.UTC().Format(time.RFC3339))
		if d.notice != "" {
			line(d.notice)
		}
		if d.capabilityLive() && m.width >= 42 && m.height >= 10 {
			if bindIsLoopback(d.secureAddr) {
				line("q Review save QR PNG (this device only)")
			} else {
				line("q Review save private HTTPS QR PNG")
			}
		}
		line("s Stop share (also Esc)")
	case "stopping":
		line("Stopping listener...")
		return b.String()
	case "result":
		line(d.notice)
		line("r New reviewed share")
	}
	line("Esc Back")
	return b.String()
}

// Review rows contain only fixed ASCII text and quoted user inputs.
func browserWrapRows(values []string, width int) []string {
	width = max(1, width-2)
	var rows []string
	for _, v := range values {
		for len(v) > width {
			rows = append(rows, v[:width])
			v = v[width:]
		}
		rows = append(rows, v)
	}
	return rows
}
func (m screen) browserPanelHeight() int { return max(1, m.height-6) }
