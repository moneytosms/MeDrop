// This helper emits only a synthetic offline QR fixture for host JVM tests.
package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deviceshare/internal/paircard"
)

func main() {
	if len(os.Args) != 2 {
		panic(errors.New("usage: privateqr temporary-directory"))
	}
	dst := os.Args[1]
	offer := paircard.RemoteOfferCard{
		Identity:     paircard.Card{Name: "Synthetic private QR", Address: "192.168.1.22:9876", Fingerprint: strings.Repeat("a", 64)},
		ClaimAddress: "192.168.1.22:9877",
		Code:         "ABCDE-FG234",
		ExpiresAt:    time.Now().Add(time.Minute).Truncate(time.Second).UTC(),
	}
	card, err := paircard.EncodeRemoteOffer(offer)
	if err != nil {
		panic(err)
	}
	png, err := paircard.RemoteOfferPNG(offer)
	if err != nil {
		panic(err)
	}
	for name, content := range map[string][]byte{"private.png": png, "private.txt": []byte(card + "\n")} {
		if err := os.WriteFile(filepath.Join(dst, name), content, 0600); err != nil {
			panic(err)
		}
	}
}
