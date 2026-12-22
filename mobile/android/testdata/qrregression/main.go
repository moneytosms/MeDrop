// Emit deterministic, synthetic cards that exposed uneven QR module widths
// and ZXing finder-pattern failures. No real identities or network listeners.
package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"deviceshare/internal/paircard"
)

func write(dir, stem, text string, png []byte, err error) {
	if err != nil {
		panic(err)
	}
	for name, data := range map[string][]byte{stem + ".png": png, stem + ".txt": []byte(text + "\n")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			panic(err)
		}
	}
}

func main() {
	if len(os.Args) != 2 {
		panic("usage: qrregression temporary-directory")
	}
	dir := os.Args[1]
	fingerprint := func(i int) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("QR fixture %d", i))))
	}
	for _, i := range []int{193, 197, 275, 344, 497} {
		c := paircard.Card{Name: "QR fixture", Address: fmt.Sprintf("127.0.0.1:%d", 32768+i*31), Fingerprint: fingerprint(i)}
		text, err := paircard.Encode(c)
		if err != nil {
			panic(err)
		}
		img, err := paircard.PNG(c)
		write(dir, fmt.Sprintf("regression-%03d-v1", i), text, img, err)
	}
	for _, i := range []int{6, 9, 14, 36} {
		c := paircard.RemoteOfferCard{
			Identity:     paircard.Card{Name: "Synthetic private QR", Address: "192.168.1.22:9876", Fingerprint: fingerprint(i)},
			ClaimAddress: "192.168.1.22:9877", Code: "ABCDE-FG234", ExpiresAt: time.Unix(1797927091, 0).UTC(),
		}
		text, err := paircard.EncodeRemoteOffer(c)
		if err != nil {
			panic(err)
		}
		img, err := paircard.RemoteOfferPNG(c)
		write(dir, fmt.Sprintf("regression-%03d-v3", i), text, img, err)
	}
}
