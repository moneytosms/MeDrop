package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const incomingReviewMode = "native incoming"

type incomingReviewState struct {
	phase, action, notice   string
	rows                    []client.IncomingNotice
	index, page             int
	policy, policyAvailable bool
	target                  client.IncomingNotice
	peer                    incomingPeerPolicyState
}
type incomingReviewReply struct {
	id                      int
	loading, ok             bool
	policy, policyAvailable bool
	rows                    []client.IncomingNotice
	notice                  string
}

func readIncomingPolicy(raw []byte) (bool, bool) {
	var cfg struct {
		Receiving map[string]json.RawMessage `json:"receiving"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return false, false
	}
	switch string(cfg.Receiving["require_approval"]) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}
func (m screen) openIncomingReview() (screen, tea.Cmd) {
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.mode, m.title, m.choices = incomingReviewMode, "Native incoming requests", nil
	m.incomingReview = incomingReviewState{phase: "loading"}
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		rows, e := client.ListIncoming(c, state)
		if e != nil {
			return incomingReviewReply{id: id, loading: true, notice: "Incoming requests unavailable. Retry after checking daemon support."}
		}
		raw, e := client.Call(c, state, "GET", "config", nil)
		policy, available := readIncomingPolicy(raw)
		if e != nil {
			available = false
		}
		return incomingReviewReply{id: id, loading: true, ok: true, rows: rows, policy: policy, policyAvailable: available}
	}
}
func (m screen) onIncomingReview(r incomingReviewReply) screen {
	if m.mode != incomingReviewMode || m.request != r.id {
		return m
	}
	d := &m.incomingReview
	if r.loading && d.phase == "loading" {
		if r.ok {
			*d = incomingReviewState{phase: "list", rows: r.rows, policy: r.policy, policyAvailable: r.policyAvailable}
		} else {
			*d = incomingReviewState{phase: "result", notice: r.notice}
		}
	} else if !r.loading && d.phase == "working" {
		*d = incomingReviewState{phase: "result", notice: r.notice}
	}
	return m
}
func incomingReviewLines(n client.IncomingNotice, action string) []string {
	q := strconv.QuoteToASCII
	dir := "private inbox"
	if n.ReceivingDirectory != "" {
		dir = q(n.ReceivingDirectory)
	}
	rows := []string{
		"Review " + action + " of one exact request",
		"Request: " + n.ID, "From: " + q(n.Peer),
	}
	if n.Fingerprint != "" {
		rows = append(rows, "Fingerprint: "+n.Fingerprint)
	}
	rows = append(rows,
		"Transfer key: "+q(n.TransferKey),
		"Name: "+q(n.Name), "Relative: "+q(n.Relative), "Kind: "+n.Kind, fmt.Sprintf("Bytes: %d", n.Size),
	)
	if n.Digest != "" {
		rows = append(rows, "SHA-256: "+n.Digest)
	}
	rows = append(rows,
		"Destination: "+dir, "Conflict policy: "+n.ConflictPolicy,
		fmt.Sprintf("Keep times: %t (%s)", n.PreserveTimes, q(n.Mtime)), fmt.Sprintf("Keep permissions: %t (%s)", n.PreservePermissions, q(n.Mode)),
		"State: "+n.State, "Expires: "+n.Expires.UTC().Format(time.RFC3339),
	)
	if action == "approve" {
		rows = append(rows, "Permits this item only. Delivery is not confirmed.")
		if n.ConflictPolicy == "replace" {
			rows = append(rows, "Configured replacement policy can overwrite an existing file.")
		}
	} else {
		rows = append(rows, "Blocks this request. Does not delete saved or staged bytes.")
	}
	return rows
}
func (m screen) incomingReviewPages() ([][]string, bool) {
	d := m.incomingReview
	if m.width < 32 || m.height < 8 {
		return nil, false
	}
	lines := incomingReviewLines(d.target, d.action)
	if d.phase == "policy-review" {
		lines = []string{"Review default native receiving policy", fmt.Sprintf("Require approval now: %t", d.policy), fmt.Sprintf("Require approval after save: %t", !d.policy)}
		if d.policy {
			lines = append(lines, "Turning default approval off restores automatic acceptance for permitted inheriting trusted senders, including queued items. Device overrides still apply.")
		} else {
			lines = append(lines, "Each inheriting native incoming item requires a separate approval. Device overrides still apply.")
		}
		lines = append(lines, "All existing incoming approval notices and leases are invalidated.", "This does not change peer trust or separate sync/browser/clipboard-offer paths.")
	}
	var wrapped []string
	for _, line := range lines {
		for len(line) > m.width-2 {
			wrapped = append(wrapped, line[:m.width-2])
			line = line[m.width-2:]
		}
		wrapped = append(wrapped, line)
	}
	var pages [][]string
	for len(wrapped) > 0 {
		n := min(m.height-5, len(wrapped))
		pages = append(pages, wrapped[:n])
		wrapped = wrapped[n:]
	}
	return pages, d.page >= 0 && d.page < len(pages)
}
func (m screen) submitIncomingReview() (screen, tea.Cmd) {
	d := m.incomingReview
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.incomingReview = incomingReviewState{phase: "working"}
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		fail := incomingReviewReply{id: id, notice: "Decision not confirmed. Reload requests before retrying."}
		if d.phase == "policy-review" {
			raw, e := client.Call(c, state, "POST", "config", map[string]any{"receiving": map[string]bool{"require_approval": !d.policy}})
			got, available := readIncomingPolicy(raw)
			if e != nil || !available || got == d.policy {
				fail.notice = "Policy change not confirmed. Reload before retrying."
				return fail
			}
			return incomingReviewReply{id: id, ok: true, notice: "Native receiving policy saved."}
		}
		if e := client.DecideIncoming(c, state, d.target, d.action); e != nil {
			return fail
		}
		return incomingReviewReply{id: id, ok: true, notice: "Incoming decision confirmed. Delivery is not confirmed."}
	}
}
func (m screen) incomingReviewKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.incomingReview
	if d.phase == "peer-policy" {
		return m.incomingPeerPolicyKey(k)
	}
	if k.Paste || k.Alt {
		return m, nil
	}
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if k.Type == tea.KeyEsc {
		if d.phase == "working" {
			return m, nil
		}
		if d.phase == "review" || d.phase == "policy-review" {
			d.phase = "list"
			d.target = client.IncomingNotice{}
			d.page = 0
			return m, nil
		}
		m.request++
		m.incomingReview = incomingReviewState{}
		m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
		return m, nil
	}
	switch d.phase {
	case "result":
		if k.String() == "r" {
			return m.openIncomingReview()
		}
	case "list":
		switch k.String() {
		case "r":
			return m.openIncomingReview()
		case "j", "down":
			d.index = min(d.index+1, max(0, len(d.rows)-1))
		case "k", "up":
			d.index = max(0, d.index-1)
		case "p":
			return m.openIncomingPeerPolicies()
		case "t":
			if d.policyAvailable {
				d.phase = "policy-review"
				d.page = 0
			}
		case "a", "d":
			if d.index >= len(d.rows) {
				return m, nil
			}
			n := d.rows[d.index]
			if !time.Now().Before(n.Expires) {
				d.notice = "Request expired. Reload."
				return m, nil
			}
			if k.String() == "a" && n.State == "pending" {
				d.action = "approve"
			} else if k.String() == "d" && (n.State == "pending" || n.State == "approved") {
				d.action = "decline"
			} else {
				return m, nil
			}
			d.phase, d.target, d.page = "review", n, 0
		}
	case "review", "policy-review":
		if k.String() == "n" || k.Type == tea.KeyEnter {
			d.phase = "list"
			d.target = client.IncomingNotice{}
			d.page = 0
			return m, nil
		}
		pages, ok := m.incomingReviewPages()
		if !ok {
			return m, nil
		}
		switch k.Type {
		case tea.KeyRight, tea.KeyPgDown:
			d.page = min(d.page+1, len(pages)-1)
		case tea.KeyLeft, tea.KeyPgUp:
			d.page = max(0, d.page-1)
		case tea.KeyRunes:
			if len(k.Runes) == 1 && k.Runes[0] == 'y' && d.page == len(pages)-1 {
				if d.phase == "review" && !time.Now().Before(d.target.Expires) {
					d.phase = "list"
					d.notice = "Request expired. Reload."
					return m, nil
				}
				return m.submitIncomingReview()
			}
		}
	}
	return m, nil
}
func (m screen) incomingReviewView() string {
	d := m.incomingReview
	if d.phase == "peer-policy" {
		return m.incomingPeerPolicyView()
	}
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line("Native incoming requests")
	switch d.phase {
	case "loading":
		line("Reading requests...")
	case "working":
		line("Submitting once...")
		return b.String()
	case "result":
		line(d.notice)
		line("r Reload")
	case "list":
		policy := "unknown"
		if d.policyAvailable {
			if d.policy {
				policy = "review required"
			} else {
				policy = "automatic for permitted peers"
			}
		}
		line("Default: " + policy)
		if len(d.rows) == 0 {
			line("No requests.")
		}
		count := max(1, m.height-8)
		start := d.index / count * count
		for i := start; i < len(d.rows) && i < start+count; i++ {
			n := d.rows[i]
			mark := "  "
			if i == d.index {
				mark = "> "
			}
			line(fmt.Sprintf("%s%s %s · %s", mark, n.State, strconv.QuoteToASCII(n.Name), strconv.QuoteToASCII(n.Peer)))
		}
		if d.notice != "" {
			line(d.notice)
		}
		line("j/k Move  a Review approval")
		line("d Review decline  r Refresh")
		line("p Per-device policies")
		if d.policyAvailable {
			line("t Review default policy change")
		}
	case "review", "policy-review":
		pages, ok := m.incomingReviewPages()
		if !ok {
			line("Enlarge the terminal to review.")
			break
		}
		for _, row := range pages[d.page] {
			line(row)
		}
		if d.page < len(pages)-1 {
			line(fmt.Sprintf("%d/%d  Right: next page", d.page+1, len(pages)))
		} else {
			line(fmt.Sprintf("%d/%d  y Confirm exact decision", d.page+1, len(pages)))
		}
		line("Enter, n, Esc: cancel review")
	}
	line("Esc Back")
	return b.String()
}
