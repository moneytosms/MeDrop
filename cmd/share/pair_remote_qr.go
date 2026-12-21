package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"deviceshare/internal/paircard"
)

func exportRemotePairQR(machine bool, args []string, in io.Reader, out io.Writer) error {
	const usage = "usage: pair remote export-qr DESTINATION - (read private offer card from stdin)"
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) != 2 || args[1] != "-" || args[0] == "" || strings.HasPrefix(args[0], "-") ||
		strings.ContainsAny(args[0], "\x00\r\n") || filepath.Base(args[0]) == "." ||
		!filepath.IsLocal(filepath.Base(args[0])) {
		return errors.New(usage)
	}
	b, err := io.ReadAll(io.LimitReader(in, paircard.MaxCard+3))
	if err != nil || len(b) > paircard.MaxCard+2 {
		return errors.New("could not read a bounded private pairing offer from stdin")
	}
	text := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if text == "" || len(text) > paircard.MaxCard || strings.ContainsAny(text, "\r\n") || strings.TrimSpace(text) != text {
		return errors.New("expected one private v3 pairing offer from stdin")
	}
	card, err := paircard.ParseRemoteOffer(text)
	if err != nil {
		return errors.New("invalid private v3 pairing offer")
	}
	if !time.Now().Before(card.ExpiresAt) {
		return errors.New("private pairing offer has expired")
	}
	image, err := paircard.RemoteOfferPNG(card)
	if err != nil {
		return errors.New("could not render private pairing QR")
	}
	if !time.Now().Before(card.ExpiresAt) {
		return errors.New("private pairing offer has expired")
	}
	if err := savePrivateQRPNG(args[0], image); err != nil {
		return errors.New("could not create a new private QR file; check the folder and choose an unused destination")
	}
	if machine {
		return json.NewEncoder(out).Encode(struct {
			Saved bool `json:"saved"`
		}{true})
	}
	_, err = fmt.Fprintln(out, "Private pairing QR saved. Share it only with the intended device.")
	return err
}
