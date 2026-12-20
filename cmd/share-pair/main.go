package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"deviceshare/internal/client"
	"deviceshare/internal/paircard"
)

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: share-pair export [--state DIR] [--png PATH] | inspect < scanned-card.txt")
	}
	switch args[0] {
	case "inspect":
		if len(args) != 1 {
			return errors.New("usage: share-pair inspect < scanned-card.txt")
		}
		raw, e := io.ReadAll(io.LimitReader(os.Stdin, paircard.MaxCard+1))
		if e != nil {
			return e
		}
		c, e := paircard.Parse(string(raw))
		if e != nil {
			return e
		}
		fmt.Fprintln(os.Stderr, "Preview only. Verify the fingerprint with the peer owner and pair explicitly on both devices.")
		return json.NewEncoder(os.Stdout).Encode(c)
	case "export":
		home, e := os.UserConfigDir()
		if e != nil {
			return e
		}
		fs := flag.NewFlagSet("share-pair export", flag.ContinueOnError)
		state := fs.String("state", filepath.Join(home, "device-share"), "local daemon state")
		pngFile := fs.String("png", "", "optional destination; cannot overwrite")
		override := fs.String("address", "", "optional reachable address of this daemon")
		if e = fs.Parse(args[1:]); e != nil {
			return e
		}
		if fs.NArg() != 0 {
			return errors.New("unexpected arguments")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		raw, e := client.Call(ctx, *state, "GET", "status", nil)
		if e != nil {
			return e
		}
		var c paircard.Card
		if e = json.Unmarshal(raw, &c); e != nil {
			return e
		}
		if *override != "" {
			c.Address = *override
		}
		code, e := paircard.Encode(c)
		if e != nil {
			return e
		}
		if *pngFile != "" {
			image, e := paircard.PNG(c)
			if e != nil {
				return e
			}
			f, e := os.OpenFile(*pngFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			_, e = f.Write(image)
			ce := f.Close()
			if e != nil {
				return e
			}
			if ce != nil {
				return ce
			}
		}
		fmt.Fprintln(os.Stderr, "This card is not a secret or an automatic trust grant. Only accept a card verified with the peer owner.")
		fmt.Println(code)
		return nil
	default:
		return errors.New("expected export or inspect")
	}
}
func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
