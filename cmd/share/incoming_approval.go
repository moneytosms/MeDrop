package main

import (
	"context"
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

const incomingUsage = "usage: receive incoming [list | approve ID | decline ID | policy ...]"

// Use existing pager; wrap to reject Alt-modified events as well as paste.
type incomingConfirmation struct{ syncCreateConfirmation }

func (m incomingConfirmation) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok && k.Alt {
		return m, nil
	}
	v, c := m.syncCreateConfirmation.Update(msg)
	if inner, ok := v.(syncCreateConfirmation); ok {
		m.syncCreateConfirmation = inner
	}
	return m, c
}

func incomingPrompt(n client.IncomingNotice, action string) string {
	q := strconv.QuoteToASCII
	dir := "private inbox"
	if n.ReceivingDirectory != "" {
		dir = q(n.ReceivingDirectory)
	}
	disposition := "Approving allows this item to arrive; it does not confirm delivery."
	if action == "decline" {
		disposition = "Declining blocks new data for this request; it does not delete saved or staged bytes."
	}
	if action == "approve" && n.ConflictPolicy == "replace" {
		disposition += "\nConfigured replacement policy can overwrite an existing destination file."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Request: %s\nFrom: %s\n", n.ID, q(n.Peer))
	if n.Fingerprint != "" {
		fmt.Fprintf(&b, "Fingerprint: %s\n", n.Fingerprint)
	}
	fmt.Fprintf(&b, "Transfer key: %s\nName: %s\nRelative path: %s\nKind: %s\nBytes: %d\n", q(n.TransferKey), q(n.Name), q(n.Relative), n.Kind, n.Size)
	if n.Digest != "" {
		fmt.Fprintf(&b, "SHA-256: %s\n", n.Digest)
	}
	fmt.Fprintf(&b, "Destination: %s\nConflict policy: %s\nPreserve time: %t (%s)\nPreserve mode: %t (%s)\nState: %s\nExpires: %s\n%s", dir, n.ConflictPolicy, n.PreserveTimes, q(n.Mtime), n.PreservePermissions, q(n.Mode), n.State, n.Expires.UTC().Format(time.RFC3339), disposition)
	return b.String()
}

func confirmIncoming(ctx context.Context, in io.Reader, out io.Writer, n client.IncomingNotice, action string) bool {
	prompt := incomingPrompt(n, action)
	result, e := tea.NewProgram(incomingConfirmation{syncCreateConfirmation{prompt: prompt, action: action + " exact request"}}, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	m, ok := result.(incomingConfirmation)
	return e == nil && ok && m.yes && ctx.Err() == nil
}

func runIncoming(ctx context.Context, state string, machine, interactive bool, args []string, in io.Reader, out io.Writer, confirm func(context.Context, io.Reader, io.Writer, client.IncomingNotice, string) bool) error {
	if len(args) > 0 && args[0] == "policy" {
		return runIncomingPeerPolicy(ctx, state, machine, interactive, args[1:], in, out, confirmIncomingPeerPolicy)
	}
	if len(args) == 0 || (len(args) == 1 && args[0] == "list") {
		rows, e := client.ListIncoming(ctx, state)
		if e != nil {
			return e
		}
		if machine {
			return json.NewEncoder(out).Encode(rows)
		}
		if len(rows) == 0 {
			_, e = fmt.Fprintln(out, "No incoming requests. Enable default or per-device receiving approval to review native transfers.")
			return e
		}
		for _, n := range rows {
			if _, e = fmt.Fprintf(out, "%s  %s  %s  %d bytes  %s\n", n.ID, n.State, strconv.QuoteToASCII(n.Name), n.Size, strconv.QuoteToASCII(n.Peer)); e != nil {
				return e
			}
		}
		_, e = fmt.Fprintln(out, "Use receive incoming approve ID or decline ID for a complete identity and item review.")
		return e
	}
	if len(args) != 2 || (args[0] != "approve" && args[0] != "decline") || len(args[1]) != 64 || strings.ContainsAny(args[1], " \r\n\t") {
		return errors.New(incomingUsage)
	}
	if machine || !interactive {
		return errors.New("incoming decisions require interactive review; --json is list-only")
	}
	rows, e := client.ListIncoming(ctx, state)
	if e != nil {
		return e
	}
	for _, n := range rows {
		if n.ID != args[1] {
			continue
		}
		if !time.Now().Before(n.Expires) || (n.State != "pending" && (args[0] != "decline" || n.State != "approved")) {
			break
		}
		if !confirm(ctx, in, out, n, args[0]) {
			_, e = fmt.Fprintln(out, "No incoming decision submitted.")
			return e
		}
		if e = client.DecideIncoming(ctx, state, n, args[0]); e != nil {
			return e
		}
		_, e = fmt.Fprintln(out, "Incoming decision confirmed. Delivery is not confirmed.")
		return e
	}
	return errors.New("incoming request stale or decision unavailable; list requests again")
}
