package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/paircard"
)

func TestPairInspectVersionsExpiryAndRedactedOutput(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	const code = "ABCDE-FG234"
	const claim = "192.168.1.2:9001"
	id := paircard.Card{Name: "Å node", Address: "192.168.1.2:9000", Fingerprint: strings.Repeat("a", 64)}
	identity, err := paircard.Encode(id)
	if err != nil {
		t.Fatal(err)
	}
	local, err := paircard.EncodeOffer(paircard.OfferCard{Identity: id, Code: code, ExpiresAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	private, err := paircard.EncodeRemoteOffer(paircard.RemoteOfferCard{Identity: id, Code: code, ClaimAddress: claim, ExpiresAt: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		wire             string
		version          int
		status, guidance string
	}{
		{identity, 1, "identity_only", "Verify the full fingerprint independently"},
		{local, 2, "unexpired", "may already have been used or canceled"},
		{private, 3, "expired", "Ask the issuer for a new offer"},
	} {
		for _, machine := range []bool{false, true} {
			var out bytes.Buffer
			if err := pairInspect(machine, []string{"-"}, strings.NewReader(tc.wire+"\r\n"), &out, now); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); strings.Contains(got, code) || strings.Contains(got, claim) || strings.Contains(got, "deviceshare://") {
				t.Fatal("inspection leaked a pairing credential")
			}
			if machine {
				var got inspectedPairCard
				err := json.Unmarshal(out.Bytes(), &got)
				if err != nil || got.Name != id.Name || got.Address != id.Address || got.Fingerprint != id.Fingerprint ||
					got.Version != tc.version || got.Status != tc.status || (got.ExpiresAt == nil) != (tc.version == 1) {
					t.Fatal("unexpected typed inspection fields")
				}
			} else if !strings.Contains(out.String(), tc.guidance) || !strings.Contains(out.String(), `"\u00c5 node"`) {
				t.Fatal("unsafe or missing inspection details")
			}
		}
	}
	// The untrusted card must not be able to re-expose credentials via its label.
	id.Name = code + " " + claim
	bait, err := paircard.EncodeRemoteOffer(paircard.RemoteOfferCard{Identity: id, Code: code, ClaimAddress: claim, ExpiresAt: now})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := pairInspect(true, []string{"-"}, strings.NewReader(bait), &out, now); err != nil ||
		!strings.Contains(out.String(), "[withheld]") || strings.Contains(out.String(), code) || strings.Contains(out.String(), claim) {
		t.Fatal("credential copied into name was exposed")
	}
}

type pairInspectErrorReader struct{}

func (pairInspectErrorReader) Read([]byte) (int, error) { return 0, errors.New("private IO detail") }

func TestPairInspectInvalidInputNeverEchoed(t *testing.T) {
	const secret = "PRIVATE-CREDENTIAL"
	valid, err := paircard.Encode(paircard.Card{Name: "Fixture", Address: "127.0.0.1:9000", Fingerprint: strings.Repeat("b", 64)})
	if err != nil {
		t.Fatal(err)
	}
	for _, reader := range []io.Reader{
		strings.NewReader(`{"card":"` + secret + `"}`),
		strings.NewReader("deviceshare://pair?code=" + secret),
		strings.NewReader("\x89PNG"),
		strings.NewReader(strings.Repeat("x", paircard.MaxCard+3) + secret),
		strings.NewReader(valid + "\n" + valid),
		strings.NewReader(valid + "#"),
		strings.NewReader(strings.Replace(valid, "Fixture", "Fixture%1B", 1)),
		pairInspectErrorReader{},
	} {
		var out bytes.Buffer
		err := pairInspect(true, []string{"-"}, reader, &out, time.Now())
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "private IO detail") {
			t.Fatal("malformed pairing input emitted secret or success")
		}
	}
	var out bytes.Buffer
	if err := pairInspect(false, []string{secret}, strings.NewReader(valid), &out, time.Now()); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("argv card accepted or printed")
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		out.Reset()
		if err := writeCompletion(&out, shell); err != nil || !strings.Contains(out.String(), "remote inspect") {
			t.Errorf("missing inspect action in %s completion", shell)
		}
	}
}
