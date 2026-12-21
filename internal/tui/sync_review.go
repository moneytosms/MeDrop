package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const syncReviewTitle = "Sync overview"

type syncReviewGrant struct {
	Name     string `json:"name"`
	Peer     string `json:"peer"`
	Delete   bool   `json:"allow_delete"`
	Metadata bool   `json:"allow_metadata"`
}
type syncReviewWatch struct {
	ID        string `json:"id"`
	Peer      string `json:"peer"`
	Grant     string `json:"grant"`
	Interval  int    `json:"interval_seconds"`
	Paused    bool   `json:"paused"`
	Delete    bool   `json:"delete"`
	LastError string `json:"last_error"`
}

func reviewSync(ctx context.Context, state string) string {
	var grants []syncReviewGrant
	var watches []syncReviewWatch
	read := func(route string, dst any) bool {
		c, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		raw, e := client.Call(c, state, "GET", route, nil)
		return e == nil && json.Unmarshal(raw, dst) == nil
	}
	grantsOK := read("sync/grants", &grants) && grants != nil
	watchesOK := read("sync/watches", &watches) && watches != nil
	return formatSyncReview(grants, grantsOK, watches, watchesOK)
}
func formatSyncReview(grants []syncReviewGrant, grantsOK bool, watches []syncReviewWatch, watchesOK bool) string {
	var b strings.Builder
	quote := strconv.QuoteToASCII
	line := func(f string, args ...any) { fmt.Fprintf(&b, f+"\n", args...) }
	line("Receiving grants")
	switch {
	case !grantsOK:
		line("Unavailable from the local daemon.")
	case len(grants) == 0:
		line("No receiving grants.")
	default:
		sort.Slice(grants, func(i, j int) bool { return grants[i].Name < grants[j].Name })
		for _, g := range grants {
			line("Grant %s, peer %s", quote(g.Name), quote(g.Peer))
			line("  Allow delete: %t; allow metadata: %t", g.Delete, g.Metadata)
		}
	}
	line("")
	line("Outgoing sync watches")
	switch {
	case !watchesOK:
		line("Unavailable from the local daemon.")
	case len(watches) == 0:
		line("No outgoing watches.")
	default:
		sort.Slice(watches, func(i, j int) bool { return watches[i].ID < watches[j].ID })
		for _, w := range watches {
			status := "scheduled"
			if w.Paused {
				status = "paused"
			} else if w.LastError != "" {
				status = "last attempt failed"
			}
			line("Watch %s: %s", quote(w.ID), status)
			line("  Peer %s, grant %s", quote(w.Peer), quote(w.Grant))
			line("  Interval: %ds; requests delete: %t", w.Interval, w.Delete)
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}
func (m screen) loadSyncReview() (screen, tea.Cmd) {
	m.request++
	m.mode, m.choices = "", nil
	m.title, m.body, m.page = syncReviewTitle, "Reading sync overview...", 0
	ctx, state, id := m.ctx, m.state, m.request
	return m, func() tea.Msg { return reply{syncReviewTitle, reviewSync(ctx, state), id} }
}
