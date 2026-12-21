package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/paircard"
)

const pairInspectUsage = `usage: pair inspect - (read one pairing card URI from stdin)
Inspects v1 identity, v2 local-offer or v3 private-offer text offline.
No credentials, connections or trust changes. PNG images are not accepted.`

type inspectedPairCard struct {
	Version     int        `json:"version"`
	Status      string     `json:"status"`
	Name        string     `json:"name"`
	Address     string     `json:"address"`
	Fingerprint string     `json:"fingerprint"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

func pairInspect(machine bool, args []string, in io.Reader, out io.Writer, now time.Time) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, pairInspectUsage)
		return err
	}
	if len(args) != 1 || args[0] != "-" {
		return errors.New(pairInspectUsage)
	}
	raw, err := io.ReadAll(io.LimitReader(in, paircard.MaxCard+3))
	if err != nil || len(raw) > paircard.MaxCard+2 {
		return errors.New("could not read a bounded pairing card from stdin")
	}
	text := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if text == "" || len(text) > paircard.MaxCard || strings.ContainsAny(text, "\r\n#") || strings.TrimSpace(text) != text {
		return errors.New("expected one pairing card URI on stdin")
	}

	var result inspectedPairCard
	if id, err := paircard.Parse(text); err == nil {
		result = pairInspectedIdentity(1, id, now, nil)
	} else if offer, err := paircard.ParseOffer(text); err == nil {
		result = pairInspectedIdentity(2, offer.Identity, now, &offer.ExpiresAt, offer.Code)
	} else if offer, err := paircard.ParseRemoteOffer(text); err == nil {
		result = pairInspectedIdentity(3, offer.Identity, now, &offer.ExpiresAt, offer.Code, offer.ClaimAddress)
	} else {
		return errors.New("invalid or unsupported pairing card URI")
	}
	if machine {
		return json.NewEncoder(out).Encode(result)
	}
	if _, err := fmt.Fprintf(out, "Pairing card v%d (not verified)\nDevice: %s\nTransfer address: %s\nFull fingerprint: %s\n", result.Version,
		strconv.QuoteToASCII(result.Name), strconv.QuoteToASCII(result.Address), result.Fingerprint); err != nil {
		return err
	}
	if result.ExpiresAt != nil {
		note := "Unexpired on this clock; the offer may already have been used or canceled."
		if result.Status == "expired" {
			note = "Expired on this clock. Ask the issuer for a new offer."
		}
		if _, err := fmt.Fprintf(out, "Expiry: %s\n%s\n", result.ExpiresAt.Format(time.RFC3339), note); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(out, "Verify the full fingerprint independently before pairing. No trust was added.")
	return err
}

func pairInspectedIdentity(version int, card paircard.Card, now time.Time, expiry *time.Time, private ...string) inspectedPairCard {
	status := "identity_only"
	if expiry != nil {
		status = "unexpired"
		if !now.Before(*expiry) {
			status = "expired"
		}
	}
	// These fields come from an untrusted card. Do not echo an offered code
	// or private claim address even if it was copied into the visible label.
	redact := func(value string) string {
		for _, credential := range private {
			if credential != "" && strings.Contains(strings.ToLower(value), strings.ToLower(credential)) {
				return "[withheld]"
			}
		}
		return value
	}
	return inspectedPairCard{version, status, redact(card.Name), redact(card.Address), card.Fingerprint, expiry}
}
