package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	"deviceshare/internal/paircard"
	tea "github.com/charmbracelet/bubbletea"
)

const pairIssuerMode = "Private pairing offer"

type issuerDraft struct {
	phase, id, raw, notice, path string
	offer                        paircard.RemoteOfferCard
	peer                         paircard.Card
	offset                       int
}
type issuerReply struct {
	request                 int
	action, notice, id, raw string
	offer                   paircard.RemoteOfferCard
	peer                    paircard.Card
	ok                      bool
}
type issuerExpired string

func (m screen) openIssuer() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = pairIssuerMode, pairIssuerMode, nil
	m.target = choice{}
	m.issuer = issuerDraft{phase: "start"}
	return m, nil
}
func validIssuerID(s string) bool {
	return len(s) >= 16 && len(s) <= 80 && !strings.ContainsFunc(s, func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7') })
}
func (m screen) issuerStart() (screen, tea.Cmd) {
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.issuer.phase = "starting"
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		raw, e := client.Call(c, state, http.MethodPost, "pair/remote/start", map[string]any{"allow_private_listener": true, "ttl_seconds": 180})
		failure := issuerReply{request: id, action: "start", notice: "Start not confirmed. An offer may remain active until expiry."}
		var v struct {
			ID      string    `json:"id"`
			Card    string    `json:"offer_card"`
			Code    string    `json:"code"`
			Expires time.Time `json:"expires_at"`
		}
		if e != nil || json.Unmarshal(raw, &v) != nil || !validIssuerID(v.ID) {
			return failure
		}
		o, e := paircard.ParseRemoteOffer(v.Card)
		if e != nil || o.Code != v.Code || !o.ExpiresAt.Equal(v.Expires) || !time.Now().Before(o.ExpiresAt) || o.ExpiresAt.After(time.Now().Add(181*time.Second)) {
			failure.id = v.ID
			return failure
		}
		return issuerReply{request: id, action: "start", ok: true, id: v.ID, raw: v.Card, offer: o}
	}
}
func (m screen) issuerRemote(action string) (screen, tea.Cmd) {
	d := m.issuer
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.issuer.phase = action + "ing"
	m.issuer.notice = ""
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		raw, e := client.Call(c, state, http.MethodPost, "pair/remote/"+action, map[string]string{"id": d.id})
		out := issuerReply{request: id, action: action, id: d.id, notice: "Request not confirmed. The offer may remain active until expiry."}
		if e != nil {
			return out
		}
		if action == "cancel" {
			if strings.TrimSpace(string(raw)) != "{}" {
				return out
			}
			out.ok = true
			out.notice = "Private offer cancelled."
			return out
		}
		var v struct {
			Status  string         `json:"status"`
			Peer    *paircard.Card `json:"peer"`
			Expires time.Time      `json:"expires_at"`
		}
		if json.Unmarshal(raw, &v) != nil {
			return out
		}
		if v.Status == "waiting" && v.Peer == nil && v.Expires.Equal(d.offer.ExpiresAt) {
			out.ok = true
			out.notice = "Waiting for claim."
			return out
		}
		if v.Status == "verify_fingerprints_on_both_devices" && v.Peer != nil && d.offer.Identity.Fingerprint != "" && v.Expires.Equal(d.offer.ExpiresAt) && v.Peer.Fingerprint != d.offer.Identity.Fingerprint {
			wire, err := paircard.Encode(*v.Peer)
			if err != nil {
				return out
			}
			peer, err := paircard.Parse(wire)
			if err != nil || peer != *v.Peer {
				return out
			}
			for _, s := range []string{peer.Name, peer.Address} {
				if d.offer.Code != "" && strings.Contains(strings.ToLower(s), strings.ToLower(d.offer.Code)) {
					return out
				}
			}
			out.ok = true
			out.peer = peer
			out.notice = "Claim confirmed; trust was NOT added."
			return out
		}
		return out
	}
}
func (m screen) issuerExport() (screen, tea.Cmd) {
	d := m.issuer
	m.request++
	id := m.request
	m.issuer.phase = "saving"
	return m, func() tea.Msg {
		out := issuerReply{request: id, action: "export", notice: "QR not saved. Choose a new local filename and active offer."}
		if !time.Now().Before(d.offer.ExpiresAt) || d.raw == "" {
			return out
		}
		path, err := filepath.Abs(d.path)
		if err != nil || d.path == "" || strings.ContainsAny(d.path, "\x00\r\n") || !filepath.IsLocal(filepath.Base(path)) || runtime.GOOS == "windows" && strings.HasPrefix(path, `\\`) {
			return out
		}
		img, err := paircard.RemoteOfferPNG(d.offer)
		if err != nil || !time.Now().Before(d.offer.ExpiresAt) || client.SavePrivateQRPNG(path, img) != nil {
			return out
		}
		out.ok = true
		out.notice = "QR saved without overwrite. Share only with the intended recipient."
		return out
	}
}
func (m screen) onIssuer(r issuerReply) (screen, tea.Cmd) {
	d := &m.issuer
	if m.mode != pairIssuerMode || m.request != r.request {
		return m, nil
	}
	switch r.action {
	case "start":
		if d.phase != "starting" {
			return m, nil
		}
		if !r.ok {
			if r.id != "" {
				d.id, d.phase = r.id, "unknown"
			} else {
				d.phase = "result"
			}
			d.notice = r.notice
			return m, nil
		}
		d.id, d.raw, d.offer, d.phase = r.id, r.raw, r.offer, "active"
		return m, tea.Tick(time.Until(r.offer.ExpiresAt), func(time.Time) tea.Msg { return issuerExpired(r.id) })
	case "cancel":
		if d.phase != "canceling" {
			return m, nil
		}
		if r.ok {
			m.issuer = issuerDraft{phase: "result", notice: r.notice}
		} else {
			d.phase, d.notice, d.raw = "unknown", r.notice, ""
		}
	case "status":
		if d.phase != "statusing" {
			return m, nil
		}
		if !r.ok {
			d.phase, d.notice, d.raw = "unknown", r.notice, ""
		} else if r.peer.Fingerprint != "" {
			d.peer, d.phase, d.notice, d.raw = r.peer, "peer", r.notice, ""
			d.offer.Code = ""
		} else {
			d.phase, d.notice = "active", r.notice
		}
	case "export":
		if d.phase != "saving" {
			return m, nil
		}
		d.phase, d.notice, d.path = "active", r.notice, ""
	}
	return m, nil
}
func (m screen) onIssuerExpired(id issuerExpired) screen {
	if m.mode == pairIssuerMode && m.issuer.id == string(id) && m.issuer.phase != "peer" {
		m.request++
		m.issuer = issuerDraft{phase: "result", notice: "Private offer expired. Ask for a fresh offer."}
	}
	return m
}
func (m screen) issuerReviewRows() ([]string, bool) {
	d := m.issuer
	if m.width < 42 || m.height < 10 {
		return nil, false
	}
	var values []string
	switch d.phase {
	case "start":
		values = []string{"Start a temporary private-network pairing listener?", "Uses the daemon's explicitly configured private bind.", "Expires in 3 minutes. Does not trust anyone.", "y Start  n Back (default No)"}
	case "cancel":
		values = []string{"Cancel this exact temporary offer?", "y Cancel offer  n Back (default No)"}
	case "export-review":
		values = []string{"Save a live bearer-credential QR as a new local file?", "Path: " + strconv.QuoteToASCII(d.path), "No overwrite. Share only with intended recipient.", "y Save QR  n Edit (default No)"}
	case "peer":
		values = []string{"Claim confirmed. Trust was NOT added.", "Peer: " + strconv.QuoteToASCII(d.peer.Name), "Transfer: " + strconv.QuoteToASCII(d.peer.Address), "Fingerprint: " + d.peer.Fingerprint, "P opens separate manual trust review."}
	default:
		return nil, false
	}
	rows := []string{}
	for _, s := range values {
		for len(s) > m.width-2 {
			rows = append(rows, s[:m.width-2])
			s = s[m.width-2:]
		}
		rows = append(rows, s)
	}
	return rows, len(rows)+5 <= m.height
}
func (m screen) issuerKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.issuer
	if k.Alt || k.Paste && d.phase != "export-edit" {
		return m, nil
	}
	if !d.offer.ExpiresAt.IsZero() && !time.Now().Before(d.offer.ExpiresAt) && d.phase != "peer" {
		return m.onIssuerExpired(issuerExpired(d.id)), nil
	}
	if !k.Paste {
		switch k.String() {
		case "ctrl+c", "esc":
			switch d.phase {
			case "starting", "statusing", "canceling", "saving":
				return m, nil
			case "active", "reveal", "unknown", "export-edit", "export-review", "cancel":
				d.phase = "cancel"
				return m, nil
			}
			m.request++
			m.issuer = issuerDraft{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			if k.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m, nil
		}
	}
	switch d.phase {
	case "start", "cancel", "export-review":
		if k.String() == "n" || k.String() == "enter" {
			switch d.phase {
			case "start":
				m.issuer = issuerDraft{}
				m.mode, m.title, m.body = "", "Overview", "Choose a view."
			case "cancel":
				if d.raw == "" {
					d.phase = "unknown"
				} else {
					d.phase = "active"
				}
			case "export-review":
				d.phase = "export-edit"
			}
			return m, nil
		}
		if k.String() == "y" && k.Type == tea.KeyRunes && len(k.Runes) == 1 {
			if _, ok := m.issuerReviewRows(); !ok {
				return m, nil
			}
			switch d.phase {
			case "start":
				return m.issuerStart()
			case "cancel":
				if validIssuerID(d.id) {
					return m.issuerRemote("cancel")
				}
			case "export-review":
				return m.issuerExport()
			}
		}
	case "active", "unknown", "reveal":
		switch k.String() {
		case "x":
			if d.phase == "unknown" {
				m.request++
				m.issuer = issuerDraft{}
				m.mode, m.title, m.body, m.page = "", "Overview", "Private offer cancellation was not confirmed; it may remain active until expiry.", 0
				return m, nil
			}
		case "r":
			if validIssuerID(d.id) {
				return m.issuerRemote("status")
			}
		case "c":
			d.phase = "cancel"
		case "v":
			if d.phase == "reveal" {
				d.phase = "active"
			} else if d.raw != "" {
				d.phase, d.offset = "reveal", 0
			}
		case "e":
			if d.raw != "" {
				d.phase, d.path = "export-edit", ""
			}
		case "j", "down":
			if d.phase == "reveal" {
				d.offset++
			}
		case "k", "up":
			if d.offset > 0 {
				d.offset--
			}
		}
	case "export-edit":
		switch k.Type {
		case tea.KeyEnter:
			if !k.Paste && d.path != "" && !strings.ContainsAny(d.path, "\x00\r\n") {
				d.phase = "export-review"
			}
		case tea.KeyCtrlU:
			d.path = ""
		case tea.KeyBackspace:
			if len(d.path) > 0 {
				_, n := utf8.DecodeLastRuneInString(d.path)
				d.path = d.path[:len(d.path)-n]
			}
		case tea.KeyRunes, tea.KeySpace:
			s := string(k.Runes)
			if k.Type == tea.KeySpace {
				s = " "
			}
			if len(d.path)+len(s) <= 4096 && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n") {
				d.path += s
			} else {
				d.path = ""
				d.notice = "Path cleared: invalid or too long."
			}
		}
	case "peer":
		if k.String() == "P" {
			if _, ok := m.issuerReviewRows(); ok {
				p := d.peer
				m.issuer = issuerDraft{}
				m, cmd := m.beginTrust(trustConfirmPair)
				m.trust.values = [3]string{p.Name, p.Address, p.Fingerprint}
				return m, cmd
			}
		}
	}
	return m, nil
}
func (m screen) issuerView() string {
	d := m.issuer
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(pairIssuerMode)
	if d.notice != "" {
		line(d.notice)
	}
	if !d.offer.ExpiresAt.IsZero() && !time.Now().Before(d.offer.ExpiresAt) && d.phase != "peer" {
		line("Offer expired.")
		return b.String()
	}
	switch d.phase {
	case "start", "cancel", "export-review", "peer":
		rows, ok := m.issuerReviewRows()
		if !ok {
			line("Enlarge terminal to review.")
		} else {
			for _, r := range rows {
				line(r)
			}
		}
	case "active", "unknown":
		if !d.offer.ExpiresAt.IsZero() {
			line("Expiry: " + d.offer.ExpiresAt.UTC().Format(time.RFC3339))
		}
		if d.raw != "" {
			line("v Reveal card  e Export private QR")
		}
		line("r Refresh status  c Cancel offer")
		if d.phase == "unknown" {
			line("x Leave without confirming cancellation (expires automatically)")
		}
	case "reveal":
		line("Private credential. Share only with intended recipient.")
		line("Code: " + d.offer.Code)
		width := max(1, m.width-2)
		var rows []string
		raw := d.raw
		for len(raw) > width {
			rows = append(rows, raw[:width])
			raw = raw[width:]
		}
		rows = append(rows, raw)
		height := max(1, m.height-7)
		start := min(d.offset, max(0, len(rows)-height))
		for _, r := range rows[start:min(len(rows), start+height)] {
			line(r)
		}
		line("j/k Scroll; v Hide; e Export QR")
	case "export-edit":
		line("New local QR filename (not shared automatically):")
		line(strconv.QuoteToASCII(d.path))
		line("Enter Review  Ctrl+U Clear")
	case "starting", "statusing", "canceling", "saving":
		line("Working…")
		return b.String()
	}
	line("Esc Back / cancel active offer")
	return b.String()
}
