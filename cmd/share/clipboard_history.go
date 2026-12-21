package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"deviceshare/internal/client"
)

const historyUsage = "usage: history list | history delete ID | history clear (also: clip history [list|delete ID|clear])"

func validHistoryID(id string) bool {
	return len(id) >= 16 && len(id) <= 80 && !strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	})
}

type historyRow struct {
	ID       string    `json:"id"`
	Format   string    `json:"format"`
	Peer     string    `json:"peer"`
	Preview  string    `json:"preview"`
	Received time.Time `json:"received"`
	Size     int       `json:"size"`
	Width    int       `json:"width"`
	Height   int       `json:"height"`
}

func boundedHistoryPreview(s string) string {
	runes := 0
	for i := range s {
		if runes == 160 {
			return s[:i] + "…"
		}
		runes++
	}
	return s
}

func runClipboardHistory(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	const route = "clipboard/history"
	method, target := http.MethodGet, route
	switch {
	case len(args) == 0 || len(args) == 1 && args[0] == "list":
	case len(args) == 1 && (args[0] == "--help" || args[0] == "-h"):
		_, err := fmt.Fprintln(out, historyUsage)
		return err
	case len(args) == 1 && args[0] == "clear":
		method = http.MethodDelete
	case len(args) == 2 && args[0] == "delete":
		if !validHistoryID(args[1]) {
			return errors.New("invalid history ID; copy it from history list")
		}
		method, target = http.MethodDelete, route+"/"+args[1]
	default:
		return errors.New(historyUsage)
	}
	raw, err := client.Call(ctx, state, method, target, nil)
	if err != nil {
		return err
	}
	var output bytes.Buffer
	if method == http.MethodDelete {
		var reply struct {
			Deleted *int `json:"deleted"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil || reply.Deleted == nil || *reply.Deleted < 0 {
			return errors.New("invalid clipboard history deletion receipt")
		}
		fmt.Fprintf(&output, "Deleted %d clipboard history entries.\n", *reply.Deleted)
	} else {
		var reply struct {
			Enabled *bool        `json:"enabled"`
			Entries []historyRow `json:"entries"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil || reply.Enabled == nil || reply.Entries == nil || !*reply.Enabled && len(reply.Entries) != 0 {
			return errors.New("invalid clipboard history response")
		}
		switch {
		case !*reply.Enabled:
			fmt.Fprintln(&output, "Clipboard history is disabled.")
		case len(reply.Entries) == 0:
			fmt.Fprintln(&output, "Clipboard history is empty.")
		default:
			for _, e := range reply.Entries {
				if !validHistoryID(e.ID) || e.Size <= 0 || e.Received.IsZero() {
					return errors.New("invalid clipboard history entry")
				}
				fmt.Fprintf(&output, "%s  %s  %q  %d B  peer %q", e.ID, e.Received.Format(time.RFC3339), e.Format, e.Size, e.Peer)
				if e.Width > 0 && e.Height > 0 {
					fmt.Fprintf(&output, "  (%d×%d)", e.Width, e.Height)
				}
				if e.Preview != "" {
					fmt.Fprintf(&output, "  %q", boundedHistoryPreview(e.Preview))
				}
				fmt.Fprintln(&output)
			}
		}
	}
	if machine {
		output.Reset()
		if err := json.Compact(&output, raw); err != nil {
			return err
		}
		output.WriteByte('\n')
	}
	_, err = out.Write(output.Bytes())
	return err
}
