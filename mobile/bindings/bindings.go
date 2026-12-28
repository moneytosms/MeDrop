// Package bindings exposes the same daemon and control API used by the CLI.
package bindings

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"deviceshare/internal/core"
	"deviceshare/internal/paircard"
)

type Session struct {
	state         string
	ctx           context.Context
	cancel        context.CancelFunc
	done          chan struct{}
	err           error
	richPull      sync.Mutex
	richOffer     sync.Mutex
	historyAction sync.Mutex
}

func Start(state, listen, name string) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{state: state, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	go func() { defer close(s.done); s.err = core.Run(ctx, state, listen, name) }()
	return s
}

func (s *Session) Stop() { s.cancel(); <-s.done }

func (s *Session) Call(method, operation, payload string) (string, error) {
	switch method + " " + operation {
	case "GET config":
		return s.GetConfig()
	case "POST config":
		return s.UpdateConfig(payload)
	case "GET status", "GET peers", "GET queue", "GET inbox", "POST peers", "POST revoke", "POST send", "POST queue",
		"POST visibility", "POST self/kind",
		"GET update/download", "POST update/download",
		"GET remote", "POST remote",
		"GET guest", "POST guest", "DELETE guest",
		"POST localsend/send",
		"GET clipboard/shared", "POST clipboard/shared",
		"GET peers/blocked", "POST peers/unblock":
		return s.call(method, operation, payload)
	default:
		return "", errors.New("unsupported operation")
	}
}

// GetConfig returns the daemon's receiving configuration as JSON. The caller
// must treat per-peer folders as local daemon paths, not as remote input.
func (s *Session) GetConfig() (string, error) {
	return s.call(http.MethodGet, "config", "")
}

// UpdateConfig sends one partial receiving-configuration update. Unknown
// fields, invalid policies and unsafe path text are rejected here so the UI
// cannot accidentally widen the control surface.
func (s *Session) UpdateConfig(payload string) (string, error) {
	if err := validateConfigUpdate(payload); err != nil {
		return "", err
	}
	return s.call(http.MethodPost, "config", payload)
}

type receivingUpdate struct {
	ConflictPolicy      *string `json:"conflict_policy,omitempty"`
	DefaultDir          *string `json:"default_dir,omitempty"`
	PreserveTimes       *bool   `json:"preserve_times,omitempty"`
	PreservePermissions *bool   `json:"preserve_permissions,omitempty"`
}

type perPeerUpdate struct {
	ReceivingDir *string `json:"receiving_dir"`
}

type configUpdate struct {
	Receiving *receivingUpdate         `json:"receiving,omitempty"`
	PerPeer   map[string]perPeerUpdate `json:"per_peer,omitempty"`
}

func validateConfigUpdate(payload string) error {
	if len(payload) == 0 {
		return errors.New("empty config update")
	}
	if len(payload) > 32<<10 {
		return errors.New("config update too large")
	}
	var update configUpdate
	decoder := json.NewDecoder(strings.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&update); err != nil {
		return fmt.Errorf("invalid config update: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("invalid config update")
	}
	if update.Receiving == nil && len(update.PerPeer) == 0 {
		return errors.New("config update has no settings")
	}
	if receiving := update.Receiving; receiving != nil {
		if receiving.ConflictPolicy != nil {
			switch *receiving.ConflictPolicy {
			case "reject", "rename", "overwrite":
			default:
				return errors.New("conflict policy must be reject, rename or overwrite")
			}
		}
		if receiving.DefaultDir != nil {
			if err := validateConfigDir(*receiving.DefaultDir); err != nil {
				return err
			}
		}
	}
	if len(update.PerPeer) > 512 {
		return errors.New("too many per-peer settings")
	}
	for name, settings := range update.PerPeer {
		if strings.TrimSpace(name) != name || name == "" || len(name) > 100 ||
			strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) }) >= 0 {
			return errors.New("invalid per-peer name")
		}
		if settings.ReceivingDir == nil {
			return errors.New("per-peer update requires receiving_dir")
		}
		if err := validateConfigDir(*settings.ReceivingDir); err != nil {
			return err
		}
	}
	return nil
}

func validateConfigDir(dir string) error {
	if len(dir) > 4096 {
		return errors.New("receiving folder path too long")
	}
	if strings.IndexFunc(dir, func(r rune) bool { return r == 0 || unicode.IsControl(r) }) >= 0 {
		return errors.New("receiving folder path contains control characters")
	}
	if dir != "" && !filepath.IsAbs(dir) {
		return errors.New("receiving folder must be an empty value or an absolute path")
	}
	return nil
}

func (s *Session) call(method, operation, payload string) (string, error) {
	data, err := s.callResponse(context.Background(), method, operation, payload, 8<<20, 8*time.Second)
	return string(data), err
}

func (s *Session) callResponse(ctx context.Context, method, operation, payload string, limit int64, timeout time.Duration) ([]byte, error) {
	select {
	case <-s.done:
		if s.err != nil {
			return nil, s.err
		}
		return nil, errors.New("session stopped")
	default:
	}
	addr, err := os.ReadFile(filepath.Join(s.state, "control.addr"))
	if err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(string(addr)))
	if err != nil || host != "127.0.0.1" {
		return nil, errors.New("invalid control address")
	}
	token, err := os.ReadFile(filepath.Join(s.state, "control.token"))
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+strings.TrimSpace(string(addr))+"/v1/"+operation, bytes.NewBufferString(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: timeout, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("response too large")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("daemon status %d: %s", response.StatusCode, data)
	}
	return data, nil
}

var transport = &http.Transport{Proxy: nil, MaxIdleConns: 4, IdleConnTimeout: 15 * time.Second}

// InspectPairCard parses a portable pairing card without changing peer trust.
func InspectPairCard(text string) (string, error) {
	card, err := paircard.Parse(text)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(card)
	return string(data), err
}

// InspectAndroidPairingCard routes supported QR versions to a local review.
// It never returns a pairing code, connects, redeems an offer, or trusts a
// peer. The v2 local-only offer is identity review only; v3 is the supported
// remote private pairing protocol.
func InspectAndroidPairingCard(text string) (string, error) {
	type preview struct {
		Kind string `json:"kind"`
		paircard.Card
		ExpiresAt string `json:"expires_at,omitempty"`
	}
	var out preview
	if card, err := paircard.Parse(text); err == nil {
		out = preview{Kind: "identity", Card: card}
	} else if offer, err := paircard.ParseOffer(text); err == nil {
		if !time.Now().Before(offer.ExpiresAt) {
			return "", errors.New("pairing card expired")
		}
		out = preview{Kind: "local_offer_identity", Card: offer.Identity, ExpiresAt: offer.ExpiresAt.Format(time.RFC3339)}
	} else if offer, err := paircard.ParseRemoteOffer(text); err == nil {
		if !time.Now().Before(offer.ExpiresAt) {
			return "", errors.New("pairing card expired")
		}
		out = preview{Kind: "private_offer", Card: offer.Identity, ExpiresAt: offer.ExpiresAt.Format(time.RFC3339)}
	} else {
		return "", errors.New("invalid pairing card")
	}
	data, err := json.Marshal(out)
	return string(data), err
}

// clipboardCall binds the UI's selected identity; only these typed operations
// can reach the clipboard routes through this bridge.
func (s *Session) clipboardCall(operation, peer, pin, text string) (string, error) {
	if _, err := hex.DecodeString(pin); len(pin) != 64 || err != nil || strings.TrimSpace(peer) == "" {
		return "", errors.New("choose an explicitly trusted device")
	}
	data, err := json.Marshal(struct {
		Peer string `json:"peer"`
		Pin  string `json:"target_fingerprint"`
		Text string `json:"text,omitempty"`
	}{peer, pin, text})
	if err != nil {
		return "", err
	}
	return s.call(http.MethodPost, operation, string(data))
}

// OfferClipboard exposes only the supplied composer text to the selected peer.
func (s *Session) OfferClipboard(peer, pin, text string) (string, error) {
	return s.clipboardCall("clipboard/offer", peer, pin, text)
}

// PullClipboard retrieves one offer. The caller must not copy it implicitly.
func (s *Session) PullClipboard(peer, pin string) (string, error) {
	raw, err := s.clipboardCall("clipboard/pull", peer, pin, "")
	if err != nil {
		return "", err
	}
	preview, err := decodeClipboardPreview([]byte(raw))
	if err != nil || preview.format == "png" {
		return "", errors.New("invalid clipboard response")
	}
	return preview.text, nil
}

// CancelClipboardOffer only cancels the exact receipt, never a later offer.
func (s *Session) CancelClipboardOffer(id string) (bool, error) {
	data, err := json.Marshal(map[string]string{"offer_id": id})
	if err != nil {
		return false, err
	}
	raw, err := s.call(http.MethodPost, "clipboard/cancel", string(data))
	if err != nil {
		return false, err
	}
	var reply struct {
		Cancelled bool `json:"cancelled"`
	}
	err = json.Unmarshal([]byte(raw), &reply)
	return reply.Cancelled, err
}
