package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"deviceshare/internal/client"
)

type receiveClipboardWriter = client.ClipboardTextWriter

func copyReceivedText(ctx context.Context, state string, machine bool, peer string, out io.Writer,
	preflight func() (receiveClipboardWriter, error)) error {
	if machine {
		return errors.New("receive accept --copy does not accept --json")
	}
	if peer == "" {
		return errors.New(receiveUsage)
	}
	write, err := preflight()
	if err != nil {
		return err
	}
	pullCtx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	text, err := client.PullClipboardTextForCopy(pullCtx, state, peer)
	if err != nil {
		return err
	}
	writeCtx, stopWrite := context.WithTimeout(ctx, 3*time.Second)
	defer stopWrite()
	if err = write(writeCtx, text); err != nil {
		return errors.New("clipboard write was not confirmed; the one-time offer was already pulled, so check the clipboard or ask for a new offer")
	}
	_, err = fmt.Fprintln(out, "Clipboard writer accepted the received text.")
	return err
}

func preflightReceiveClipboardWriter() (receiveClipboardWriter, error) {
	return client.PreflightClipboardTextWriter()
}
