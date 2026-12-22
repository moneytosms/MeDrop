package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"deviceshare/internal/client"
)

const clipUsage = "usage: clip push PEER | clip offer PEER [--format text|html|url] - | clip offer-png PEER FILE | clip cancel OFFER_ID | clip pull PEER [--save-png DESTINATION] | clip history [list|delete ID|clear] | clip auto [status|select|clear|pause|resume|offer-source|deliver-source|receive-source]"

func clipPNG(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	var receipt any
	switch {
	case len(args) == 3 && args[0] == "offer-png":
		offer, err := client.OfferClipboardPNG(ctx, state, args[1], args[2])
		if err != nil {
			return err
		}
		receipt = offer
	case len(args) == 4 && args[0] == "pull" && args[2] == "--save-png":
		saved, text, err := client.PullClipboardPNG(ctx, state, args[1], args[3])
		if err != nil {
			return err
		}
		receipt = saved
		if text != nil {
			receipt = text
		}
	default:
		return errors.New(clipUsage)
	}
	enc := json.NewEncoder(out)
	if !machine {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(receipt)
}
