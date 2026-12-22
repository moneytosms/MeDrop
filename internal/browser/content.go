package browser

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxSharedText = 64 << 10
	maxSharedURL  = 2 << 10
	shareLifetime = 10 * time.Minute
)

// ShareContent is a temporary preview with at most one file and one link.
type ShareContent struct {
	File string
	Text string
	URL  string
}

// ShareOptions defaults to plaintext on loopback only. Binding an explicit
// address, accepting uploads, or limiting file attempts requires TLS.
type ShareOptions struct {
	Listen, Cert, Key, UploadDir string
	DownloadLimit                uint64
}

type contentPreview struct {
	Text, URL string
	Expires   time.Time
}

// ServeContent publishes the preview capability (and an independent upload
// capability when requested). Its lifetime is at most ten minutes or the
// caller's deadline, whichever comes first. The optional file uses
// ?download=1; visiting the preview never consumes a file attempt.
func ServeContent(ctx context.Context, content ShareContent, opts ShareOptions, publish func(preview, upload string) error) error {
	return serveContent(ctx, content, opts, nil, publish)
}

// ServeContentWithIdentity uses only a previously parsed identity; it cannot
// read or replace certificate files, bind broadly, or accept uploads.
func ServeContentWithIdentity(ctx context.Context, content ShareContent, identity *TLSIdentity, publish func(preview, upload string) error) error {
	if !identity.validNow() {
		return errors.New("prepared private HTTPS identity unavailable")
	}
	return serveContent(ctx, content, ShareOptions{}, identity, publish)
}
func serveContent(ctx context.Context, content ShareContent, opts ShareOptions, identity *TLSIdentity, publish func(preview, upload string) error) error {
	if publish == nil || (content.File == "" && content.Text == "" && content.URL == "") {
		return errors.New("choose text, a URL, or a file to share")
	}
	if len(content.Text) > maxSharedText || !utf8.ValidString(content.Text) || strings.ContainsRune(content.Text, 0) {
		return errors.New("shared text must be valid UTF-8, without NUL, at most 64 KiB")
	}
	if err := validateShareURL(content.URL); err != nil {
		return err
	}
	if opts.DownloadLimit != 0 && content.File == "" {
		return errors.New("a download limit requires a shared file")
	}
	if identity != nil {
		if !identity.validNow() {
			return errors.New("prepared private HTTPS identity unavailable")
		}
		opts.Listen = identity.bind
	} else if opts.Listen == "" && opts.Cert == "" && opts.Key == "" && opts.UploadDir == "" && opts.DownloadLimit == 0 {
		opts.Listen = "127.0.0.1:0"
	} else if err := validateTLSOptions(opts.Listen, opts.Cert, opts.Key); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, shareLifetime)
	if identity != nil {
		bounded, stop := context.WithDeadline(ctx, identity.notAfter)
		defer stop()
		ctx = bounded
	}
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	preview := &contentPreview{Text: content.Text, URL: content.URL, Expires: deadline}
	return serve(ctx, content.File, opts.Listen, opts.Cert, opts.Key, opts.UploadDir, opts.DownloadLimit, preview, identity, publish)
}

func validateShareURL(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > maxSharedURL || !utf8.ValidString(raw) {
		return errors.New("shared URL must be valid UTF-8, at most 2 KiB")
	}
	if strings.ContainsRune(raw, '\\') || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) {
		return errors.New("shared URL must not contain whitespace, controls, or backslashes")
	}
	link, err := url.Parse(raw)
	if err != nil || (link.Scheme != "http" && link.Scheme != "https") || link.Hostname() == "" || link.Opaque != "" || link.User != nil {
		return errors.New("shared URL must be an absolute HTTP or HTTPS link without credentials")
	}
	return nil
}

func validateTLSOptions(bindAddr, cert, key string) error {
	host, _, err := net.SplitHostPort(bindAddr)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || !(ip.IsPrivate() || ip.IsLoopback() || ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&192 == 64) {
		return errors.New("HTTPS share requires a specific private or loopback IP address")
	}
	if cert == "" || key == "" {
		return errors.New("HTTPS share requires both certificate and private key")
	}
	return nil
}
