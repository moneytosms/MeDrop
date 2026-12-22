package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

type pendingOfferFixture struct {
	declines int
	accepts  int
	text     string
	ok       bool
}

func (*pendingOfferFixture) PeerFingerprint() string        { return strings.Repeat("a", 64) }
func (*pendingOfferFixture) PeerLabel() string              { return strconv.QuoteToASCII("peer\x1bfixture") }
func (p *pendingOfferFixture) Decline(context.Context) bool { p.declines++; return p.ok }

func (p *pendingOfferFixture) AcceptText(context.Context) (string, bool) {
	p.accepts++
	return p.text, p.ok
}

func TestReceivePendingAndDeclineStaySeparate(t *testing.T) {
	offer := &pendingOfferFixture{ok: true}
	checks := 0
	check := func(_ context.Context, state, peer string) checkedClipboardOffer {
		checks++
		if state != "fixture" || peer != "selected" {
			t.Fatal("wrong scope")
		}
		return offer
	}
	run := func(action, stringInput string, machine, interactive bool) (string, error) {
		var out bytes.Buffer
		err := runReceivePending(t.Context(), "fixture", machine, interactive, []string{action, "selected"}, strings.NewReader(stringInput), &out, check, nil, nil)
		return out.String(), err
	}
	if _, err := run("decline", "y\n", false, false); err == nil {
		t.Fatal("noninteractive decline accepted")
	}
	if _, err := run("decline", "y\n", true, true); err == nil {
		t.Fatal("machine decline accepted")
	}
	if checks != 0 || offer.declines != 0 {
		t.Fatal("failed preflight contacted offer")
	}
	if out, err := run("pending", "y\n", true, false); err != nil || out != "{\"state\":\"pending\"}\n" || offer.declines != 0 {
		t.Fatalf("read-only pending: %q %v", out, err)
	}
	for _, line := range []string{"", "y", "Y\n", "y \n", "n\n", "\x1b[200~y\n"} {
		out, err := run("decline", line, false, true)
		if err != nil || !strings.Contains(out, "Nothing was declined") || strings.ContainsRune(out, '\x1b') || offer.declines != 0 {
			t.Fatalf("cancellation: %q %v", out, err)
		}
	}
	if out, err := run("decline", "y\n", false, true); err != nil || !strings.Contains(out, "offer declined") || offer.declines != 1 {
		t.Fatalf("confirmation: %q %v", out, err)
	}
	offer.ok = false
	if out, err := run("decline", "y\r\n", false, true); err == nil || strings.Contains(out, "offer declined") || offer.declines != 2 {
		t.Fatalf("unknown/duplicate: %q %v", out, err)
	}
}

func TestReceivePendingUnavailableDoesNotPromptDecline(t *testing.T) {
	var out bytes.Buffer
	err := runReceivePending(t.Context(), "", false, true, []string{"decline", "peer"}, strings.NewReader("y\n"), &out,
		func(context.Context, string, string) checkedClipboardOffer { return nil }, nil, nil)
	if err != nil || strings.Contains(out.String(), "[y/N]") || !strings.Contains(out.String(), "Nothing was declined") {
		t.Fatalf("unavailable: %q %v", out.String(), err)
	}
}

func TestReceiveAcceptPendingChecksAndDisplaysEscapedText(t *testing.T) {
	fixture := &pendingOfferFixture{text: "<b>\x1b[31mhttps://example.test\u202e</b>\n", ok: true}
	checks := 0
	check := func(_ context.Context, state, peer string) checkedClipboardOffer {
		checks++
		if state != "fixture" || peer != "peer" {
			t.Fatal("wrong target")
		}
		return fixture
	}
	run := func(action, input string, machine, interactive bool) (string, error) {
		var out bytes.Buffer
		err := runReceivePending(t.Context(), "fixture", machine, interactive, []string{action, "peer"}, strings.NewReader(input), &out, check, nil, nil)
		return out.String(), err
	}
	for _, gate := range []struct{ machine, interactive bool }{{false, false}, {true, true}} {
		if _, err := run("accept-pending", "y\n", gate.machine, gate.interactive); err == nil {
			t.Fatal("interactive confirmation bypass")
		}
	}
	if checks != 0 {
		t.Fatal("preflight contacted the daemon")
	}
	for _, line := range []string{"", "y", "Y\n", "y \n", "n\n", "\x1b[200~y\n"} {
		out, err := run("accept-pending", line, false, true)
		if err != nil || !strings.Contains(out, "Nothing was accepted.") || fixture.accepts != 0 {
			t.Fatal("nonaffirming input accepted")
		}
	}
	out, err := run("accept-pending", "y\n", false, true)
	if err != nil || fixture.accepts != 1 || fixture.declines != 0 ||
		!strings.Contains(out, strconv.QuoteToASCII(fixture.text)) || strings.ContainsRune(out, '\x1b') ||
		strings.ContainsRune(out, '\u202e') {
		t.Fatal("interactive accept did not project exact inert literal text")
	}

	fixture.ok = false
	out, err = run("accept-pending", "y\n", false, true)
	if err == nil || !strings.Contains(err.Error(), "may have been consumed") || strings.Contains(out, "Received text") || fixture.accepts != 2 {
		t.Fatal("unconfirmed accept shown as success or retried")
	}
}

func TestReceiveAcceptPendingCompletion(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		var out bytes.Buffer
		if err := writeCompletion(&out, shell); err != nil || !strings.Contains(out.String(), "inbox read save accept pending decline accept-pending") {
			t.Errorf("checked accept missing in %s", shell)
		}
	}
}

func TestReceiveAcceptPendingCopy(t *testing.T) {
	const payload = "unprinted <b>fixture\x1b[31m\u202e</b>"
	for _, tc := range []struct {
		name, input, action, flag, wantErr               string
		json, nonterminal, unavailable, stale, writeFail bool
		check, preflight, accept, write                  int
	}{
		{name: "explicit", input: "y\n", check: 1, preflight: 1, accept: 1, write: 1},
		{name: "default no", input: "\n", check: 1},
		{name: "pasted y", input: "\x1b[200~y\n", check: 1},
		{name: "no tty", input: "y\n", nonterminal: true, wantErr: "requires an interactive terminal"},
		{name: "json", input: "y\n", json: true, wantErr: "does not accept --json"},
		{name: "cannot copy on decline", action: "decline", input: "y\n", wantErr: "usage:"},
		{name: "unsupported flag", flag: "--save-png", input: "y\n", wantErr: "usage:"},
		{name: "preflight fails", input: "y\n", unavailable: true, wantErr: "unavailable", check: 1, preflight: 1},
		{name: "stale offer", input: "y\n", stale: true, wantErr: "may have been consumed", check: 1, preflight: 1, accept: 1},
		{name: "write fails", input: "y\n", writeFail: true, wantErr: "already accepted", check: 1, preflight: 1, accept: 1, write: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			action, flag := tc.action, tc.flag
			if action == "" {
				action = "accept-pending"
			}
			if flag == "" {
				flag = "--copy"
			}
			fixture := &pendingOfferFixture{text: payload, ok: !tc.stale}
			var out bytes.Buffer
			checks, preflights, writes := 0, 0, 0
			err := runReceivePending(t.Context(), "state", tc.json, !tc.nonterminal, []string{action, "desk", flag}, strings.NewReader(tc.input), &out,
				func(_ context.Context, state, peer string) checkedClipboardOffer {
					checks++
					if state != "state" || peer != "desk" {
						t.Fatal("wrong scope")
					}
					return fixture
				},
				func() (receiveClipboardWriter, error) {
					preflights++
					if fixture.accepts != 0 {
						t.Fatal("preflight after consume")
					}
					if tc.unavailable {
						return nil, errors.New(payload)
					}
					return func(ctx context.Context, text string) error {
						writes++
						if fixture.accepts != 1 || text != payload {
							t.Fatal("wrong input")
						}
						if _, ok := ctx.Deadline(); !ok {
							t.Fatal("unbounded write")
						}
						if tc.writeFail {
							return errors.New(payload)
						}
						return nil
					}, nil
				}, func(ctx context.Context, in io.Reader, out io.Writer, label, pin string) bool {
					fmt.Fprintf(out, "Review %s to replace the local clipboard: %s", strconv.QuoteToASCII(label), pin)
					return tc.input == "y\n"
				})
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("wrong error: %v", err)
			}
			if fixture.declines != 0 || checks != tc.check || preflights != tc.preflight || fixture.accepts != tc.accept || writes != tc.write {
				t.Fatal("wrong call counts or replay")
			}
			if strings.Contains(out.String(), "unprinted") || strings.ContainsRune(out.String(), '\x1b') || err != nil && strings.Contains(err.Error(), "unprinted") {
				t.Fatal("secret or terminal controls escaped review boundary")
			}
			if strings.Contains(out.String(), "Clipboard writer accepted") != (tc.name == "explicit") {
				t.Fatal("incorrect success")
			}
			if tc.check == 1 && (!strings.Contains(out.String(), "replace the local clipboard") || !strings.Contains(out.String(), fixture.PeerFingerprint())) {
				t.Fatal("no explicit pinned write review")
			}
		})
	}
}

func TestReceiveAcceptPendingCopyCompletion(t *testing.T) {
	if !strings.Contains(receiveUsage, "receive accept-pending PEER [--copy]") {
		t.Fatal("missing usage")
	}
	for shell, expected := range map[string]string{
		"bash": "== accept-pending ]]; then",
		"zsh":  "== accept-pending ]]; then compadd -- --copy",
		"fish": "__fish_seen_subcommand_from accept accept-pending' -l copy",
	} {
		var out bytes.Buffer
		if err := writeCompletion(&out, shell); err != nil || !strings.Contains(out.String(), expected) {
			t.Errorf("missing copy completion for %s", shell)
		}
	}
}

func TestCheckedClipboardCopyUsesPasteAwareFullReview(t *testing.T) {
	pin := strings.Repeat("a", 64)
	m := syncCreateConfirmation{prompt: "Paired peer: fixture\nFingerprint: " + pin + "\nReplace the local clipboard with literal text.", action: "copy checked text"}
	yes := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}
	if next, cmd := m.Update(yes); cmd != nil || next.(syncCreateConfirmation).yes {
		t.Fatal("unmeasured approval")
	}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 32, Height: 8})
	m = next.(syncCreateConfirmation)
	if next, cmd := m.Update(yes); cmd != nil || next.(syncCreateConfirmation).yes {
		t.Fatal("incomplete paginated review accepted")
	}
	pages, ok := m.pages()
	if !ok || len(pages) < 2 {
		t.Fatal("expected paginated full pin review")
	}
	for range len(pages) - 1 {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
		m = next.(syncCreateConfirmation)
	}
	pasted := yes
	pasted.Paste = true
	if next, cmd := m.Update(pasted); cmd != nil || next.(syncCreateConfirmation).yes {
		t.Fatal("pasted y accepted")
	}
	if next, cmd := m.Update(yes); cmd == nil || !next.(syncCreateConfirmation).yes {
		t.Fatal("literal y did not confirm")
	}
}
