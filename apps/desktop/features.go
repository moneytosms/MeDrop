package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// GuestPage is the open page for a phone without MeDrop.
type GuestPage struct {
	URL      string    `json:"url"`
	Expires  time.Time `json:"expires"`
	Files    []string  `json:"files"`
	Visited  bool      `json:"visited"`
	Network  string    `json:"network,omitempty"`
	Networks []string  `json:"networks,omitempty"`
}

// SharedClipboard is the one switch and what arrived last.
type SharedClipboard struct {
	On   bool `json:"on"`
	Last *struct {
		From string    `json:"from"`
		At   time.Time `json:"at"`
		Kind string    `json:"kind"`
	} `json:"last,omitempty"`
}

// BlockedPeer is a device that was blocked locally. It must be unblocked
// before it can be added again.
type BlockedPeer struct {
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	Revision    string    `json:"revision"`
	BlockedAt   time.Time `json:"blocked_at"`
}

func validBlockedHex(s string) bool {
	return len(s) == 64 && strings.ToLower(s) == s && validBookPin(s)
}

// SetVisibility chooses who can see this device: everyone, mine or off.
func (a *App) SetVisibility(mode string) error {
	if mode != "off" {
		if err := a.useDownloads(); err != nil {
			return err
		}
	}
	return a.request(context.Background(), http.MethodPost, "visibility", map[string]string{"mode": mode}, nil)
}

// SetRemote lets paired devices on other networks reach this one.
func (a *App) SetRemote(on bool) error {
	return a.request(context.Background(), http.MethodPost, "remote", map[string]bool{"on": on}, nil)
}

// OpenGuest opens a page any phone can use. Without files it only receives.
func (a *App) OpenGuest(paths []string) (GuestPage, error) {
	if paths == nil {
		paths = []string{}
	}
	var out GuestPage
	err := a.request(context.Background(), http.MethodPost, "guest", map[string][]string{"paths": paths}, &out)
	return out, err
}

// OpenGuestOn opens a page on the chosen network ("lan", "mesh", or "" for default).
func (a *App) OpenGuestOn(paths []string, network string) (GuestPage, error) {
	if paths == nil {
		paths = []string{}
	}
	if network != "" && network != "lan" && network != "mesh" {
		return GuestPage{}, errors.New("choose Wi-Fi or Tailscale")
	}
	var out GuestPage
	err := a.request(context.Background(), http.MethodPost, "guest", map[string]any{"paths": paths, "network": network}, &out)
	return out, err
}

// SetGuestNetwork reopens the current guest page on "lan" or "mesh", keeping its offered files.
func (a *App) SetGuestNetwork(network string) (GuestPage, error) {
	if network != "lan" && network != "mesh" {
		return GuestPage{}, errors.New("choose Wi-Fi or Tailscale")
	}
	var out GuestPage
	err := a.request(context.Background(), http.MethodPost, "guest", map[string]any{"network": network, "keep_files": true}, &out)
	return out, err
}

// AddGuestFiles offers more files on the open page, so a phone on it keeps its link.
func (a *App) AddGuestFiles(paths []string) error {
	return a.request(context.Background(), http.MethodPost, "guest", map[string]any{"paths": paths, "add": true}, nil)
}

func (a *App) CloseGuest() error {
	return a.request(context.Background(), http.MethodDelete, "guest", nil, nil)
}

// SendNearby sends to a device that uses the LocalSend app.
func (a *App) SendNearby(id string, paths []string, text string) error {
	return a.request(context.Background(), http.MethodPost, "localsend/send", map[string]any{"id": id, "paths": paths, "text": text}, nil)
}

func (a *App) GetSharedClipboard() (SharedClipboard, error) {
	var out SharedClipboard
	err := a.request(context.Background(), http.MethodGet, "clipboard/shared", nil, &out)
	return out, err
}

func (a *App) SetSharedClipboard(on bool) error {
	if on {
		if err := clipboardReady(); err != nil {
			return err // say why, instead of a switch that does nothing
		}
	}
	return a.request(context.Background(), http.MethodPost, "clipboard/shared", map[string]bool{"on": on}, nil)
}

// BlockedPeers lists devices that are currently blocked on this computer.
func (a *App) BlockedPeers() ([]BlockedPeer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out []BlockedPeer
	if err := a.request(ctx, http.MethodGet, "peers/blocked", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return []BlockedPeer{}, nil
	}
	return out, nil
}

// UnblockPeer removes a blocked device entry matching both fingerprint and
// revision. It never re-pairs or resumes transfers automatically.
func (a *App) UnblockPeer(fingerprint, revision string) error {
	if !validBlockedHex(fingerprint) || !validBlockedHex(revision) {
		return errors.New("invalid blocked device entry")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.request(ctx, http.MethodPost, "peers/unblock", map[string]string{
		"fingerprint": fingerprint,
		"revision":    revision,
	}, nil)
}
