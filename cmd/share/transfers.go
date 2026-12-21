package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"deviceshare/internal/client"
)

const transferUsage = `usage: share transfers [list] [--status STATUS] [--peer NAME]
       share transfers cancel|retry|pause|resume|discard|prioritize ID
       share transfers expire ID DURATION|never
Statuses: active (queued, sending, paused), queued, sending, paused, complete,
failed, cancelled, expired, received. The inbox contains received items only.`

// Local API replies can contain outgoing text and filesystem paths. Decode and
// print only the status and progress fields needed by this view, including
// after a mutation whose daemon reply otherwise echoes the queued job.
type outgoingTransfer struct {
	ID       string     `json:"id"`
	Peer     string     `json:"peer"`
	Status   string     `json:"status"`
	Kind     string     `json:"kind"`
	Created  time.Time  `json:"created,omitzero"`
	Expires  *time.Time `json:"expires,omitempty"`
	Attempts int        `json:"attempts"`
	Progress *struct {
		Phase             string   `json:"phase"`
		TotalBytes        int64    `json:"total_bytes"`
		StreamedBytes     int64    `json:"streamed_bytes"`
		AcknowledgedBytes int64    `json:"acknowledged_bytes"`
		BytesPerSecond    *float64 `json:"bytes_per_second"`
		ETASeconds        *float64 `json:"eta_seconds"`
	} `json:"progress,omitempty"`
}

type incomingTransfer struct {
	TransferKey string    `json:"transfer_key"`
	Sender      string    `json:"sender"`
	Kind        string    `json:"kind"`
	Size        int64     `json:"size"`
	Received    time.Time `json:"received"`
}

type transferOverview struct {
	Queue []outgoingTransfer `json:"queue"`
	Inbox []incomingTransfer `json:"inbox"`
}

func runTransfers(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	enc := json.NewEncoder(out)
	if !machine {
		enc.SetIndent("", "  ")
	}
	if len(args) > 0 {
		switch args[0] {
		case "cancel", "retry", "pause", "resume", "discard", "prioritize", "expire":
			return updateTransfer(ctx, state, args, enc)
		case "list":
			args = args[1:]
		}
	}
	flags := flag.NewFlagSet("transfers", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	status := flags.String("status", "", "filter by transfer status")
	peer := flags.String("peer", "", "filter by exact saved name or incoming sender")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = fmt.Fprintln(out, transferUsage)
			return err
		}
		return fmt.Errorf("%s\n%w", transferUsage, err)
	}
	if flags.NArg() != 0 {
		return errors.New(transferUsage)
	}
	if *status == "completed" {
		*status = "complete"
	}
	switch *status {
	case "", "active", "queued", "sending", "paused", "complete", "failed", "cancelled", "expired", "received":
	default:
		return errors.New("unknown transfer status; see share transfers --help")
	}
	view, err := listTransfers(ctx, state, *status, *peer)
	if err != nil {
		return err
	}
	return enc.Encode(view)
}

func listTransfers(ctx context.Context, state, status, peer string) (transferOverview, error) {
	view := transferOverview{Queue: []outgoingTransfer{}, Inbox: []incomingTransfer{}}
	if status != "received" {
		raw, err := client.Call(ctx, state, "GET", "queue", nil)
		if err != nil {
			return view, err
		}
		var jobs []outgoingTransfer
		if err := json.Unmarshal(raw, &jobs); err != nil {
			return view, fmt.Errorf("invalid queue response: %w", err)
		}
		for _, j := range jobs {
			active := j.Status == "queued" || j.Status == "sending" || j.Status == "paused"
			if (peer == "" || peer == j.Peer) && (status == "" || j.Status == status || status == "active" && active) {
				view.Queue = append(view.Queue, j)
			}
		}
	}
	if status == "" || status == "received" {
		raw, err := client.Call(ctx, state, "GET", "inbox", nil)
		if err != nil {
			return view, err
		}
		var items []incomingTransfer
		if err := json.Unmarshal(raw, &items); err != nil {
			return view, fmt.Errorf("invalid inbox response: %w", err)
		}
		for _, item := range items {
			if peer == "" || peer == item.Sender {
				view.Inbox = append(view.Inbox, item)
			}
		}
	}
	return view, nil
}

func updateTransfer(ctx context.Context, state string, args []string, enc *json.Encoder) error {
	action := args[0]
	if action == "expire" && len(args) != 3 || action != "expire" && len(args) != 2 ||
		strings.TrimSpace(args[1]) == "" {
		return errors.New(transferUsage)
	}
	req := map[string]string{"id": args[1], "action": action}
	if action == "expire" {
		req["after"] = args[2]
	}
	raw, err := client.Call(ctx, state, "POST", "queue", req)
	if err != nil {
		return err
	}
	if action == "discard" {
		var result struct {
			Discarded bool `json:"discarded"`
		}
		if err := json.Unmarshal(raw, &result); err != nil || !result.Discarded {
			return errors.New("invalid discard response")
		}
		return enc.Encode(result)
	}
	var result outgoingTransfer
	if err := json.Unmarshal(raw, &result); err != nil || result.ID != args[1] {
		return errors.New("invalid queue action response")
	}
	return enc.Encode(result)
}
