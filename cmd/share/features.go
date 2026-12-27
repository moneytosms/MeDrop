package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	"github.com/skip2/go-qrcode"
)

const (
	visibilityUsage = "usage: visibility [everyone|mine|off]"
	internetUsage   = "usage: internet [on|off]"
	clipboardUsage  = "usage: clipboard [on|off|get|put]  (put reads standard input)"
	kindUsage       = "usage: kind laptop|desktop|server|nas|pi|phone|tablet"
	phoneUsage      = "usage: phone [open [FILE...] | status | close]"
)

func cliFeatureError(err error) error {
	if err == nil {
		return nil
	}
	if client.IsNotAvailable(err) {
		return errors.New("This isn't available yet.")
	}
	if client.IsUnreachable(err) {
		return errors.New("MeDrop is not running. Start it with: share daemon start")
	}
	var he *client.HTTPError
	if errors.As(err, &he) {
		lower := strings.ToLower(he.Message)
		if he.Status == http.StatusConflict && strings.Contains(lower, "fixed address") {
			return errors.New("Managed by how MeDrop was started, so this can't be changed here.")
		}
		if he.Status == http.StatusNotFound && strings.Contains(lower, "device not found") {
			return errors.New("That device is no longer nearby.")
		}
	}
	return err
}

func cleanCLI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func visibilityLabel(mode string) string {
	switch mode {
	case client.VisibilityEveryone:
		return "Everyone nearby"
	case client.VisibilityMine:
		return "My devices"
	default:
		return "Off"
	}
}

func internetLabel(st client.RemoteState) string {
	if !st.On {
		return "Off"
	}
	switch st.State {
	case client.RemoteReady:
		return "Ready"
	case client.RemoteBlocked:
		return "This network does not allow it"
	default:
		return "Connecting"
	}
}

func runVisibility(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, visibilityUsage)
		return err
	}
	var mode string
	var err error
	switch len(args) {
	case 0:
		mode, err = client.GetVisibility(ctx, state)
	case 1:
		if !client.ValidVisibility(args[0]) {
			return errors.New(visibilityUsage)
		}
		mode, err = client.SetVisibility(ctx, state, args[0])
	default:
		return errors.New(visibilityUsage)
	}
	if err != nil {
		return cliFeatureError(err)
	}
	if machine {
		return json.NewEncoder(out).Encode(struct {
			Mode string `json:"mode"`
		}{mode})
	}
	_, err = fmt.Fprintln(out, visibilityLabel(mode))
	return err
}

func runInternet(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, internetUsage)
		return err
	}
	var st client.RemoteState
	var err error
	switch len(args) {
	case 0:
		st, err = client.GetRemote(ctx, state)
	case 1:
		switch args[0] {
		case "on":
			st, err = client.SetRemote(ctx, state, true)
		case "off":
			st, err = client.SetRemote(ctx, state, false)
		default:
			return errors.New(internetUsage)
		}
	default:
		return errors.New(internetUsage)
	}
	if err != nil {
		return cliFeatureError(err)
	}
	if machine {
		return json.NewEncoder(out).Encode(st)
	}
	_, err = fmt.Fprintln(out, internetLabel(st))
	return err
}

func runSharedClipboard(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, clipboardUsage)
		return err
	}
	if len(args) == 1 && (args[0] == "get" || args[0] == "put") {
		return runClipboardCopy(ctx, state, args[0], os.Stdin, out)
	}
	var cb client.SharedClipboard
	var err error
	switch len(args) {
	case 0:
		cb, err = client.GetSharedClipboard(ctx, state)
	case 1:
		switch args[0] {
		case "on":
			cb, err = client.SetSharedClipboard(ctx, state, true)
		case "off":
			cb, err = client.SetSharedClipboard(ctx, state, false)
		default:
			return errors.New(clipboardUsage)
		}
	default:
		return errors.New(clipboardUsage)
	}
	if err != nil {
		return cliFeatureError(err)
	}
	if machine {
		return json.NewEncoder(out).Encode(cb)
	}
	label := "Off"
	if cb.On {
		label = "On"
	}
	if _, err := fmt.Fprintln(out, label); err != nil {
		return err
	}
	if cb.Last != nil && cb.Last.From != "" {
		kind := cleanCLI(cb.Last.Kind)
		if kind == "" {
			kind = "item"
		}
		_, err = fmt.Fprintf(out, "Last: %s from %s\n", kind, cleanCLI(cb.Last.From))
		return err
	}
	return nil
}

func isLightTerminalBG() bool {
	parts := strings.Split(strings.TrimSpace(os.Getenv("COLORFGBG")), ";")
	if len(parts) < 2 {
		return false
	}
	bg, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil {
		return false
	}
	return bg == 7 || bg == 15
}

func renderCLIGuestQR(rawURL string) string {
	q, err := qrcode.New(rawURL, qrcode.Low)
	if err != nil {
		return ""
	}
	// In skip2/go-qrcode, inverseColor=false draws light quiet-zone modules
	// with foreground ink (dark terminals), and inverseColor=true draws dark
	// modules with foreground ink (light terminals).
	return q.ToSmallString(isLightTerminalBG())
}

func writeGuestPage(out io.Writer, g *client.GuestPage, machine bool) error {
	if machine {
		return json.NewEncoder(out).Encode(g)
	}
	if g == nil {
		_, err := fmt.Fprintln(out, "No phone link is open.")
		return err
	}
	if qr := renderCLIGuestQR(g.URL); qr != "" {
		if _, err := io.WriteString(out, qr); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(out, cleanCLI(g.URL)); err != nil {
		return err
	}
	status := "Waiting for a phone"
	if g.Visited {
		status = "Opened by a phone"
	}
	if !g.Expires.IsZero() {
		rem := time.Until(g.Expires)
		if rem > 0 {
			mins := int((rem + time.Minute - 1) / time.Minute)
			status += fmt.Sprintf(" · Closes in %d min", mins)
		} else {
			status += " · Expired"
		}
	}
	if _, err := fmt.Fprintln(out, status); err != nil {
		return err
	}
	if len(g.Files) == 0 {
		_, err := fmt.Fprintln(out, "Sharing: Receive only")
		return err
	}
	names := make([]string, 0, len(g.Files))
	for _, f := range g.Files {
		names = append(names, cleanCLI(f))
	}
	_, err := fmt.Fprintf(out, "Sharing: %s\n", strings.Join(names, ", "))
	return err
}

func runPhone(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, phoneUsage)
		return err
	}
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	switch action {
	case "status":
		if len(args) > 1 {
			return errors.New(phoneUsage)
		}
		g, err := client.GetGuest(ctx, state)
		if err != nil {
			return cliFeatureError(err)
		}
		return writeGuestPage(out, g, machine)
	case "open":
		rawPaths := args[1:]
		if len(rawPaths) > 0 && rawPaths[0] == "--" {
			rawPaths = rawPaths[1:]
		}
		paths := make([]string, 0, len(rawPaths))
		for _, p := range rawPaths {
			abs, err := filepath.Abs(p)
			if err != nil {
				return err
			}
			paths = append(paths, abs)
		}
		g, err := client.OpenGuest(ctx, state, paths)
		if err != nil {
			return cliFeatureError(err)
		}
		return writeGuestPage(out, g, machine)
	case "close":
		if len(args) > 1 {
			return errors.New(phoneUsage)
		}
		if err := client.CloseGuest(ctx, state); err != nil {
			return cliFeatureError(err)
		}
		if machine {
			return json.NewEncoder(out).Encode(struct {
				Closed bool `json:"closed"`
			}{true})
		}
		_, err := fmt.Fprintln(out, "Phone link closed.")
		return err
	default:
		return errors.New(phoneUsage)
	}
}

func findLocalSendByName(nearby []client.HomeNearby, target string) (client.HomeNearby, error) {
	var exact, fold []client.HomeNearby
	for _, n := range nearby {
		if n.App != "localsend" || n.ID == "" {
			continue
		}
		if n.Name == target {
			exact = append(exact, n)
		} else if strings.EqualFold(n.Name, target) {
			fold = append(fold, n)
		}
	}
	matches := exact
	if len(matches) == 0 {
		matches = fold
	}
	if len(matches) == 0 {
		return client.HomeNearby{}, nil
	}
	if len(matches) > 1 {
		return client.HomeNearby{}, fmt.Errorf("more than one LocalSend device is named %q; use the terminal app to pick one", cleanCLI(target))
	}
	return matches[0], nil
}

// localSendTarget reports the name in "localsend:NAME". A LocalSend name is
// whatever that device claims, so it is only used when asked for by prefix,
// never because no added device has the name.
func localSendTarget(target string) (string, bool) {
	return strings.CutPrefix(target, "localsend:")
}

func sendToLocalSend(ctx context.Context, state string, machine bool, name string, paths []string, text string, out io.Writer) error {
	nearby, err := client.NearbyDevices(ctx, state)
	if err != nil {
		return cliFeatureError(err)
	}
	match, err := findLocalSendByName(nearby, name)
	if err != nil {
		return err
	}
	if match.ID == "" {
		return fmt.Errorf("no LocalSend device named %q is nearby", cleanCLI(name))
	}
	id, err := client.SendLocalSend(ctx, state, match.ID, paths, text)
	if err != nil {
		return cliFeatureError(err)
	}
	enc := json.NewEncoder(out)
	if !machine {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(map[string]string{"id": id})
}

// runClipboardCopy is the shared clipboard for a computer without one: get
// prints the newest copy from another device, put sends what is piped in.
func runClipboardCopy(ctx context.Context, state, op string, in io.Reader, out io.Writer) error {
	const off = "Shared clipboard is off. Turn it on with: share clipboard on"
	if op == "get" {
		c, err := client.TakeSharedClipboard(ctx, state)
		switch {
		case err != nil:
			return cliFeatureError(err)
		case !c.On:
			return errors.New(off)
		case c.Kind == "picture":
			_, err = out.Write(c.Picture)
		case c.Kind == "":
			return errors.New("Nothing copied on your other devices")
		default:
			// Exactly what was copied, so it can be piped into a file.
			_, err = io.WriteString(out, c.Text)
		}
		return err
	}
	cb, err := client.GetSharedClipboard(ctx, state)
	if err != nil {
		return cliFeatureError(err)
	}
	if !cb.On {
		return errors.New(off)
	}
	raw, err := io.ReadAll(io.LimitReader(in, 1<<20+1))
	if err != nil {
		return err
	}
	if len(raw) == 0 || len(raw) > 1<<20 || !utf8.Valid(raw) {
		return errors.New("clipboard put takes up to 1 MB of text on standard input")
	}
	return cliFeatureError(client.PutSharedClipboard(ctx, state, string(raw)))
}

func runKind(ctx context.Context, state string, args []string, out io.Writer) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		_, err := fmt.Fprintln(out, kindUsage)
		return err
	}
	if _, err := client.Call(ctx, state, "POST", "self/kind", map[string]string{"kind": args[0]}); err != nil {
		return cliFeatureError(err)
	}
	_, err := fmt.Fprintln(out, "Saved")
	return err
}
