package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type previewBatch struct {
	pick, page int
	selected   [maxSyncPreviewRows]bool
	notice     string
	cancel     context.CancelFunc
	prepared   *previewBatchPrepared
	outcome    []string
	stopping   bool
}

type previewBatchBytes struct {
	mu   sync.Mutex
	data [][]byte
}

func (b *previewBatchBytes) take() [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.data
	b.data = nil
	return d
}

func clearBatchBytes(d [][]byte) {
	for _, part := range d {
		clear(part)
	}
}

type previewBatchPrepared struct {
	id        int
	selection client.ReviewedCreateBatchRequest
	ticket    *client.PreparedCreateBatch
	bytes     *previewBatchBytes
	ctx       context.Context
}
type previewBatchFinished struct {
	id     int
	result client.CreateBatchResult
}
type previewBatchExpired int

func (m screen) previewCanBatch() bool {
	return m.previewCanPick() && len(m.syncDraft.previewCandidates) >= 2 && m.width >= 30 && m.height >= 10
}

func (m screen) endPreviewBatch() {
	b := m.syncDraft.batch
	if b.cancel != nil {
		b.cancel()
	}
	if b.prepared != nil {
		clearBatchBytes(b.prepared.bytes.take())
	}
}

func (m screen) selectedPreviewBatch() ([]syncPreviewCandidate, int64, bool) {
	var selected []syncPreviewCandidate
	var total int64
	seen := make(map[string]bool)
	for i, c := range m.syncDraft.previewCandidates {
		if i >= maxSyncPreviewRows {
			break
		}
		if !m.syncDraft.batch.selected[i] {
			continue
		}
		if !previewCreateBasename(c.name) || seen[c.name] || c.size < 0 || c.size > client.MaxReviewedCreateBytes-total {
			return nil, 0, false
		}
		seen[c.name] = true
		selected = append(selected, c)
		total += c.size
	}
	return selected, total, len(selected) >= 2 && len(selected) <= client.MaxReviewedCreateBatchItems
}

func (m screen) previewBatchKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.syncDraft
	if k.Paste {
		return m, nil
	}
	if (k.Type == tea.KeyEsc && d.phase != "batch-applying") ||
		(d.phase == "batch-review" && k.Type == tea.KeyRunes && string(k.Runes) == "n") {
		var ticket *client.PreparedCreateBatch
		if d.phase == "batch-review" && d.batch.prepared != nil {
			ticket = d.batch.prepared.ticket
		}
		m.endPreviewBatch()
		m.request++
		d.phase, d.batch = "result", previewBatch{}
		if ticket != nil {
			ctx := m.ctx
			return m, func() tea.Msg { ticket.Dismiss(ctx); return nil }
		}
		return m, nil
	}
	b := &d.batch
	switch d.phase {
	case "batch-pick":
		if !m.previewCanBatch() {
			return m, nil
		}
		switch k.String() {
		case "j", "down":
			b.pick = min(b.pick+1, len(d.previewCandidates)-1)
		case "k", "up":
			b.pick = max(0, b.pick-1)
		case " ":
			if b.selected[b.pick] {
				b.selected[b.pick] = false
				b.notice = ""
				break
			}
			if !m.previewBatchPickFits() {
				break
			}
			c := d.previewCandidates[b.pick]
			rows, total, _ := m.selectedPreviewBatch()
			if len(rows) >= client.MaxReviewedCreateBatchItems || c.size > client.MaxReviewedCreateBytes-total {
				b.notice = "Limit: 8 files and 16 MiB total."
				break
			}
			b.selected[b.pick] = true
			b.notice = ""
		}
		if k.Type == tea.KeyEnter {
			if _, _, ok := m.selectedPreviewBatch(); ok {
				d.phase, b.page = "batch-confirm", 0
			}
		}
	case "batch-confirm", "batch-review", "batch-result":
		if !m.previewCanBatch() {
			return m, nil
		}
		height := max(1, m.height-5)
		last := max(0, len(m.previewBatchLines())-height)
		switch k.String() {
		case "j", "down":
			b.page = min(b.page+1, last)
		case "k", "up":
			b.page = max(b.page-1, 0)
		case "pgdown":
			b.page = min(b.page+height, last)
		case "pgup":
			b.page = max(b.page-height, 0)
		}
		if k.Type == tea.KeyRunes && string(k.Runes) == "y" && b.page == last {
			if d.phase == "batch-confirm" {
				return m.preparePreviewBatch()
			}
			if d.phase == "batch-review" {
				return m.applyPreviewBatch()
			}
		}
	}
	return m, nil
}

func (m screen) preparePreviewBatch() (screen, tea.Cmd) {
	d := &m.syncDraft
	rows, _, ok := m.selectedPreviewBatch()
	if !ok {
		return m, nil
	}
	p := d.peers[d.index]
	ctx, cancel := context.WithCancel(m.ctx)
	d.batch.cancel = cancel
	m.request++
	id, state := m.request, m.state
	d.phase = "batch-preparing"
	q := client.SyncCreateReviewRequest{Peer: p.Name, Pin: p.Pin, Grant: d.grant, Source: d.previewSource}
	return m, func() tea.Msg {
		fail := previewBatchPrepared{id: id}
		batch := client.ReviewedCreateBatchRequest{Peer: q.Peer, Pin: q.Pin, Grant: q.Grant}
		var names []string
		var sizes []int64
		for _, row := range rows {
			names = append(names, row.name)
			sizes = append(sizes, row.size)
		}
		if client.ValidateReviewedCreateBatchSource(q, names) != nil {
			return fail
		}
		for _, row := range rows {
			q.Name = row.name
			review, err := client.ReviewSyncCreate(ctx, state, q)
			if err != nil || *review.Size != row.size || batch.Revision != "" && batch.Revision != review.Revision {
				return fail
			}
			batch.Revision = review.Revision
		}
		data, err := client.FreezeReviewedCreateBatch(q.Source, names, sizes)
		if err != nil {
			return fail
		}
		for i, row := range rows {
			sum := sha256.Sum256(data[i])
			batch.Items = append(batch.Items, client.ReviewedCreateBatchItem{Name: row.name, Size: row.size, Digest: hex.EncodeToString(sum[:])})
		}
		ticket, err := client.PrepareReviewedCreateBatch(ctx, state, batch)
		if err != nil || ctx.Err() != nil {
			clearBatchBytes(data)
			return fail
		}
		expiry, stop := context.WithDeadline(ctx, ticket.Expires())
		buf := &previewBatchBytes{data: data}
		context.AfterFunc(expiry, func() { defer stop(); clearBatchBytes(buf.take()) })
		return previewBatchPrepared{id: id, selection: batch, ticket: ticket, bytes: buf, ctx: expiry}
	}
}

func (m screen) onPreviewBatchPrepared(r previewBatchPrepared) (screen, tea.Cmd) {
	d := &m.syncDraft
	if m.mode != syncDraftMode || m.request != r.id || d.phase != "batch-preparing" {
		if r.bytes != nil {
			clearBatchBytes(r.bytes.take())
		}
		return m, nil
	}
	if r.ticket == nil || r.ctx.Err() != nil {
		m.endPreviewBatch()
		d.phase, d.batch = "batch-result", previewBatch{outcome: []string{"Could not prepare all selected files. No files were sent."}}
		return m, nil
	}
	d.phase, d.batch.prepared, d.batch.page = "batch-review", &r, 0
	return m, tea.Tick(time.Until(r.ticket.Expires()), func(time.Time) tea.Msg { return previewBatchExpired(r.id) })
}
func (m screen) onPreviewBatchExpired(id previewBatchExpired) screen {
	if m.request == int(id) && m.syncDraft.phase == "batch-review" {
		m.endPreviewBatch()
		m.syncDraft.phase, m.syncDraft.batch = "batch-result", previewBatch{outcome: []string{"Review expired. No files were sent."}}
	}
	return m
}
func (m screen) applyPreviewBatch() (screen, tea.Cmd) {
	b := m.syncDraft.batch.prepared
	if b.ctx.Err() != nil {
		return m.onPreviewBatchExpired(previewBatchExpired(m.request)), nil
	}
	m.request++
	id := m.request
	m.syncDraft.phase = "batch-applying"
	return m, func() tea.Msg {
		data := b.bytes.take()
		defer clearBatchBytes(data)
		if data == nil {
			return previewBatchFinished{id: id}
		}
		r, _ := b.ticket.Apply(b.ctx, data)
		return previewBatchFinished{id: id, result: r}
	}
}

// Stop scheduling further items while keeping the result screen alive.
// The recipient may already have published the current file.
func (m screen) stopPreviewBatch() screen {
	b := &m.syncDraft.batch
	if !b.stopping && b.cancel != nil {
		b.stopping = true
		b.cancel()
	}
	return m
}

func (m screen) onPreviewBatchFinished(r previewBatchFinished) screen {
	d := &m.syncDraft
	if m.request != r.id || d.phase != "batch-applying" {
		return m
	}
	b := d.batch.prepared
	out := []string{"Inspect the recipient before any new attempt. No automatic retry."}
	for i, item := range b.selection.Items {
		status := "Not attempted"
		if i < r.result.Confirmed {
			status = "Confirmed created"
		} else if i == r.result.Confirmed && r.result.Uncertain {
			status = "Unconfirmed"
		}
		out = append(out, fmt.Sprintf("%s: %s", status, strconv.QuoteToASCII(item.Name)), "Result ID: "+b.ticket.ResultID(i))
	}
	m.endPreviewBatch()
	d.phase, d.batch = "batch-result", previewBatch{outcome: out}
	return m
}

func (m screen) previewBatchPickFits() bool {
	d := m.syncDraft
	return m.previewCanBatch() && len(strconv.QuoteToASCII(d.previewCandidates[d.batch.pick].name)) <= m.width*(m.height-8)
}

func (m screen) previewBatchLines() []string {
	d := m.syncDraft
	b := d.batch
	var lines []string
	switch d.phase {
	case "batch-confirm":
		p := d.peers[d.index]
		lines = []string{"Recipient: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Pin, "Grant: " + strconv.QuoteToASCII(d.grant), "Folder: " + strconv.QuoteToASCII(d.previewSource)}
		rows, _, _ := m.selectedPreviewBatch()
		for _, row := range rows {
			lines = append(lines, fmt.Sprintf("%d bytes: %s", row.size, strconv.QuoteToASCII(row.name)))
		}
		lines = append(lines, "Preparation sends metadata only, not file contents.")
	case "batch-review":
		p := b.prepared
		lines = []string{"Recipient: " + strconv.QuoteToASCII(p.selection.Peer), "Fingerprint: " + p.selection.Pin, "Grant: " + strconv.QuoteToASCII(p.selection.Grant), "Grant revision: " + p.selection.Revision, "Expires: " + p.ticket.Expires().UTC().Format(time.RFC3339)}
		for i, item := range p.selection.Items {
			lines = append(lines, fmt.Sprintf("%d bytes: %s", item.Size, strconv.QuoteToASCII(item.Name)), "SHA-256: "+item.Digest, "Result ID: "+p.ticket.ResultID(i))
		}
		lines = append(lines, "Creates run in order, never replace files, and stop on the first unconfirmed result. Earlier files can remain.")
	case "batch-result":
		lines = b.outcome
	}
	wrapped := []string{}
	width := max(1, m.width)
	for _, line := range lines {
		for len(line) > width {
			wrapped = append(wrapped, line[:width])
			line = line[width:]
		}
		wrapped = append(wrapped, line)
	}
	return wrapped
}
func (m screen) previewBatchView() string {
	d, b := m.syncDraft, m.syncDraft.batch
	var out strings.Builder
	line := func(s string) { fmt.Fprintln(&out, m.fit(s)) }
	line("Reviewed file batch")
	switch d.phase {
	case "batch-preparing":
		line("Preparing. No files are being sent.")
	case "batch-applying":
		if b.stopping {
			line("Stopping later files. The current result may be unknown.")
		} else {
			line("Waiting for confirmed creations.")
			line("Esc or Ctrl+C: stop later files and show results.")
		}
		line("If interrupted, inspect the recipient.")
		return out.String()
	case "batch-pick":
		rows, total, ok := m.selectedPreviewBatch()
		line(fmt.Sprintf("Selected: %d | %d bytes", len(rows), total))
		if m.previewBatchPickFits() {
			item := d.previewCandidates[b.pick]
			line(fmt.Sprintf("File %d / %d | %d bytes", b.pick+1, len(d.previewCandidates), item.size))
			label := strconv.QuoteToASCII(item.name)
			if b.selected[b.pick] {
				line("Included")
			}
			for len(label) > m.width {
				line(label[:m.width])
				label = label[m.width:]
			}
			line(label)
			line("Space Toggle  j/k Select")
		} else {
			line("Enlarge to see full name.")
		}
		if b.notice != "" {
			line(b.notice)
		}
		if ok {
			line("Enter Review")
		}
	default:
		if !m.previewCanBatch() {
			line("Enlarge terminal to review.")
			break
		}
		rows, height := m.previewBatchLines(), max(1, m.height-5)
		start := min(b.page, max(0, len(rows)-height))
		end := min(len(rows), start+height)
		for _, r := range rows[start:end] {
			line(r)
		}
		if end == len(rows) {
			if d.phase == "batch-confirm" {
				line("y Prepare")
			}
			if d.phase == "batch-review" {
				line("y Create selected files")
			}
		}
		line("j/k Scroll  PgUp/PgDn")
	}
	if d.phase == "batch-review" {
		line("n Dismiss review  esc Back")
	} else {
		line("esc Back")
	}
	return out.String()
}
