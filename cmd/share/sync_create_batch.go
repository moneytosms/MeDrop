package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
)

const syncCreateBatchUsage = "usage: sync --apply-create-batch --create-file NAME --create-file NAME --peer ALIAS --fingerprint FULL_PIN --grant GRANT SOURCE_DIR"

func maybeSyncCreateBatch(ctx context.Context, state string, machine bool, opts *flag.FlagSet, args []string,
	enabled bool, peer, grant, pin string, names []string, in, out *os.File) (bool, error) {
	var seenBatch, mixed bool
	opts.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "apply-create-batch", "create-file":
			seenBatch = true
		case "fingerprint", "peer", "grant":
		default:
			mixed = true
		}
	})
	if !seenBatch {
		return false, nil
	}
	if !enabled || mixed || len(args) != 1 || args[0] == "" || peer == "" || grant == "" || pin == "" ||
		len(names) < 2 || len(names) > client.MaxReviewedCreateBatchItems {
		return true, errors.New(syncCreateBatchUsage)
	}
	if machine || !term.IsTerminal(in.Fd()) || !term.IsTerminal(out.Fd()) {
		return true, errors.New("reviewed create batch requires an interactive terminal and does not accept --json")
	}
	if runtime.GOOS != "linux" {
		return true, errors.New("reviewed create batch is currently supported only between Linux devices")
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return true, errors.New(syncCreateBatchUsage)
	}
	selection := client.SyncCreateReviewRequest{Peer: peer, Pin: pin, Grant: grant, Source: dir}
	if err := client.ValidateReviewedCreateBatchSource(selection, names); err != nil {
		return true, err
	}
	batch := client.ReviewedCreateBatchRequest{Peer: peer, Pin: pin, Grant: grant}
	sizes := make([]int64, 0, len(names))
	left := int64(client.MaxReviewedCreateBytes)
	for _, name := range names {
		selection.Name = name
		observation, err := client.ReviewSyncCreate(ctx, state, selection)
		if err != nil {
			return true, err
		}
		if batch.Revision == "" {
			batch.Revision = observation.Revision
		}
		if batch.Revision != observation.Revision {
			return true, errors.New("receiving grant changed during the batch review; no files were sent")
		}
		if *observation.Size > left {
			return true, errors.New("reviewed create batch accepts up to 16 MiB total; no files were sent")
		}
		sizes = append(sizes, *observation.Size)
		left -= *observation.Size
	}
	snapshots, err := client.FreezeReviewedCreateBatch(dir, names, sizes)
	if err != nil {
		return true, err
	}
	defer func() {
		for _, snapshot := range snapshots {
			clear(snapshot)
		}
	}()
	for i, snapshot := range snapshots {
		sum := sha256.Sum256(snapshot)
		batch.Items = append(batch.Items, client.ReviewedCreateBatchItem{Name: names[i], Size: sizes[i], Digest: hex.EncodeToString(sum[:])})
	}
	prepared, err := client.PrepareReviewedCreateBatch(ctx, state, batch)
	if err != nil {
		return true, err
	}
	approval, stop := context.WithDeadline(ctx, prepared.Expires())
	defer stop()
	p := tea.NewProgram(syncCreateConfirmation{prompt: syncCreateBatchPrompt(batch, prepared),
		action: "create reviewed files"}, tea.WithContext(approval), tea.WithInput(in), tea.WithOutput(out))
	final, err := p.Run()
	answer, accepted := final.(syncCreateConfirmation)
	if err != nil || !accepted || !answer.yes || approval.Err() != nil {
		prepared.Dismiss(context.WithoutCancel(ctx))
		_, err = fmt.Fprintln(out, "Canceled or expired. No file was sent.")
		return true, err
	}
	result, err := prepared.Apply(ctx, snapshots)
	outputErr := writeSyncCreateBatchResult(out, batch, prepared, result)
	if err != nil {
		return true, err
	}
	return true, outputErr
}

func syncCreateBatchPrompt(q client.ReviewedCreateBatchRequest, p *client.PreparedCreateBatch) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Create reviewed new files only\nRecipient: %s\nFingerprint: %s\nReceiving grant: %s\nGrant revision: %s\nExpires: %s\n",
		strconv.QuoteToASCII(q.Peer), q.Pin, strconv.QuoteToASCII(q.Grant), q.Revision, p.Expires().UTC().Format(time.RFC3339))
	for i, item := range q.Items {
		fmt.Fprintf(&b, "\nFile %d of %d: %s\nBytes: %d\nSHA-256: %s\nResult ID: %s\n",
			i+1, len(q.Items), strconv.QuoteToASCII(item.Name), item.Size, item.Digest, p.ResultID(i))
	}
	b.WriteString("\nFiles are sent in this order. Existing files are never replaced.\n")
	b.WriteString("A failure stops later files, but earlier creations are not undone.\n")
	b.WriteString("Save Result IDs to check uncertain outcomes with --create-result.")
	return b.String()
}

func writeSyncCreateBatchResult(out *os.File, q client.ReviewedCreateBatchRequest, p *client.PreparedCreateBatch, r client.CreateBatchResult) error {
	var b strings.Builder
	for i, item := range q.Items {
		label := "Not attempted"
		switch {
		case i < r.Confirmed:
			label = "Confirmed created"
		case i == r.Confirmed && r.Uncertain:
			label = "Current outcome unknown"
		}
		fmt.Fprintf(&b, "%s: %s (Result ID: %s)\n", label, strconv.QuoteToASCII(item.Name), p.ResultID(i))
	}
	if r.Uncertain {
		b.WriteString("Check the recipient or use --create-result. An unknown receipt is not proof that no file was created.\n")
	}
	if r.Confirmed < len(q.Items) {
		b.WriteString("No earlier creation was undone. No file is retried automatically.\n")
	}
	_, err := fmt.Fprint(out, b.String())
	return err
}
