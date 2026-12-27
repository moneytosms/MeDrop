package main

import (
	"bytes"
	"context"
	"deviceshare/internal/client"
	"deviceshare/internal/compat"
	"deviceshare/internal/discovery"
	"deviceshare/internal/syncplan"
	"deviceshare/internal/tui"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/charmbracelet/x/term"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

// releaseVersion is overridden at build time by release packaging via
// -ldflags "-X main.releaseVersion=<version>". Local builds retain the dev marker.
var releaseVersion = "0.1.0-dev"

func writeVersion(out io.Writer, machine bool) error {
	if machine {
		return json.NewEncoder(out).Encode(map[string]string{"version": releaseVersion})
	}
	_, err := fmt.Fprintln(out, releaseVersion)
	return err
}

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
		fmt.Fprintln(f.Output(), "share [--state PATH] [--json] visibility|internet|clipboard|kind|phone|status|devices|peers|trust|peer-book|transfers|discover|inbox|receive|queue|pair|revoke|send|send-group|text|clip|stop|tui|share|sync|scp|rsync|doctor|version|completion|sync-grants|watch|networks|config|history|daemon")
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
	if a[0] == "trust" {
		if len(a) == 1 || len(a) == 2 && (a[1] == "-h" || a[1] == "--help" || a[1] == "help") {
			_, err := fmt.Fprintln(os.Stdout, trustUsage)
			return err
		}
		if a[1] == "blocked" || a[1] == "block" || a[1] == "unblock" {
			return runBlockedTrust(ctx, *state, *machine, term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()), a[1:], os.Stdin, os.Stdout, confirmBlockedTrust)
		}
		a, e = trustCommand(a[1:])
		if e != nil {
			return e
		}
	}
	if a[0] == "receive" {
		if len(a) >= 2 && a[1] == "incoming" {
			return runIncoming(ctx, *state, *machine, term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()), a[2:], os.Stdin, os.Stdout, confirmIncoming)
		}
		if len(a) == 2 && (a[1] == "--help" || a[1] == "-h") {
			_, err := fmt.Fprintln(os.Stdout, receiveUsage)
			return err
		}
		if len(a) >= 2 && (a[1] == "pending" || a[1] == "decline" || a[1] == "accept-pending") {
			return runReceivePending(ctx, *state, *machine,
				term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()), a[1:],
				os.Stdin, os.Stdout, checkReceiveClipboardOffer, preflightReceiveClipboardWriter, confirmReviewedClipboardCopy)
		}
		if len(a) == 4 && a[1] == "accept" && a[3] == "--copy" {
			return copyReceivedText(ctx, *state, *machine, a[2], os.Stdout, preflightReceiveClipboardWriter)
		}
		a, e = receiveCommand(a[1:])
		if e != nil {
			return e
		}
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
		return writeVersion(os.Stdout, *machine)
	case "visibility":
		return runVisibility(ctx, *state, *machine, a[1:], os.Stdout)
	case "internet":
		return runInternet(ctx, *state, *machine, a[1:], os.Stdout)
	case "kind":
		return runKind(ctx, *state, a[1:], os.Stdout)
	case "clipboard":
		return runSharedClipboard(ctx, *state, *machine, a[1:], os.Stdout)
	case "phone":
		return runPhone(ctx, *state, *machine, a[1:], os.Stdout)
	case "daemon":
		return runDaemon(ctx, *state, *machine, a[1:], os.Stdout)
	case "history":
		return runClipboardHistory(ctx, *state, *machine, a[1:], os.Stdout)
	case "config":
		if len(a) >= 2 && a[1] == "receive-folder" {
			return runReviewedReceiveFolder(ctx, *state, *machine,
				term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()), a[2:], os.Stdin, os.Stdout)
		}
		return runConfig(ctx, *state, *machine, a[1:], os.Stdout)
	case "networks":
		return networks(ctx, *state, *machine, a[1:])
	case "doctor":
		if len(a) != 1 {
			return errors.New("usage: doctor")
		}
		return doctor(ctx, *state, os.Stdout)
	case "discover":
		if len(a) == 2 && a[1] == "--managed" {
			raw, err := client.Call(ctx, *state, "GET", "discovery", nil)
			if err != nil {
				return errors.New("managed discovery status unavailable")
			}
			if !*machine {
				fmt.Fprintln(os.Stderr, "Unverified candidates only. Compare full fingerprints before pairing.")
			}
			_, err = fmt.Fprintln(os.Stdout, string(raw))
			return err
		}
		if len(a) != 1 {
			return errors.New("usage: discover [--managed]")
		}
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
	case "transfers":
		return runTransfers(ctx, *state, *machine, a[1:], os.Stdout)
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
		if len(a) == 2 && (a[1] == "--help" || a[1] == "-h" || a[1] == "help") {
			_, err := fmt.Fprintln(os.Stdout, inboxUsage)
			return err
		}
		if len(a) == 2 && a[1] == "archived" {
			return listArchivedInbox(ctx, *state, *machine, os.Stdout)
		}
		if len(a) >= 2 && a[1] == "restore" {
			return restoreInbox(ctx, *state, a[2:], *machine, os.Stdout)
		}
		if len(a) >= 2 && a[1] == "dismiss" {
			return dismissInbox(ctx, *state, a[2:], *machine, os.Stdout)
		}
		if len(a) >= 2 && a[1] == "forward" {
			return forwardInbox(ctx, *state, a[2:], *machine, os.Stdout)
		}
		if len(a) == 3 && a[1] == "read" {
			return readInboxText(ctx, *state, a[2], *machine, os.Stdout)
		}
		if len(a) == 4 && a[1] == "save" {
			return saveInbox(ctx, *state, a[2], a[3], *machine, os.Stdout)
		}
		if len(a) != 1 {
			return errors.New(inboxUsage)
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
		if len(a) == 2 && (a[1] == "--help" || a[1] == "-h") {
			_, err := fmt.Fprintln(os.Stdout, watchUsage)
			return err
		}
		r = "sync/watches"
		if len(a) == 1 || len(a) == 2 && a[1] == "list" {
			break
		}
		if len(a) == 3 && (a[1] == "pause" || a[1] == "resume" || a[1] == "remove") {
			m = "POST"
			p = map[string]string{"action": a[1], "id": a[2]}
			break
		}
		if a[1] == "add" {
			payload, err := parseWatchAdd(a[2:])
			if errors.Is(err, flag.ErrHelp) {
				_, err := fmt.Fprintln(os.Stdout, watchUsage)
				return err
			}
			if err != nil {
				return err
			}
			m, p = "POST", payload
			break
		}
		return errors.New(watchUsage)
	case "sync-grants":
		const usage = "usage: sync-grants [add [--allow-delete] [--allow-metadata] NAME PEER LOCAL_ROOT | revoke [--revision REVISION] NAME]"
		r = "sync/grants"
		if len(a) >= 2 && a[1] == "revoke" {
			if len(a) == 3 && (a[2] == "--help" || a[2] == "-h") {
				_, err := fmt.Fprintln(os.Stdout, usage)
				return err
			}
			if len(a) == 5 && a[2] == "--revision" {
				if err := client.RevokeReviewedSyncGrant(ctx, *state, a[4], a[3]); err != nil {
					return err
				}
				_, err := fmt.Fprintln(os.Stdout, `{"ok":true}`)
				return err
			}
			if len(a) != 3 || strings.HasPrefix(a[2], "-") {
				return errors.New(usage)
			}
			if strings.TrimSpace(a[2]) == "" || strings.ContainsAny(a[2], "/\\") || a[2] == "." || a[2] == ".." {
				return errors.New("invalid grant name")
			}
			r += "/" + url.PathEscape(a[2])
			m = "DELETE"
			break
		}
		if len(a) != 1 {
			if a[1] != "add" {
				return errors.New(usage)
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
		var reviewCreate, reviewPin, applyCreate, createResult string
		var applyBatch bool
		var createFiles []string
		if cmd == "sync" {
			tune.addFlags(opts)
			opts.StringVar(&reviewCreate, "review-create", "", "check one root-level name without sending a file")
			opts.StringVar(&applyCreate, "apply-create", "", "review and explicitly create one new file on a paired Linux recipient")
			opts.String("create-as", "", "explicit new destination basename for --review-create or --apply-create; never replaces")
			opts.BoolVar(&applyBatch, "apply-create-batch", false, "review and explicitly create 2 to 8 new files on a paired Linux recipient")
			opts.Func("create-file", "root-level file for --apply-create-batch (repeatable)", func(name string) error {
				if len(createFiles) >= client.MaxReviewedCreateBatchItems {
					return errors.New("reviewed create batch only accepts up to 8 files")
				}
				createFiles = append(createFiles, name)
				return nil
			})
			opts.StringVar(&createResult, "create-result", "", "look up a historical reviewed-create result without sending a file")
			opts.StringVar(&reviewPin, "fingerprint", "", "full paired recipient fingerprint for an explicit sync review, create, or result lookup")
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
		if consumed, err := maybeSyncCreateBatch(ctx, *state, *machine, opts, xy,
			applyBatch, *peer, *grant, reviewPin, createFiles, os.Stdin, os.Stdout); consumed {
			return err
		}
		if consumed, err := maybeSyncCreateResult(ctx, *state, *machine, opts, xy,
			*peer, reviewPin, createResult, os.Stdout); consumed {
			return err
		}
		if consumed, err := maybeSyncCreateApply(ctx, *state, *machine, opts, xy,
			*peer, *grant, applyCreate, reviewPin, os.Stdin, os.Stdout); consumed {
			return err
		}
		if consumed, err := maybeSyncCreateReview(ctx, *state, *machine, opts, xy,
			*peer, *grant, reviewCreate, reviewPin, os.Stdout); consumed {
			return err
		}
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
		return browserShare(ctx, a[1:], os.Stdin, os.Stdout, os.Stderr)
	case "pair":
		if len(a) > 1 && a[1] == "inspect" {
			// Preserve manual pairing for an existing alias named "inspect".
			if len(a) < 4 {
				return pairInspect(*machine, a[2:], os.Stdin, os.Stdout, time.Now())
			}
			if _, _, err := net.SplitHostPort(a[2]); err != nil {
				return pairInspect(*machine, a[2:], os.Stdin, os.Stdout, time.Now())
			}
		}
		if len(a) > 1 && a[1] == "remote" {
			return runRemotePairCLI(ctx, *state, *machine, a[2:], os.Stdin, os.Stdout)
		}
		if len(a) < 4 {
			return errors.New("usage: pair NAME HOST:PORT VERIFIED_FINGERPRINT [ALTERNATE_ENDPOINT...] (verify out of band, on both devices) | pair inspect - | pair remote --help")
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
		if len(a) > 1 && a[1] == "--snapshot" {
			return sendSnapshot(ctx, *state, a[2:], os.Stdout)
		}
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
			return errors.New("usage: send [--include-hidden] PEER FILE [FILE...] | send localsend:NAME FILE [FILE...] | send PEER - [DISPLAY_FILENAME] | send --snapshot --fingerprint FULL_PIN PEER FILE")
		}
		paths := make([]string, 0, len(a)-2)
		for _, name := range a[2:] {
			n, e := filepath.Abs(name)
			if e != nil {
				return e
			}
			paths = append(paths, n)
		}
		if name, ok := localSendTarget(a[1]); ok {
			if includeHidden {
				return errors.New("LocalSend does not support --include-hidden")
			}
			return sendToLocalSend(ctx, *state, *machine, name, paths, "", os.Stdout)
		}
		m = "POST"
		p = map[string]any{"peer": a[1], "paths": paths, "kind": "file", "include_hidden": includeHidden}
	case "clip":
		if len(a) > 1 && a[1] == "request-file" {
			return clipRequestFile(ctx, *state, *machine, term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()), a[2:], os.Stdin, os.Stdout)
		}
		if len(a) > 2 && a[1] == "requests" && a[2] == "send" {
			return clipApproveFileRequest(ctx, *state, *machine, term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()), a[3:], os.Stdin, os.Stdout)
		}
		if len(a) > 1 && a[1] == "requests" {
			return clipRequests(ctx, *state, *machine, a[2:], os.Stdout)
		}
		if len(a) > 1 && a[1] == "offer-file-ref" || len(a) == 4 && a[1] == "pull" && a[3] == "--allow-file-ref" {
			return clipFileRef(ctx, *state, *machine, a[1:], os.Stdout)
		}
		if len(a) > 4 && a[1] == "offer" {
			return clipTyped(ctx, *state, *machine, a[2:], os.Stdin, os.Stdout)
		}
		if len(a) > 1 && a[1] == "auto" {
			return runClipAuto(ctx, *state, *machine, a[2:], os.Stdout)
		}
		if len(a) > 1 && a[1] == "history" {
			return runClipboardHistory(ctx, *state, *machine, a[2:], os.Stdout)
		}
		if len(a) == 2 && (a[1] == "--help" || a[1] == "-h") {
			_, err := fmt.Fprintln(os.Stdout, clipUsage+"\n"+clipFileRefUsage+"\n"+clipRequestsUsage+"\n"+clipboardApproveUsage)
			return err
		}
		if len(a) > 1 && a[1] == "offer-png" || len(a) > 3 && a[1] == "pull" {
			return clipPNG(ctx, *state, *machine, a[1:], os.Stdout)
		}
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
		if name, ok := localSendTarget(a[1]); ok && cmd == "text" {
			return sendToLocalSend(ctx, *state, *machine, name, nil, value, os.Stdout)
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
