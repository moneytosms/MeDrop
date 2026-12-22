package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"deviceshare/internal/client"
)

const inboxForwardUsage = "inbox forward TRANSFER_KEY --digest EXACT --peer PEER --fingerprint FULL_PIN --yes"

func forwardInbox(ctx context.Context, state string, args []string, machine bool, out io.Writer) error {
	if len(args) != 8 || args[1] != "--digest" || args[3] != "--peer" || args[5] != "--fingerprint" || args[7] != "--yes" {
		return errors.New("usage: " + inboxForwardUsage + " (one managed inbox item; up to 512 MiB; retains original)")
	}
	id, err := client.ForwardInbox(ctx, state, args[0], args[2], args[4], args[6])
	if err != nil {
		return err
	}
	if machine {
		return json.NewEncoder(out).Encode(map[string]string{"transfer_id": id})
	}
	_, err = fmt.Fprintf(out, "Forward queued: %s. Original retained. Check transfers for delivery.\n", id)
	return err
}
