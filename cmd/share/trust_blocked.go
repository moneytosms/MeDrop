package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

// The established terminal pager rejects Alt/paste/multi-rune input and
// accepts a literal y only after every reviewed page is traversed. Resize
// resets the review; a too-small terminal cannot confirm.
func confirmBlockedTrust(ctx context.Context, in io.Reader, out io.Writer, prompt, action string) bool {
	final, err := tea.NewProgram(incomingConfirmation{syncCreateConfirmation{prompt: prompt, action: action}}, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	m, ok := final.(incomingConfirmation)
	return err == nil && ok && m.yes && ctx.Err() == nil
}

func runBlockedTrust(ctx context.Context, state string, machine, terminal bool, args []string, in io.Reader, out io.Writer, confirm func(context.Context, io.Reader, io.Writer, string, string) bool) error {
	if len(args) == 1 && args[0] == "blocked" {
		rows, err := client.ListBlockedPeers(ctx, state)
		if err != nil {
			return err
		}
		if machine {
			return json.NewEncoder(out).Encode(rows)
		}
		if len(rows) == 0 {
			_, err = fmt.Fprintln(out, "No blocked identities.")
			return err
		}
		for _, b := range rows {
			if _, err = fmt.Fprintf(out, "%+q\n  Fingerprint: %s\n  Revision: %s\n", b.Name, b.Fingerprint, b.Revision); err != nil {
				return err
			}
		}
		return nil
	}
	if len(args) != 3 || (args[0] != "block" && args[0] != "unblock") {
		return errors.New(trustUsage)
	}
	if !terminal || machine {
		return errors.New("block and unblock require an interactive terminal for exact review")
	}
	action := args[0]
	var name, pin, revision, prompt string
	if action == "block" {
		name, pin = args[1], args[2]
		if err := client.LookupBlockTarget(ctx, state, name, pin); err != nil {
			return err
		}
		prompt = fmt.Sprintf("Block paired identity %+q\nFingerprint: %s\nRevoke permissions and grants; pause queued transfers and watches without deleting files. In-flight work may already have transferred bytes.", name, pin)
	} else {
		pin, revision = args[1], args[2]
		rows, err := client.ListBlockedPeers(ctx, state)
		if err != nil {
			return err
		}
		found := false
		for _, b := range rows {
			if b.Fingerprint == pin && b.Revision == revision {
				name = b.Name
				found = true
				break
			}
		}
		if !found {
			return errors.New("blocked identity changed; review the list again")
		}
		prompt = fmt.Sprintf("Unblock identity %+q\nFingerprint: %s\nRevision: %s\nUnblocking does not pair, restore permissions or resume work.", name, pin, revision)
	}
	if confirm == nil || !confirm(ctx, in, out, prompt, action+" exact identity") || ctx.Err() != nil {
		_, err := fmt.Fprintln(out, "No changes made.")
		return err
	}
	var err error
	if action == "block" {
		if _, err = client.BlockPeer(ctx, state, name, pin); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "Identity blocked. Existing files and paused work retained.")
	} else {
		if err = client.UnblockPeer(ctx, state, pin, revision); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "Identity unblocked; not paired. Existing work remains paused.")
	}
	return err
}
