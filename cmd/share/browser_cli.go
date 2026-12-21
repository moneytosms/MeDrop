package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"deviceshare/internal/browser"
)

func browserShare(ctx context.Context, args []string, input io.Reader, output, diagnostic io.Writer) error {
	const usage = "usage: share [--text TEXT|-] [--url URL] [--listen IP:PORT --cert PEM --key PEM [--qr PNG] [--download-limit N] [--upload-dir DIR]] [FILE]"
	opts := flag.NewFlagSet("share", flag.ContinueOnError)
	opts.SetOutput(diagnostic)
	opts.Usage = func() {
		fmt.Fprintln(diagnostic, usage)
		opts.PrintDefaults()
	}
	listen := opts.String("listen", "", "specific private IP:port for HTTPS sharing")
	cert := opts.String("cert", "", "TLS certificate PEM, trusted by recipient and valid for address")
	key := opts.String("key", "", "TLS private key PEM")
	uploads := opts.String("upload-dir", "", "opt in to uploads into a pre-existing directory")
	downloadLimit := opts.Uint64("download-limit", 0, "HTTPS full download attempts, including interrupted requests (0 means unlimited)")
	qrPath := opts.String("qr", "", "save the HTTPS preview link as a private PNG")
	text := opts.String("text", "", "temporary UTF-8 text (64 KiB max); use - for stdin")
	link := opts.String("url", "", "one HTTP or HTTPS URL to open explicitly")
	if err := opts.Parse(args); err != nil {
		return err
	}
	if opts.NArg() > 1 || (opts.NArg() == 0 && *text == "" && *link == "") {
		return errors.New(usage)
	}
	if (*qrPath != "" || *downloadLimit != 0) && (*listen == "" || *cert == "" || *key == "") {
		return errors.New("--qr and nonzero --download-limit require an explicit HTTPS share (--listen, --cert, --key)")
	}
	secure := *listen != "" || *cert != "" || *key != "" || *uploads != ""
	if *text == "-" {
		const limit = 64 << 10
		data, err := io.ReadAll(io.LimitReader(input, limit+1))
		if err != nil {
			return fmt.Errorf("read shared text: %w", err)
		}
		if len(data) == 0 || len(data) > limit {
			return errors.New("shared stdin text must contain 1 to 65536 bytes")
		}
		*text = string(data)
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	rich := *text != "" || *link != ""
	publish := func(first, upload string) error {
		if *qrPath != "" {
			preview := first
			if !rich {
				preview += "?view=1"
			}
			if err := saveBrowserQR(*qrPath, preview); err != nil {
				return fmt.Errorf("could not save QR PNG: %w", err)
			}
			fmt.Fprintln(diagnostic, "Preview QR saved. Treat the PNG like the private link. Loopback links are usable only on this device.")
		}
		if secure {
			fmt.Fprintln(diagnostic, "HTTPS share. Anyone with the applicable link can use it for 10 minutes; Ctrl-C stops it.")
			if *downloadLimit != 0 {
				fmt.Fprintf(diagnostic, "Full download attempts: %d. An interrupted download counts; no partial retry.\n", *downloadLimit)
			}
		} else if rich {
			fmt.Fprintln(diagnostic, "Unencrypted loopback-only preview. Expires in 10 minutes; Ctrl-C stops it.")
		} else {
			fmt.Fprintln(diagnostic, "Unencrypted loopback-only download. Expires in 10 minutes; Ctrl-C stops it.")
		}
		if _, err := fmt.Fprintln(output, first); err != nil {
			return err
		}
		if upload != "" {
			_, err := fmt.Fprintln(output, upload)
			return err
		}
		return nil
	}
	if rich {
		return browser.ServeContent(ctx, browser.ShareContent{File: opts.Arg(0), Text: *text, URL: *link},
			browser.ShareOptions{Listen: *listen, Cert: *cert, Key: *key, UploadDir: *uploads, DownloadLimit: *downloadLimit}, publish)
	}
	if secure {
		return browser.ServeTLSWithLinks(ctx, opts.Arg(0), *listen, *cert, *key, *uploads, *downloadLimit, publish)
	}
	return browser.Serve(ctx, opts.Arg(0), func(link string) { _ = publish(link, "") })
}
