package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strconv"

	"deviceshare/internal/client"
)

const syncCreateReviewUsage = "usage: sync --review-create NAME --peer ALIAS --fingerprint FULL_PIN --grant GRANT SOURCE_DIR"

func maybeSyncCreateReview(ctx context.Context, state string, machine bool, opts *flag.FlagSet, args []string,
	peer, grant, name, pin string, out io.Writer) (bool, error) {
	var review, reviewPin, mixed bool
	opts.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "review-create":
			review = true
		case "fingerprint":
			reviewPin = true
		case "peer", "grant":
		default:
			mixed = true
		}
	})
	if !review && !reviewPin {
		return false, nil
	}
	if !review || !reviewPin || mixed || len(args) != 1 || args[0] == "" ||
		peer == "" || grant == "" || name == "" || pin == "" {
		return true, errors.New(syncCreateReviewUsage)
	}
	source, err := filepath.Abs(args[0])
	if err != nil {
		return true, errors.New(syncCreateReviewUsage)
	}
	result, err := client.ReviewSyncCreate(ctx, state,
		client.SyncCreateReviewRequest{Peer: peer, Pin: pin, Grant: grant, Source: source, Name: name})
	if err != nil {
		return true, err
	}
	if machine {
		return true, json.NewEncoder(out).Encode(result)
	}
	_, err = fmt.Fprintf(out, "Destination absent at time of check: %s on %s (%d source bytes by metadata).\nSource content was not verified. No file was sent or destination reserved.\n",
		strconv.QuoteToASCII(result.Name), strconv.QuoteToASCII(result.Peer), *result.Size)
	return true, err
}
