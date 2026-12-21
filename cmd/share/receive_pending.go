package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
)

type checkedClipboardOffer interface {
	PeerLabel() string
	Decline(context.Context) bool
	AcceptText(context.Context) (string, bool)
}
type checkClipboardOffer func(context.Context, string, string) checkedClipboardOffer

func checkReceiveClipboardOffer(ctx context.Context, state, peer string) checkedClipboardOffer {
	offer := client.CheckClipboardPending(ctx, state, peer)
	if offer == nil {
		return nil
	}
	return offer
}

func runReceivePending(ctx context.Context, state string, machine, interactive bool, args []string, in io.Reader, out io.Writer, check checkClipboardOffer) error {
	if len(args) != 2 || args[1] == "" || strings.HasPrefix(args[1], "-") {
		return errors.New(receiveUsage)
	}
	action := args[0]
	switch action {
	case "pending":
	case "decline", "accept-pending":
		if machine || !interactive {
			return fmt.Errorf("receive %s requires an interactive terminal and does not accept --json", action)
		}
	default:
		return errors.New(receiveUsage)
	}
	accept := action == "accept-pending"
	if err := ctx.Err(); err != nil {
		return err
	}
	query, cancel := context.WithTimeout(ctx, 6*time.Second)
	offer := check(query, state, args[1])
	cancel()
	if action == "pending" {
		status := "unavailable"
		if offer != nil {
			status = "pending"
		}
		if machine {
			return json.NewEncoder(out).Encode(struct {
				State string `json:"state"`
			}{status})
		}
		text := "No pending offer verified."
		if offer != nil {
			text = "Pending offer verified. No content was received."
		}
		_, err := fmt.Fprintln(out, text)
		return err
	}
	cancelled := "Nothing was declined."
	prompt := "Decline the checked offer from %s? [y/N] "
	if accept {
		cancelled = "Nothing was accepted."
		prompt = "Accept the checked text offer from %s and show it here? [y/N] "
	}
	if offer == nil {
		_, err := fmt.Fprintln(out, "No pending offer verified.", cancelled)
		return err
	}
	label, err := strconv.Unquote(offer.PeerLabel())
	if err != nil || label == "" {
		return errors.New("could not verify the checked peer label")
	}
	if _, err := fmt.Fprintf(out, prompt, strconv.QuoteToASCII(label)); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(in, 16)).ReadString('\n')
	if err != nil || (line != "y\n" && line != "y\r\n") || ctx.Err() != nil {
		_, err = fmt.Fprintln(out, "Canceled.", cancelled)
		return err
	}
	attempt, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if accept {
		text, confirmed := offer.AcceptText(attempt)
		if !confirmed {
			return errors.New("could not confirm accept; the checked offer may have been consumed")
		}
		_, err := fmt.Fprintf(out, "Received text (%d bytes, escaped): %s\n", len(text), strconv.QuoteToASCII(text))
		return err
	}
	if !offer.Decline(attempt) {
		return errors.New("could not confirm decline; check again before taking another action")
	}
	_, err = fmt.Fprintln(out, "Checked offer declined. No content was received.")
	return err
}
