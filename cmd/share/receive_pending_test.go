package main

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
)

type pendingOfferFixture struct {
	declines int
	accepts  int
	text     string
	ok       bool
}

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
		err := runReceivePending(t.Context(), "fixture", machine, interactive, []string{action, "selected"}, strings.NewReader(stringInput), &out, check)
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
		func(context.Context, string, string) checkedClipboardOffer { return nil })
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
		err := runReceivePending(t.Context(), "fixture", machine, interactive, []string{action, "peer"}, strings.NewReader(input), &out, check)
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
