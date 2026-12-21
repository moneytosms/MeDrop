package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"deviceshare/internal/client"
)

func saveInbox(ctx context.Context, state, key, destination string, machine bool, out io.Writer) error {
	target, size, err := client.SaveInbox(ctx, state, key, destination, nil)
	if err != nil {
		return err
	}
	if machine {
		return json.NewEncoder(out).Encode(map[string]any{"transfer_key": key, "destination": target, "size": size})
	}
	_, err = fmt.Fprintf(out, "Saved to %q\n", target)
	return err
}
