package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const incomingPeerPolicyUsage = "usage: receive incoming policy [list | set PEER inherit|manual|automatic]"

func incomingPeerPolicyPrompt(v client.IncomingPolicyView, p client.IncomingPeerPolicyRow, mode string) string {
	effective := client.IncomingEffectivePolicy(mode, *v.DefaultRequireApproval)
	return fmt.Sprintf("Review incoming permission for this exact paired device\nPeer: %s\nFingerprint: %s\nCurrent override: %s (require review: %t)\nNew override: %s (require review: %t)\nDefault requires review: %t\nAll pending approval notices and leases are invalidated by this change.\nIf effective review is off, permitted native transfers from this peer can arrive automatically, including already queued items.\nTrust and separate sync/browser/clipboard-offer permissions are unchanged.", strconv.QuoteToASCII(p.Peer), p.Fingerprint, p.Mode, *p.RequireApproval, mode, effective, *v.DefaultRequireApproval)
}
func confirmIncomingPeerPolicy(ctx context.Context, in io.Reader, out io.Writer, v client.IncomingPolicyView, p client.IncomingPeerPolicyRow, mode string) bool {
	result, e := tea.NewProgram(incomingConfirmation{syncCreateConfirmation{prompt: incomingPeerPolicyPrompt(v, p, mode), action: "save exact peer policy"}}, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	m, ok := result.(incomingConfirmation)
	return e == nil && ok && m.yes && ctx.Err() == nil
}
func runIncomingPeerPolicy(ctx context.Context, state string, machine, interactive bool, args []string, in io.Reader, out io.Writer, confirm func(context.Context, io.Reader, io.Writer, client.IncomingPolicyView, client.IncomingPeerPolicyRow, string) bool) error {
	if len(args) == 0 || (len(args) == 1 && args[0] == "list") {
		v, e := client.ListIncomingPeerPolicies(ctx, state)
		if e != nil {
			return e
		}
		if machine {
			return json.NewEncoder(out).Encode(v)
		}
		fmt.Fprintf(out, "Default requires approval: %t\n", *v.DefaultRequireApproval)
		for _, p := range v.Peers {
			fmt.Fprintf(out, "%s  %s  require review: %t\n", strconv.QuoteToASCII(p.Peer), p.Mode, *p.RequireApproval)
		}
		_, e = fmt.Fprintln(out, "Use receive incoming policy set PEER inherit|manual|automatic to review an exact device.")
		return e
	}
	if len(args) != 3 || args[0] != "set" || (args[2] != "inherit" && args[2] != "manual" && args[2] != "automatic") {
		return errors.New(incomingPeerPolicyUsage)
	}
	if machine || !interactive {
		return errors.New("incoming peer policy changes require interactive review")
	}
	v, e := client.ListIncomingPeerPolicies(ctx, state)
	if e != nil {
		return e
	}
	for _, p := range v.Peers {
		if p.Peer != args[1] {
			continue
		}
		if p.Mode == args[2] {
			_, e = fmt.Fprintln(out, "Incoming peer policy already set.")
			return e
		}
		if !confirm(ctx, in, out, v, p, args[2]) {
			_, e = fmt.Fprintln(out, "No incoming peer policy change submitted.")
			return e
		}
		if e = client.SetIncomingPeerPolicy(ctx, state, v, p, args[2]); e != nil {
			return e
		}
		_, e = fmt.Fprintln(out, "Incoming peer policy saved.")
		return e
	}
	return errors.New("paired peer unavailable; reload policies")
}
