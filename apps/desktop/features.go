package main

import (
	"context"
	"net/http"
	"time"
)

// GuestPage is the open page for a phone without MeDrop.
type GuestPage struct {
	URL     string    `json:"url"`
	Expires time.Time `json:"expires"`
	Files   []string  `json:"files"`
	Visited bool      `json:"visited"`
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
	return a.request(context.Background(), http.MethodPost, "clipboard/shared", map[string]bool{"on": on}, nil)
}
