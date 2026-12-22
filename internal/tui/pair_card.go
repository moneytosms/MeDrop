package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	"deviceshare/internal/paircard"
	tea "github.com/charmbracelet/bubbletea"
)

const pairCardMode = "Inspect a pairing card"

type pairCardDraft struct {
	phase, raw, notice, claim string
	identity                  paircard.Card
	expiry                    time.Time
	version                   int
}
type pairCardResult struct {
	id int
	ok bool
}

func (m screen) openPairCard() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = pairCardMode, pairCardMode, nil
	m.target = choice{}
	m.pairCard = pairCardDraft{phase: "input"}
	return m, nil
}
func inspectTUIpairCard(raw string) (pairCardDraft, bool) {
	raw = strings.TrimSuffix(strings.TrimSuffix(raw, "\n"), "\r")
	if raw == "" || len(raw) > paircard.MaxCard || strings.ContainsAny(raw, "\r\n#") || strings.TrimSpace(raw) != raw {
		return pairCardDraft{}, false
	}
	d := pairCardDraft{phase: "review"}
	if c, e := paircard.Parse(raw); e == nil {
		d.version, d.identity = 1, c
		return d, true
	}
	var code string
	if c, e := paircard.ParseOffer(raw); e == nil {
		d.version, d.identity, d.expiry, code = 2, c.Identity, c.ExpiresAt, c.Code
	} else if c, e := paircard.ParseRemoteOffer(raw); e == nil {
		d.version, d.identity, d.expiry, d.claim, code, d.raw = 3, c.Identity, c.ExpiresAt, c.ClaimAddress, c.Code, raw
	} else {
		return pairCardDraft{}, false
	}
	// Do not echo a credential even if an untrusted issuer put it in a label.
	for _, s := range []string{d.identity.Name, d.identity.Address, d.identity.Fingerprint, d.claim} {
		if strings.Contains(strings.ToLower(s), strings.ToLower(code)) {
			return pairCardDraft{}, false
		}
	}
	return d, true
}
func (m screen) pairCardRows() ([]string, bool) {
	d := m.pairCard
	if m.width < 42 || m.height < 10 || d.version < 1 || d.version > 3 {
		return nil, false
	}
	values := []string{fmt.Sprintf("Pair card v%d (not independently verified)", d.version), "Device: " + strconv.QuoteToASCII(d.identity.Name), "Transfer: " + strconv.QuoteToASCII(d.identity.Address), "Fingerprint: " + d.identity.Fingerprint}
	if !d.expiry.IsZero() {
		values = append(values, "Expiry: "+d.expiry.Format(time.RFC3339))
		if !time.Now().Before(d.expiry) {
			values = append(values, "Expired on this clock.")
		}
	}
	if d.version == 3 {
		values = append(values, "Private claim endpoint: "+strconv.QuoteToASCII(d.claim))
	}
	switch d.phase {
	case "connected":
		values = append(values, "Private claim confirmed. Trust was NOT added.", "Enter opens separate manual trust review.")
	case "confirm":
		values = append(values, "One private connection sends this device's identity.", "y Connect once; n Back (default No)")
	case "review":
		if d.version == 1 {
			values = append(values, "Enter opens separate manual trust review.")
		} else if d.version == 2 {
			values = append(values, "Local offer: claim on issuing daemon; inspection only.")
		} else {
			values = append(values, "c Review private connection; verify the fingerprint.")
		}
	}
	rows := []string{}
	for _, s := range values {
		for len(s) > m.width-2 {
			rows = append(rows, s[:m.width-2])
			s = s[m.width-2:]
		}
		rows = append(rows, s)
	}
	return rows, len(rows)+4 <= m.height
}
func (m screen) pairCardKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.pairCard
	if k.Alt {
		return m, nil
	}
	if !k.Paste {
		if k.String() == "ctrl+c" {
			m.pairCard = pairCardDraft{}
			return m, tea.Quit
		}
		if k.String() == "esc" {
			if d.phase == "working" {
				return m, nil
			}
			m.request++
			m.pairCard = pairCardDraft{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			return m, nil
		}
	}
	if k.Paste && d.phase != "input" {
		return m, nil
	}
	switch d.phase {
	case "input":
		if !k.Paste && k.String() == "enter" {
			parsed, ok := inspectTUIpairCard(d.raw)
			if !ok {
				d.raw = ""
				d.notice = "Invalid pairing card. Paste a fresh URI."
				return m, nil
			}
			m.pairCard = parsed
			return m, nil
		}
		if !k.Paste && k.String() == "ctrl+u" {
			d.raw = ""
			d.notice = ""
			return m, nil
		}
		if k.Type == tea.KeyRunes {
			s := string(k.Runes)
			if len(d.raw)+len(s) <= paircard.MaxCard+2 {
				d.raw += s
				d.notice = ""
			} else {
				d.raw = ""
				d.notice = "Card exceeds limit. Paste a fresh URI."
			}
		}
	case "review", "connected":
		if _, ok := m.pairCardRows(); !ok {
			return m, nil
		}
		if k.String() == "enter" && (d.version == 1 || d.phase == "connected") {
			c := d.identity
			m.pairCard = pairCardDraft{}
			m, cmd := m.beginTrust(trustConfirmPair)
			m.trust.values = [3]string{c.Name, c.Address, c.Fingerprint}
			return m, cmd
		}
		if k.String() == "c" && d.version == 3 && d.phase == "review" && time.Now().Before(d.expiry) {
			d.phase = "confirm"
		}
	case "confirm":
		if k.String() == "n" || k.String() == "enter" {
			d.phase = "review"
			return m, nil
		}
		if k.Type != tea.KeyRunes || len(k.Runes) != 1 || k.Runes[0] != 'y' || !time.Now().Before(d.expiry) {
			return m, nil
		}
		if _, ok := m.pairCardRows(); !ok {
			return m, nil
		}
		raw, identity := d.raw, d.identity
		m.request++
		id, ctx, state := m.request, m.ctx, m.state
		d.phase, d.raw = "working", ""
		return m, func() tea.Msg {
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			reply, err := client.Call(c, state, http.MethodPost, "pair/remote/redeem", map[string]any{"allow_private_connection": true, "offer_card": raw})
			var v struct {
				Status string        `json:"status"`
				Peer   paircard.Card `json:"peer"`
			}
			return pairCardResult{id: id, ok: err == nil && json.Unmarshal(reply, &v) == nil && v.Status == "verify_fingerprints_on_both_devices" && v.Peer == identity}
		}
	}
	return m, nil
}
func (m screen) onPairCard(r pairCardResult) screen {
	if m.mode != pairCardMode || m.request != r.id || m.pairCard.phase != "working" {
		return m
	}
	if r.ok {
		m.pairCard.phase = "connected"
	} else {
		m.pairCard = pairCardDraft{phase: "result", notice: "Claim not confirmed. Ask for a new offer; trust was not added."}
	}
	return m
}
func (m screen) pairCardView() string {
	d := m.pairCard
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(pairCardMode)
	if d.notice != "" {
		line(d.notice)
	}
	switch d.phase {
	case "input":
		line("Paste one card URI. Contents hidden.")
		line(fmt.Sprintf("%d bytes  Enter Inspect  Ctrl+U Clear", len(d.raw)))
	case "review", "confirm", "connected":
		rows, ok := m.pairCardRows()
		if !ok {
			line("Enlarge terminal to read the full identity.")
		} else {
			for _, r := range rows {
				line(r)
			}
		}
	case "working":
		line("Claiming once. No trust change.")
		return b.String()
	}
	line("Esc Back")
	return b.String()
}
