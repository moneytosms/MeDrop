package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"deviceshare/internal/client"
	"deviceshare/internal/paircard"
)

const remotePairUsage = `usage: pair remote start --allow-private [TTL_SECONDS]
       pair remote redeem --allow-private -       (read offer card from stdin)
       pair remote status ID | pair remote cancel ID
       pair remote export-qr DESTINATION -          (read offer card from stdin)
Export is offline and creates a new, private PNG. Anyone with the QR can try
to claim this offer before it expires; share it only with the intended device.
A claim shows the identities for verification and never adds a trusted peer.`

func runRemotePairCLI(ctx context.Context, state string, machine bool, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, remotePairUsage)
		return err
	}
	if args[0] == "export-qr" {
		return exportRemotePairQR(machine, args[1:], in, out)
	}
	var payload map[string]any
	route := "pair/remote/" + args[0]
	switch args[0] {
	case "start":
		if len(args) < 2 || len(args) > 3 || args[1] != "--allow-private" {
			return errors.New(remotePairUsage)
		}
		payload = map[string]any{"allow_private_listener": true}
		if len(args) == 3 {
			n, err := strconv.Atoi(args[2])
			if err != nil || n < 30 || n > 300 {
				return errors.New("TTL requires 30–300 seconds")
			}
			payload["ttl_seconds"] = n
		}
	case "redeem":
		if len(args) != 3 || args[1] != "--allow-private" || args[2] != "-" {
			return errors.New(remotePairUsage)
		}
		data, err := io.ReadAll(io.LimitReader(in, paircard.MaxCard+2))
		if err != nil || len(data) > paircard.MaxCard+1 {
			return errors.New("could not read a bounded offer card")
		}
		card := strings.TrimSpace(string(data))
		if _, err := paircard.ParseRemoteOffer(card); err != nil {
			return errors.New("invalid private pairing offer card")
		}
		payload = map[string]any{"allow_private_connection": true, "offer_card": card}
	case "status", "cancel":
		if len(args) != 2 || !validRemotePairID(args[1]) {
			return errors.New("copy the offer ID from pair remote start")
		}
		payload = map[string]any{"id": args[1]}
	default:
		return errors.New(remotePairUsage)
	}
	raw, err := client.Call(ctx, state, "POST", route, payload)
	if err != nil {
		return err
	}
	if args[0] == "cancel" && !machine {
		_, err = fmt.Fprintln(out, "Private pairing offer cancelled.")
		return err
	}
	var buf bytes.Buffer
	if machine {
		err = json.Compact(&buf, raw)
	} else {
		err = json.Indent(&buf, raw, "", "  ")
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, buf.String())
	return err
}

func validRemotePairID(s string) bool {
	return len(s) >= 16 && len(s) <= 80 && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	})
}
