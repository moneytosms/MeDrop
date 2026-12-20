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
	"time"

	"deviceshare/internal/core"
	"deviceshare/internal/paircard"
)

type Session struct {
	state  string
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func Start(state, listen, name string) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{state: state, cancel: cancel, done: make(chan struct{})}
	go func() { defer close(s.done); s.err = core.Run(ctx, state, listen, name) }()
	return s
}

func (s *Session) Stop() { s.cancel(); <-s.done }

func (s *Session) Call(method, operation, payload string) (string, error) {
	switch method + " " + operation {
	case "GET status", "GET peers", "GET queue", "GET inbox", "POST peers", "POST revoke", "POST send", "POST queue":
	default:
		return "", errors.New("unsupported operation")
	}
	return s.call(method, operation, payload)
}

func (s *Session) call(method, operation, payload string) (string, error) {
	select {
	case <-s.done:
		if s.err != nil {
			return "", s.err
		}
		return "", errors.New("session stopped")
	default:
	}
	addr, err := os.ReadFile(filepath.Join(s.state, "control.addr"))
	if err != nil {
		return "", err
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(string(addr)))
	if err != nil || host != "127.0.0.1" {
		return "", errors.New("invalid control address")
	}
	token, err := os.ReadFile(filepath.Join(s.state, "control.token"))
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(method, "http://"+strings.TrimSpace(string(addr))+"/v1/"+operation, bytes.NewBufferString(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 8 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20+1))
	if err != nil {
		return "", err
	}
	if len(data) > 8<<20 {
		return "", errors.New("response too large")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("daemon status %d: %s", response.StatusCode, data)
	}
	return string(data), nil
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
	var reply struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.Text == "" || len(reply.Text) > 64<<10 {
		return "", errors.New("invalid clipboard response")
	}
	return reply.Text, nil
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
