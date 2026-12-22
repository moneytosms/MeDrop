package main

import (
	"context"
	"deviceshare/internal/client"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

func listArchivedInbox(ctx context.Context, state string, machine bool, out io.Writer) error {
	rows, err := client.ArchivedInboxReceipts(ctx, state)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	if !machine {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(rows)
}
func restoreInbox(ctx context.Context, state string, args []string, machine bool, out io.Writer) error {
	if len(args) != 4 || args[1] != "--digest" || args[3] != "--yes" {
		return errors.New(inboxUsage)
	}
	if err := client.RestoreInbox(ctx, state, args[0], args[2]); err != nil {
		return err
	}
	if machine {
		return json.NewEncoder(out).Encode(map[string]bool{"restored": true})
	}
	_, err := fmt.Fprintln(out, "Inbox receipt visible again. Saved bytes were not restored, read or verified.")
	return err
}
