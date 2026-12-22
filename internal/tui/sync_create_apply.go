package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"runtime"
	"strconv"
	"sync"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func reviewedCreateAvailable() bool { return runtime.GOOS == "linux" }

// The worker or the draft owns the snapshot, never both. Expiry and cancellation
// discard an unsubmitted snapshot, without touching a buffer in use by Apply.
type applyCreateBytes struct {
	mu   sync.Mutex
	data []byte
}

func (b *applyCreateBytes) take() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.data
	b.data = nil
	return d
}

func (b *applyCreateBytes) discard() { clear(b.take()) }

type applyCreateDraft struct {
	cancel        context.CancelFunc
	ctx           context.Context
	ticket        *client.PreparedCreate
	snapshot      *applyCreateBytes
	review        client.ReviewedCreateRequest
	suggestedSize *int64
}

type applyCreatePrepared struct {
	id       int
	ticket   *client.PreparedCreate
	snapshot *applyCreateBytes
	review   client.ReviewedCreateRequest
}
type applyCreateExpired int
type applyCreateFinished struct {
	id int
	ok bool
}

func (m screen) openApplyCreateDraft() (screen, tea.Cmd) {
	m, cmd := m.openOneCreateDraft()
	ctx, cancel := context.WithCancel(m.ctx)
	m.syncDraft.applyCreate = &applyCreateDraft{ctx: ctx, cancel: cancel}
	return m, cmd
}

func (m screen) endApplyCreate() {
	if a := m.syncDraft.applyCreate; a != nil {
		a.cancel()
		if a.snapshot != nil {
			a.snapshot.discard()
		}
	}
}

func (m screen) prepareApplyCreate() (screen, tea.Cmd) {
	d, a := m.syncDraft, m.syncDraft.applyCreate
	if a == nil || d.phase != "confirm" || d.index < 0 || d.index >= len(d.peers) {
		return m, nil
	}
	p := d.peers[d.index]
	q := client.SyncCreateReviewRequest{Peer: p.Name, Pin: p.Pin, Grant: d.grant, Source: d.source, Name: d.createName}
	if d.copyAs {
		q.SourceName, q.Name = d.createName, d.createAs
	}
	m.request++
	id, state, ctx := m.request, m.state, a.ctx
	m.syncDraft.phase = "preparing"
	return m, func() tea.Msg {
		result := applyCreatePrepared{id: id}
		observed, err := client.ReviewSyncCreate(ctx, state, q)
		if err != nil || ctx.Err() != nil || *observed.Size > client.MaxReviewedCreateBytes ||
			a.suggestedSize != nil && *observed.Size != *a.suggestedSize {
			return result
		}
		sourceName := q.Name
		if q.SourceName != "" {
			sourceName = q.SourceName
		}
		data, err := client.FreezeReviewedCreateFile(q.Source, sourceName, *observed.Size)
		if err != nil {
			return result
		}
		sum := sha256.Sum256(data)
		review := client.ReviewedCreateRequest{Peer: q.Peer, Pin: q.Pin, Grant: q.Grant,
			Revision: observed.Revision, Name: q.Name, Size: int64(len(data)), Digest: hex.EncodeToString(sum[:])}
		ticket, err := client.PrepareReviewedCreate(ctx, state, review)
		if err != nil || ctx.Err() != nil {
			clear(data)
			return result
		}
		expiry, stop := context.WithDeadline(ctx, ticket.Expires())
		snapshot := &applyCreateBytes{data: data}
		context.AfterFunc(expiry, func() {
			defer stop()
			snapshot.discard()
		})
		return applyCreatePrepared{id: id, ticket: ticket, snapshot: snapshot, review: review}
	}
}

func (m screen) onApplyCreatePrepared(r applyCreatePrepared) (screen, tea.Cmd) {
	a := m.syncDraft.applyCreate
	if m.mode != syncDraftMode || m.request != r.id || m.syncDraft.phase != "preparing" || a == nil {
		if r.snapshot != nil {
			r.snapshot.discard()
		}
		return m, nil
	}
	if r.ticket == nil {
		return m.finishApplyCreate("Could not prepare one new file (limit 16 MiB). No file was sent."), nil
	}
	if !time.Now().Before(r.ticket.Expires()) {
		r.snapshot.discard()
		return m.finishApplyCreate("Review expired. No file was sent."), nil
	}
	// Keep prior Bubble Tea models immutable; the bytes holder is synchronized
	// separately so expiry can clean it concurrently.
	next := *a
	next.ticket, next.snapshot, next.review = r.ticket, r.snapshot, r.review
	m.syncDraft.applyCreate = &next
	m.syncDraft.phase, m.syncDraft.createPage = "apply-review", 0
	return m, tea.Tick(time.Until(r.ticket.Expires()), func(time.Time) tea.Msg { return applyCreateExpired(r.id) })
}

func (m screen) applyCreateFits() bool { return m.width >= 25 && m.height >= 8 }

func (m screen) applyCreateKey(k tea.KeyMsg) (screen, tea.Cmd) {
	a := m.syncDraft.applyCreate
	if k.Paste || m.syncDraft.phase != "apply-review" || a == nil || a.ticket == nil {
		return m, nil
	}
	if !time.Now().Before(a.ticket.Expires()) {
		return m.finishApplyCreate("Review expired. No file was sent."), nil
	}
	height := m.oneCreateHeight()
	last := max(0, len(m.oneCreateRows())-height)
	pos := min(m.syncDraft.createPage, last)
	switch k.String() {
	case "j", "down":
		m.syncDraft.createPage = min(pos+1, last)
	case "k", "up":
		m.syncDraft.createPage = max(pos-1, 0)
	case "pgdown":
		m.syncDraft.createPage = min(pos+height, last)
	case "pgup":
		m.syncDraft.createPage = max(pos-height, 0)
	case "n":
		return m.finishApplyCreate("Canceled. No file was sent."), nil
	case "y":
		if !m.applyCreateFits() || pos != last || k.Type != tea.KeyRunes || len(k.Runes) != 1 || k.Runes[0] != 'y' {
			return m, nil
		}
		m.request++
		m.syncDraft.phase = "applying"
		id := m.request
		return m, func() tea.Msg {
			data := a.snapshot.take()
			defer clear(data)
			if data == nil || a.ctx.Err() != nil {
				return applyCreateExpired(id)
			}
			err := a.ticket.Apply(a.ctx, data)
			return applyCreateFinished{id: id, ok: err == nil}
		}
	}
	return m, nil
}

func (m screen) onApplyCreateExpired(id applyCreateExpired) screen {
	if m.mode == syncDraftMode && m.request == int(id) && m.syncDraft.applyCreate != nil {
		return m.finishApplyCreate("Review expired. No file was sent.")
	}
	return m
}

func (m screen) onApplyCreateFinished(r applyCreateFinished) screen {
	if m.mode != syncDraftMode || m.request != r.id || m.syncDraft.phase != "applying" {
		return m
	}
	if r.ok {
		return m.finishApplyCreate("Recipient confirmed creation. No existing file was replaced.")
	}
	notice := "Creation could not be confirmed. Check the destination before trying again."
	if id := m.syncDraft.applyCreate.ticket.ResultID(); id != "" {
		notice += "\nResult ID: " + id + "\nUse sync --create-result with the exact paired recipient for a read-only check."
	}
	return m.finishApplyCreate(notice)
}

func (m screen) finishApplyCreate(notice string) screen {
	m.endApplyCreate()
	// Retain the mode marker, but no ticket, snapshot or review data.
	m.syncDraft.applyCreate = &applyCreateDraft{cancel: func() {}}
	m.syncDraft.phase, m.syncDraft.notice, m.syncDraft.createPage = "result", notice, 0
	return m
}

func (m screen) applyCreateDetails() []string {
	d := m.syncDraft
	if d.phase == "apply-review" {
		a := d.applyCreate
		q := a.review
		details := []string{"Recipient: " + strconv.QuoteToASCII(q.Peer), "Fingerprint: " + q.Pin,
			"Receiving grant: " + strconv.QuoteToASCII(q.Grant), "Grant revision: " + q.Revision,
			"One new file: " + strconv.QuoteToASCII(q.Name), fmt.Sprintf("Bytes: %d", q.Size), "SHA-256: " + q.Digest,
			"Expires: " + a.ticket.Expires().UTC().Format(time.RFC3339),
			"Uses these frozen bytes. Never replaces or deletes an existing file.",
			"If interrupted, check the destination before trying again."}
		if d.copyAs {
			details = append(details, "Original local folder: "+strconv.QuoteToASCII(d.source), "Original source basename: "+strconv.QuoteToASCII(d.createName), "Alternate recipient basename: "+strconv.QuoteToASCII(d.createAs), "Original destination name is not touched.")
		}
		if id := a.ticket.ResultID(); id != "" {
			details = append(details, "Result ID: "+id, "Save this ID to look up an uncertain result without sending again.")
		}
		return details
	}
	p := d.peers[d.index]
	details := []string{"Recipient: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Pin,
		"Receiving grant: " + strconv.QuoteToASCII(d.grant), "Local folder: " + strconv.QuoteToASCII(d.source),
		"Selected local file: " + strconv.QuoteToASCII(d.createName),
		"Preparing checks the recipient and freezes local bytes (up to 16 MiB).", "It does not send the file."}
	if d.copyAs {
		details = append(details, "Original source basename: "+strconv.QuoteToASCII(d.createName), "Alternate recipient basename: "+strconv.QuoteToASCII(d.createAs), "Only the alternate new name may be created.")
	}
	return details
}
