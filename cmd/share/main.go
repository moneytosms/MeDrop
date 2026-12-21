package main

import (
	"bytes"
	"context"
	"deviceshare/internal/browser"
	"deviceshare/internal/client"
	"deviceshare/internal/compat"
	"deviceshare/internal/discovery"
	"deviceshare/internal/syncplan"
	"deviceshare/internal/tui"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if e := run(ctx, os.Args[1:]); e != nil {
		fmt.Fprintf(os.Stderr, "%v\n", e)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	config, e := os.UserConfigDir()
	if e != nil {
		return e
	}
	f := flag.NewFlagSet("share", flag.ContinueOnError)
	state := f.String("state", filepath.Join(config, "device-share"), "daemon state directory")
	machine := f.Bool("json", false, "compact JSON output")
	f.Usage = func() {
		fmt.Fprintln(f.Output(), "share [--state PATH] [--json] status|devices|peers|peer-book|discover|inbox|queue|pair|revoke|send|send-group|text|clip|stop|tui|share|sync|scp|rsync|doctor|version|completion|sync-grants|watch|networks")
		f.PrintDefaults()
	}
	if e = f.Parse(args); e != nil {
		if e == flag.ErrHelp {
			return nil
		}
		return e
	}
	a := f.Args()
	if len(a) == 0 {
		f.Usage()
		return nil
	}
	cmd := a[0]
	m := "GET"
	r := cmd
	var p any
	switch cmd {
	case "version":
		if len(a) != 1 {
			return errors.New("usage: version")
		}
		if *machine {
			return json.NewEncoder(os.Stdout).Encode(map[string]string{"version": "0.1.0-dev"})
		}
		fmt.Println("0.1.0-dev")
		return nil
	case "networks":
		return networks(ctx, *state, *machine, a[1:])
	case "doctor":
		if len(a) != 1 {
			return errors.New("usage: doctor")
		}
		diagnosticCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_, statusErr := client.Call(diagnosticCtx, *state, "GET", "status", nil)
		support := map[string]bool{}
		for _, tool := range []string{"scp", "rsync", "wl-paste", "xclip", "pbpaste", "powershell.exe"} {
			_, err := exec.LookPath(tool)
			support[tool] = err == nil
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"state_dir": *state, "daemon_reachable": statusErr == nil, "optional_tools": support, "os": runtime.GOOS, "arch": runtime.GOARCH})

	case "discover":
		if len(a) != 1 {
			return errors.New("usage: discover")
		}
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		devices, e := discovery.Browse(c)
		if e != nil {
			return e
		}
		if !*machine {
			fmt.Fprintln(os.Stderr, "Unverified discovery results. Verify the fingerprint out of band before pairing.")
		}
		return json.NewEncoder(os.Stdout).Encode(devices)
	case "send-group":
		return sendGroup(ctx, *state, a[1:], os.Stdout)
	case "peer-book":
		if len(a) == 1 {
			break
		}
		m = "POST"
		switch {
		case len(a) == 3 && (a[1] == "favorite" || a[1] == "unfavorite"):
			p = map[string]string{"action": a[1], "peer": a[2]}
		case len(a) >= 4 && a[1] == "set-group":
			p = map[string]any{"action": a[1], "group": a[2], "peers": a[3:]}
		case len(a) == 3 && a[1] == "remove-group":
			p = map[string]string{"action": a[1], "group": a[2]}
		default:
			return errors.New("usage: peer-book [favorite NAME | unfavorite NAME | set-group GROUP PEER... | remove-group GROUP]")
		}
	case "queue":
		if len(a) == 4 && a[1] == "expire" {
			m = "POST"
			p = map[string]string{"id": a[2], "action": "expire", "after": a[3]}
			break
		}
		if len(a) != 1 {
			if len(a) != 3 || (a[1] != "cancel" && a[1] != "retry" && a[1] != "prioritize" && a[1] != "discard" && a[1] != "pause" && a[1] != "resume") {
				return errors.New("usage: queue [cancel|retry|prioritize|discard|pause|resume TRANSFER_ID] | queue expire TRANSFER_ID DURATION|never")
			}
			m = "POST"
			p = map[string]string{"id": a[2], "action": a[1]}
		}
	case "inbox":
		if len(a) == 3 && a[1] == "read" {
			return readInboxText(ctx, *state, a[2], *machine, os.Stdout)
		}
		if len(a) == 4 && a[1] == "save" {
			return saveInbox(ctx, *state, a[2], a[3], *machine, os.Stdout)
		}
		if len(a) != 1 {
			return errors.New("usage: inbox [read TRANSFER_KEY | save TRANSFER_KEY DESTINATION]")
		}
	case "devices":
		if len(a) != 1 {
			return errors.New("usage: devices")
		}
		r = "peers"
	case "status", "peers", "stop":
		if len(a) != 1 {
			return errors.New("unexpected arguments")
		}
		if cmd == "stop" {
			m = "POST"
			p = map[string]string{}
		}
	case "completion":
		if len(a) != 2 {
			return errors.New("usage: completion bash|zsh|fish")
		}
		return complete(a[1])
	case "watch":
		r = "sync/watches"
		if len(a) == 1 || len(a) == 2 && a[1] == "list" {
			break
		}
		if len(a) == 3 && (a[1] == "pause" || a[1] == "resume" || a[1] == "remove") {
			m = "POST"
			p = map[string]string{"action": a[1], "id": a[2]}
			break
		}
		if (len(a) == 5 || len(a) == 6) && a[1] == "add" {
			src, err := filepath.Abs(a[4])
			if err != nil {
				return err
			}
			seconds := 60
			if len(a) == 6 {
				seconds, err = strconv.Atoi(a[5])
				if err != nil || seconds <= 0 {
					return errors.New("interval must be positive seconds")
				}
			}
			m = "POST"
			p = map[string]any{"action": "add", "peer": a[2], "grant": a[3], "source": src, "interval_seconds": seconds}
			break
		}
		return errors.New("usage: watch list | add PEER GRANT ROOT [INTERVAL_SECONDS] | pause|resume|remove ID")
	case "sync-grants":
		r = "sync/grants"
		if len(a) == 3 && a[1] == "revoke" {
			if strings.TrimSpace(a[2]) == "" || strings.ContainsAny(a[2], "/\\") || a[2] == "." || a[2] == ".." {
				return errors.New("invalid grant name")
			}
			r += "/" + url.PathEscape(a[2])
			m = "DELETE"
			break
		}
		if len(a) != 1 {
			if a[1] != "add" {
				return errors.New("usage: sync-grants [add [--allow-delete] [--allow-metadata] NAME PEER LOCAL_ROOT | revoke NAME]")
			}
			grant, e := parseSyncGrant(a[2:])
			if e != nil {
				return e
			}
			if grant == nil { // --help
				return nil
			}
			m = "POST"
			p = grant
		}
	case "sync", "rsync", "scp":
		opts := flag.NewFlagSet(cmd, flag.ContinueOnError)
		dry := opts.Bool("dry-run", false, "do not write")
		peer := opts.String("peer", "", "paired remote destination (native sync)")
		grant := opts.String("grant", "", "preapproved grant on destination (native sync)")
		hidden := opts.Bool("include-hidden", false, "include hidden paths (native sync)")
		ignore := opts.String("ignore-file", "", "plain exclude globs file (native sync)")
		var tune nativeSyncOptions
		if cmd == "sync" {
			tune.addFlags(opts)
		}
		excludes := []string{}
		opts.Func("exclude", "exclude a matching path (repeatable; native sync)", func(x string) error { excludes = append(excludes, x); return nil })
		if e := opts.Parse(a[1:]); e != nil {
			if e == flag.ErrHelp {
				return nil
			}
			return e
		}
		xy := opts.Args()
		if *peer != "" || *grant != "" {
			if cmd != "sync" || *peer == "" || *grant == "" || len(xy) != 1 || *hidden {
				return errors.New("usage: sync --peer NAME --grant GRANT [--dry-run] [--gitignore] [--delete] [--preserve-times] [--preserve-permissions] [--ignore-file FILE] [--exclude GLOB] SOURCE")
			}
			abs, e := filepath.Abs(xy[0])
			if e != nil {
				return e
			}
			excludes, e = peerSyncExclusions(abs, *ignore, excludes)
			if e != nil {
				return e
			}
			m = "POST"
			request := map[string]any{"peer": *peer, "grant": *grant, "source": abs, "dry_run": *dry}
			tune.apply(request)
			if len(excludes) != 0 {
				request["exclude"] = excludes
			}
			p = request
			break
		}
		if tune != (nativeSyncOptions{}) {
			return errors.New("gitignore, delete and preserve options require native sync with --peer and --grant")
		}
		if len(xy) != 2 {
			return errors.New("usage: sync|rsync|scp [--dry-run] SOURCE DESTINATION")
		}
		if cmd != "sync" && (*hidden || *ignore != "" || len(excludes) > 0) {
			return errors.New("exclude, ignore-file, include-hidden only apply to native sync")
		}
		if cmd == "scp" {
			if *dry {
				return errors.New("scp dry-run unsupported")
			}
			return compat.SCP(ctx, xy[0], xy[1], os.Stdout, os.Stderr)
		}
		if cmd == "rsync" {
			return compat.Rsync(ctx, xy[0], xy[1], *dry, os.Stdout, os.Stderr)
		}
		plan, e := syncplan.BuildWithOptions(ctx, xy[0], xy[1], syncplan.Options{Exclude: excludes, IncludeHidden: *hidden, IgnoreFile: *ignore})
		if e != nil {
			return e
		}
		if !*dry {
			stats, e := syncplan.ApplyWithStats(ctx, xy[0], xy[1], plan)
			if e != nil {
				return e
			}
			return json.NewEncoder(os.Stdout).Encode(struct {
				Plan  syncplan.Plan       `json:"plan"`
				Stats syncplan.ApplyStats `json:"stats"`
			}{plan, stats})
		}
		return json.NewEncoder(os.Stdout).Encode(plan)
	case "tui":
		if len(a) != 1 {
			return errors.New("usage: tui")
		}
		return tui.Terminal(ctx, *state, os.Stdin, os.Stdout)
	case "share":
		opts := flag.NewFlagSet("share", flag.ContinueOnError)
		listen := opts.String("listen", "", "specific private IP:port for HTTPS sharing")
		cert := opts.String("cert", "", "TLS certificate PEM, trusted by recipient and valid for address")
		key := opts.String("key", "", "TLS private key PEM")
		uploads := opts.String("upload-dir", "", "opt in to uploads into a pre-existing directory")
		downloadLimit := opts.Uint64("download-limit", 0, "HTTPS full download attempts, including interrupted requests (0 means unlimited)")
		qrPath := opts.String("qr", "", "save the HTTPS download preview link as a private PNG")
		if err := opts.Parse(a[1:]); err != nil {
			return err
		}
		if opts.NArg() != 1 {
			return errors.New("usage: share [--listen IP:PORT --cert PEM --key PEM [--qr PNG] [--download-limit N] [--upload-dir DIR]] FILE")
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if (*qrPath != "" || *downloadLimit != 0) && (*listen == "" || *cert == "" || *key == "") {
			return errors.New("--qr and nonzero --download-limit require an explicit HTTPS share (--listen, --cert, --key)")
		}
		if *listen != "" || *cert != "" || *key != "" || *uploads != "" {
			return browser.ServeTLSWithLinks(ctx, opts.Arg(0), *listen, *cert, *key, *uploads, *downloadLimit, func(download, upload string) error {
				if *qrPath != "" {
					if err := saveBrowserQR(*qrPath, download+"?view=1"); err != nil {
						return fmt.Errorf("could not save QR PNG: %w", err)
					}
					fmt.Fprintln(os.Stderr, "Download QR saved. Treat the PNG like the private link. Loopback links are usable only on this device.")
				}
				fmt.Fprintln(os.Stderr, "HTTPS share. Anyone with the applicable link can use it for 10 minutes; Ctrl-C stops it.")
				if *downloadLimit != 0 {
					fmt.Fprintf(os.Stderr, "Full download attempts: %d. An interrupted download counts; no partial retry.\n", *downloadLimit)
				}
				fmt.Println(download)
				if upload != "" {
					fmt.Println(upload)
				}
				return nil
			})
		}
		return browser.Serve(ctx, opts.Arg(0), func(url string) {
			fmt.Fprintln(os.Stderr, "Unencrypted loopback-only download. Expires in 10 minutes; Ctrl-C stops it.")
			fmt.Println(url)
		})
	case "pair":
		if len(a) < 4 {
			return errors.New("usage: pair NAME HOST:PORT VERIFIED_FINGERPRINT [ALTERNATE_ENDPOINT...] (verify out of band, on both devices)")
		}
		m = "POST"
		r = "peers"
		p = map[string]any{"name": a[1], "address": a[2], "fingerprint": a[3], "endpoints": a[4:]}
	case "revoke":
		if len(a) != 2 {
			return errors.New("usage: revoke NAME")
		}
		m = "POST"
		p = map[string]string{"name": a[1]}
	case "send":
		includeHidden := len(a) > 1 && a[1] == "--include-hidden"
		if includeHidden {
			a = a[1:]
			if len(a) > 2 && a[2] == "-" {
				return errors.New("--include-hidden only applies to paths")
			}
		}
		if len(a) == 3 && a[2] == "-" || len(a) == 4 && a[2] == "-" {
			name := "stdin.bin"
			if len(a) == 4 {
				name = a[3]
			}
			raw, err := client.SendStream(ctx, *state, a[1], name, os.Stdin)
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		if len(a) < 3 {
			return errors.New("usage: send [--include-hidden] PEER FILE [FILE...] | send PEER - [DISPLAY_FILENAME]")
		}
		paths := make([]string, 0, len(a)-2)
		for _, name := range a[2:] {
			n, e := filepath.Abs(name)
			if e != nil {
				return e
			}
			paths = append(paths, n)
		}
		m = "POST"
		p = map[string]any{"peer": a[1], "paths": paths, "kind": "file", "include_hidden": includeHidden}
	case "clip":
		if len(a) == 3 && a[1] == "cancel" {
			m, r, p = "POST", "clipboard/cancel", map[string]string{"offer_id": a[2]}
			break
		}
		if len(a) == 3 && a[1] == "pull" {
			m, r, p = "POST", "clipboard/pull", map[string]string{"peer": a[2]}
			break
		}
		if len(a) == 4 && a[1] == "offer" && a[3] == "-" {
			const limit = 64 << 10
			b, err := io.ReadAll(io.LimitReader(os.Stdin, limit+1))
			if err != nil || len(b) == 0 || len(b) > limit || !utf8.Valid(b) {
				return errors.New("clipboard offer requires 1 to 65536 bytes of UTF-8 on stdin")
			}
			m, r, p = "POST", "clipboard/offer", map[string]string{"peer": a[2], "text": string(b)}
			break
		}
		if len(a) != 3 || a[1] != "push" {
			return errors.New("usage: clip push PEER | clip offer PEER - | clip cancel OFFER_ID | clip pull PEER")
		}
		content, e := clipboard(ctx)
		if e != nil {
			return e
		}
		m = "POST"
		r = "send"
		p = map[string]string{"peer": a[2], "text": content, "kind": "clipboard"}
	case "text", "url":
		if len(a) < 3 {
			return errors.New("usage: text|url PEER CONTENT")
		}
		m = "POST"
		r = "send"
		value := strings.Join(a[2:], " ")
		if cmd == "text" && len(a) == 3 && a[2] == "-" {
			b, e := io.ReadAll(io.LimitReader(os.Stdin, (1<<20)+1))
			if e != nil {
				return e
			}
			if len(b) > 1<<20 {
				return errors.New("stdin text exceeds 1 MiB")
			}
			if !utf8.Valid(b) {
				return errors.New("stdin is not valid UTF-8; use send FILE for binary content")
			}
			value = string(b)
		}
		p = map[string]string{"peer": a[1], "text": value, "kind": cmd}
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	b, e := client.Call(ctx, *state, m, r, p)
	if e != nil {
		return e
	}
	if !*machine {
		var w bytes.Buffer
		if json.Indent(&w, b, "", "  ") == nil {
			b = w.Bytes()
		}
	}
	_, e = io.WriteString(os.Stdout, string(b)+"\n")
	return e
}

func clipboard(ctx context.Context) (string, error) {
	var names [][]string
	switch runtime.GOOS {
	case "darwin":
		names = [][]string{{"pbpaste"}}
	case "windows":
		names = [][]string{{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Get-Clipboard -Raw"}}
	default:
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			names = append(names, []string{"wl-paste", "--no-newline", "--type", "text"})
		}
		if os.Getenv("DISPLAY") != "" {
			names = append(names, []string{"xclip", "-selection", "clipboard", "-o"})
		}
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, a := range names {
		cmd := exec.CommandContext(c, a[0], a[1:]...)
		pipe, e := cmd.StdoutPipe()
		if e != nil {
			continue
		}
		if e = cmd.Start(); e != nil {
			continue
		}
		b, e := io.ReadAll(io.LimitReader(pipe, (1<<20)+1))
		if e != nil || len(b) > 1<<20 {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return "", errors.New("clipboard exceeds 1 MiB or cannot be read")
		}
		if e = cmd.Wait(); e == nil {
			return string(b), nil
		}
	}
	return "", errors.New("no usable user-session clipboard command")
}
