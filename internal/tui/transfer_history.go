package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const transferHistoryTitle = "Recent transfers"
const transferHistoryLimit = 30

type recentTransfer struct {
	ID      string    `json:"id"`
	Peer    string    `json:"peer"`
	Status  string    `json:"status"`
	Created time.Time `json:"created"`
}

type recentReceipt struct {
	Sender   string    `json:"sender"`
	Size     int64     `json:"size"`
	Received time.Time `json:"received"`
}

func recentTransferHistory(ctx context.Context, state string) string {
	var out strings.Builder
	var queue []recentTransfer
	var inbox []recentReceipt
	read := func(route string, target any) bool {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, route, nil)
		return err == nil && json.Unmarshal(raw, target) == nil
	}
	fmt.Fprintln(&out, "Outgoing (recent terminal queue entries)")
	if !read("queue", &queue) || queue == nil {
		fmt.Fprintln(&out, "Outgoing history unavailable.")
	} else {
		sort.SliceStable(queue, func(i, j int) bool { return queue[i].Created.After(queue[j].Created) })
		n := 0
		for _, q := range queue {
			switch q.Status {
			case "complete", "failed", "cancelled", "expired":
			default:
				continue
			}
			if q.ID == "" {
				continue
			}
			fmt.Fprintf(&out, "%s  %s  %s\n", q.Status, strconv.QuoteToASCII(q.Peer), strconv.QuoteToASCII(q.ID))
			if !q.Created.IsZero() {
				fmt.Fprintf(&out, "  Queued: %s\n", q.Created.Local().Format("2006-01-02 15:04"))
			}
			n++
			if n == transferHistoryLimit {
				break
			}
		}
		if n == 0 {
			fmt.Fprintln(&out, "No recent terminal entries.")
		}
	}
	fmt.Fprintln(&out, "\nReceived (recent inbox receipts)")
	if !read("inbox", &inbox) || inbox == nil {
		fmt.Fprintln(&out, "Received history unavailable.")
	} else {
		sort.SliceStable(inbox, func(i, j int) bool { return inbox[i].Received.After(inbox[j].Received) })
		n := 0
		for _, r := range inbox {
			if r.Size < 0 || r.Received.IsZero() {
				continue
			}
			fmt.Fprintf(&out, "%s  %d bytes from %s\n", r.Received.Local().Format("2006-01-02 15:04"), r.Size, strconv.QuoteToASCII(r.Sender))
			n++
			if n == transferHistoryLimit {
				break
			}
		}
		if n == 0 {
			fmt.Fprintln(&out, "No recent receipts.")
		}
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func (m screen) loadTransferHistory() (screen, tea.Cmd) {
	m.request++
	m.mode, m.choices = "", nil
	m.title, m.body, m.page = transferHistoryTitle, "Reading recent transfers...", 0
	ctx, state, id := m.ctx, m.state, m.request
	return m, func() tea.Msg { return reply{transferHistoryTitle, recentTransferHistory(ctx, state), id} }
}
