package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"deviceshare/internal/client"
	clipdata "deviceshare/internal/clipboard"
)

func clipTyped(ctx context.Context, state string, machine bool, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 4 || args[1] != "--format" || args[3] != "-" {
		return errors.New("usage: clip offer PEER --format text|html|url -")
	}
	data, err := io.ReadAll(io.LimitReader(in, clipdata.MaxTextBytes+1))
	if err != nil || len(data) > clipdata.MaxTextBytes {
		return errors.New("could not read bounded clipboard text")
	}
	v, err := client.OfferTypedClipboard(ctx, state, args[0], args[2], string(data))
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	if !machine {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}
