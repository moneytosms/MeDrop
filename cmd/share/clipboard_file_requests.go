package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"deviceshare/internal/client"
)

const clipRequestsUsage = "usage: clip request-file PEER (interactive; can consume a text offer) | clip requests list | clip requests dismiss NOTICE_ID"

func clipRequestFile(ctx context.Context, state string, machine, interactive bool, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 1 || machine || !interactive {
		return errors.New("clip request-file PEER requires an interactive terminal without --json")
	}
	draft, err := client.PrepareClipboardRequest(ctx, state, args[0])
	if err != nil {
		return err
	}
	if draft.FileRef == nil {
		_, err = fmt.Fprintln(out, "Text offer received; no request sent:", strconv.QuoteToASCII(draft.Text))
		return err
	}
	if _, err = fmt.Fprintf(out, "File reference from %s: %s (%d advertised bytes).\n", strconv.QuoteToASCII(args[0]), strconv.QuoteToASCII(draft.FileRef.Name), draft.FileRef.SizeBytes); err != nil {
		return err
	}
	if !time.Now().Before(draft.Expires) {
		_, err = fmt.Fprintln(out, "Request unavailable or expired. No request sent.")
		return err
	}
	if _, err = fmt.Fprintf(out, "Notify sender before %s? [y/N] ", draft.Expires.Local().Format("15:04:05")); err != nil {
		return err
	}
	// A complete, exact lowercase y line is required. EOF is a decline.
	line, err := bufio.NewReader(io.LimitReader(in, 16)).ReadString('\n')
	if err != nil || (line != "y\n" && line != "y\r\n") {
		_, err = fmt.Fprintln(out, "No request sent.")
		return err
	}
	if err := client.NotifyClipboardRequest(ctx, state, draft); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Sender notified. No file sent.")
	return err
}

func clipRequests(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	switch {
	case len(args) == 0 || len(args) == 1 && args[0] == "list":
		items, err := client.ClipboardRequestNotices(ctx, state)
		if err != nil {
			return err
		}
		if machine {
			return json.NewEncoder(out).Encode(items)
		}
		if len(items) == 0 {
			_, err = fmt.Fprintln(out, "No pending file requests.")
			return err
		}
		for _, n := range items {
			if _, err = fmt.Fprintf(out, "%s  %s requested %s (%d advertised bytes), expires %s\n", n.ID, strconv.QuoteToASCII(n.Peer), strconv.QuoteToASCII(n.FileRef.Name), n.FileRef.SizeBytes, n.Expires.Local().Format("15:04:05")); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintln(out, "To share a file, explicitly select it and use send. No file has been sent.")
		return err
	case len(args) == 2 && args[0] == "dismiss":
		if err := client.DismissClipboardRequest(ctx, state, args[1]); err != nil {
			return err
		}
		if machine {
			return json.NewEncoder(out).Encode(map[string]bool{"dismissed": true})
		}
		_, err := fmt.Fprintln(out, "Notice dismissed. No transfer was canceled.")
		return err
	default:
		return errors.New(clipRequestsUsage)
	}
}
