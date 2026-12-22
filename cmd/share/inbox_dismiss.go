package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"deviceshare/internal/client"
)

const inboxUsage = `usage: inbox [read TRANSFER_KEY | save TRANSFER_KEY DESTINATION | dismiss TRANSFER_KEY --digest EXACT --yes]
Forward: inbox forward TRANSFER_KEY --digest EXACT --peer PEER --fingerprint FULL_PIN --yes
Forward verifies and snapshots one managed inbox item up to 512 MiB, preserving its content kind and original.
Dismiss hides the exact receipt from the inbox; saved files and completed-transfer receipts remain.
Archived: inbox archived (record metadata only; no paths)
Restore: inbox restore TRANSFER_KEY --digest EXACT --yes
Restore makes the archived receipt visible; does not restore, read or verify saved bytes.
Use share --json inbox to obtain the transfer key and digest. --yes explicitly confirms dismissal.`

func dismissInbox(ctx context.Context, state string, args []string, machine bool, out io.Writer) error {
	if len(args) != 4 || args[1] != "--digest" || args[3] != "--yes" {
		return errors.New(inboxUsage)
	}
	if err := client.DismissInbox(ctx, state, args[0], args[2]); err != nil {
		return err
	}
	if machine {
		return json.NewEncoder(out).Encode(map[string]bool{"dismissed": true})
	}
	_, err := fmt.Fprintln(out, "Dismissed from inbox. Saved file and transfer receipt retained.")
	return err
}
