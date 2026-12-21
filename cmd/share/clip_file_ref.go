package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"deviceshare/internal/client"
)

const clipFileRefUsage = "usage: clip offer-file-ref PEER BASENAME SIZE_BYTES | clip pull PEER --allow-file-ref (also accepts text; never copies or saves)"

func clipFileRef(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	enc := json.NewEncoder(out)
	switch {
	case len(args) == 4 && args[0] == "offer-file-ref":
		size, err := strconv.ParseInt(args[3], 10, 64)
		if err != nil || size < 0 || strconv.FormatInt(size, 10) != args[3] {
			return errors.New("size must be a nonnegative decimal byte count")
		}
		o, err := client.OfferClipboardFileRef(ctx, state, args[1], client.ClipboardFileRef{Name: args[2], SizeBytes: size})
		if err != nil {
			return err
		}
		if machine {
			return enc.Encode(o)
		}
		_, err = fmt.Fprintf(out, "Offered file metadata only (no file sent). Offer ID: %q\n", o.OfferID)
		return err
	case len(args) == 3 && args[0] == "pull" && args[2] == "--allow-file-ref":
		r, err := client.PullClipboardAllowFileRef(ctx, state, args[1])
		if err != nil {
			return err
		}
		if machine {
			return enc.Encode(r)
		}
		if r.FileRef != nil {
			_, err = fmt.Fprintf(out, "File reference only: %s (%d advertised bytes)\n", strconv.QuoteToASCII(r.FileRef.Name), r.FileRef.SizeBytes)
			return err
		}
		// This preview is printed as inert content even if it came from HTML.
		_, err = fmt.Fprintln(out, strconv.QuoteToASCII(r.Text))
		return err
	default:
		return errors.New(clipFileRefUsage)
	}
}
