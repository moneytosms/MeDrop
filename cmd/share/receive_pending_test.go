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
	ok       bool
}

func (*pendingOfferFixture) PeerLabel() string              { return strconv.QuoteToASCII("peer\x1bfixture") }
func (p *pendingOfferFixture) Decline(context.Context) bool { p.declines++; return p.ok }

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
