package main

import (
	"bytes"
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

	"deviceshare/internal/client"
	"github.com/skip2/go-qrcode"
)

const (
	visibilityUsage = "usage: visibility [everyone|mine|off]"
	internetUsage   = "usage: internet [on|off]"
	clipboardUsage  = "usage: clipboard [on|off]"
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

func isUnknownPeerErr(err error) bool {
	var he *client.HTTPError
	if errors.As(err, &he) {
		lower := strings.ToLower(he.Message)
		return (he.Status == http.StatusBadRequest || he.Status == http.StatusNotFound) &&
			strings.Contains(lower, "unknown peer")
	}
	return false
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

func sendWithLocalSendFallback(ctx context.Context, state string, machine bool, target string, paths []string, text, kind string, includeHidden bool, out io.Writer) error {
	var payload any
	if kind == "file" {
		payload = map[string]any{"peer": target, "paths": paths, "kind": "file", "include_hidden": includeHidden}
	} else {
		payload = map[string]string{"peer": target, "text": text, "kind": kind}
	}
	b, err := client.Call(ctx, state, http.MethodPost, "send", payload)
	if err != nil && (kind == "file" || kind == "text") && isUnknownPeerErr(err) {
		nearby, nErr := client.NearbyDevices(ctx, state)
		if nErr == nil {
			match, mErr := findLocalSendByName(nearby, target)
			if mErr != nil {
				return mErr
			}
			if match.ID != "" {
				if includeHidden {
					return errors.New("LocalSend does not support --include-hidden")
				}
				jobID, lErr := client.SendLocalSend(ctx, state, match.ID, paths, text)
				if lErr != nil {
					return cliFeatureError(lErr)
				}
				b, err = json.Marshal(struct {
					ID string `json:"id"`
				}{jobID})
			}
		}
	}
	if err != nil {
		return err
	}
	if !machine {
		var w bytes.Buffer
		if json.Indent(&w, b, "", "  ") == nil {
			b = w.Bytes()
		}
	}
	_, err = io.WriteString(out, string(b)+"\n")
	return err
}
