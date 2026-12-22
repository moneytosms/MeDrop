package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type checkedClipboardOffer interface {
	PeerLabel() string
	PeerFingerprint() string
	Decline(context.Context) bool
	AcceptText(context.Context) (string, bool)
}
type checkClipboardOffer func(context.Context, string, string) checkedClipboardOffer
type confirmCheckedClipboardCopy func(context.Context, io.Reader, io.Writer, string, string) bool

func confirmReviewedClipboardCopy(ctx context.Context, in io.Reader, out io.Writer, label, pin string) bool {
	// The existing pager renders the complete identity before allowing y,
	// rejects pasted key events, and treats Enter/Esc/n as cancellation.
	prompt := fmt.Sprintf("Paired peer: %s\nFingerprint: %s\n\nAccept only the checked text offer.\nReplace the local clipboard with literal text.\nNo content is printed.", strconv.QuoteToASCII(label), pin)
	final, err := tea.NewProgram(syncCreateConfirmation{prompt: prompt, action: "copy checked text"}, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	answer, ok := final.(syncCreateConfirmation)
	return err == nil && ok && answer.yes && ctx.Err() == nil
}

func checkReceiveClipboardOffer(ctx context.Context, state, peer string) checkedClipboardOffer {
	offer := client.CheckClipboardPending(ctx, state, peer)
	if offer == nil {
		return nil
	}
	return offer
}

func runReceivePending(ctx context.Context, state string, machine, interactive bool, args []string, in io.Reader, out io.Writer, check checkClipboardOffer, preflight func() (receiveClipboardWriter, error), confirmCopy confirmCheckedClipboardCopy) error {
	copyText := len(args) == 3 && args[0] == "accept-pending" && args[2] == "--copy"
	if (len(args) != 2 && !copyText) || args[1] == "" || strings.HasPrefix(args[1], "-") {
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
	if copyText {
		pin := offer.PeerFingerprint()
		if len(pin) != 64 || strings.ToLower(pin) != pin {
			return errors.New("could not verify the checked peer fingerprint")
		}
		if _, err := hex.DecodeString(pin); err != nil {
			return errors.New("could not verify the checked peer fingerprint")
		}
		if confirmCopy == nil || !confirmCopy(ctx, in, out, label, pin) || ctx.Err() != nil {
			_, err := fmt.Fprintln(out, "Canceled.", cancelled)
			return err
		}
		switch client.CopyCheckedClipboard(ctx, offer, preflight) {
		case client.CheckedCopyUnavailable:
			return errors.New("clipboard writer unavailable; the checked offer was not accepted")
		case client.CheckedCopyCanceled:
			return errors.New("copy did not start; the checked offer was not accepted")
		case client.CheckedCopyWritten:
			_, err := fmt.Fprintln(out, "Clipboard writer accepted the checked text.")
			return err
		case client.CheckedCopyWriteUnconfirmed:
			return errors.New("clipboard write was not confirmed; the one-time offer was already accepted, so check the clipboard or ask for a new offer")
		default:
			return errors.New("could not confirm accept; the checked offer may have been consumed")
		}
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
