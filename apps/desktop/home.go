package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The home screen. Every call here is one thing a person can do; addresses,
// networks and certificates stay in the engine.

// Home returns the whole screen. With the last revision it waits until
// something changes. The engine answers within ten seconds either way.
func (a *App) Home(since string, hidden bool) (json.RawMessage, error) {
	raw, err := a.fetchHome(context.Background(), since, hidden || a.WindowIsHidden())
	if err == nil && a.notificationsEnabled.Load() && !a.notificationsAsked() {
		var view backgroundHome
		if json.Unmarshal(raw, &view) == nil && view.canArrive() {
			go a.prepareNotifications()
		}
	}
	return raw, err
}

func (a *App) fetchHome(ctx context.Context, since string, hidden bool) (json.RawMessage, error) {
	path := "home?since=" + url.QueryEscape(since)
	if hidden {
		path += "&background=1"
	}
	var out json.RawMessage
	err := a.call(ctx, http.MethodGet, path, nil, &out, requestOptions{timeout: 14 * time.Second, replyLimit: 8 << 20})
	return out, err
}

// StartEngine runs the bundled engine if it is not running yet. It opens
// nothing to other devices until receiving is turned on.
func (a *App) StartEngine() error { return a.startDaemonAt("auto", false) }

// RestartEngine replaces an engine left running by an older version.
func (a *App) RestartEngine() error {
	if !a.CanStartDaemon() {
		return errors.New("reinstall MeDrop to finish updating")
	}
	_, old, _ := a.loopbackControl()
	if err := a.request(context.Background(), http.MethodPost, "stop", map[string]string{}, nil); err != nil {
		return err
	}
	for range 50 {
		_, token, err := a.loopbackControl()
		if err != nil {
			return a.StartEngine()
		}
		if token != old {
			return nil // the page noticed first and started the new one
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the old version did not close")
}

// SetReceiving is the one switch. The first time it is turned on, files are
// set to arrive in Downloads and never replace anything there.
func (a *App) SetReceiving(on bool) error {
	if on {
		if err := a.useDownloads(); err != nil {
			return err
		}
	}
	return a.request(context.Background(), http.MethodPost, "listening", map[string]bool{"on": on}, nil)
}

func (a *App) useDownloads() error {
	cfg, err := a.GetConfig()
	if err != nil {
		return err
	}
	if home, err := a.homeDir(); err == nil && cfg.Receiving.DefaultDir == "" {
		// Without a Downloads folder, files wait in the app instead.
		_ = a.saveFolder(filepath.Join(home, "Downloads"))
	}
	return nil
}

func (a *App) saveFolder(dir string) error {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return errors.New("that folder is not available")
	}
	return a.request(context.Background(), http.MethodPost, "config", map[string]any{
		"receiving": map[string]string{"default_dir": dir, "conflict_policy": "rename"}}, nil)
}

// ChooseSaveFolder asks where received files should go.
func (a *App) ChooseSaveFolder() error {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Save received files to"})
	if err != nil || dir == "" {
		return err
	}
	return a.saveFolder(dir)
}

// PairWith starts pairing with a nearby device or a scanned code.
func (a *App) PairWith(name, address, card string) error {
	return a.request(context.Background(), http.MethodPost, "pair/nearby/start", map[string]string{"name": name, "address": address, "card": card}, nil)
}

// ConfirmPairing is this person's half of the agreement.
func (a *App) ConfirmPairing(id string, mine bool) error {
	return a.request(context.Background(), http.MethodPost, "pair/nearby/confirm", map[string]string{"id": id, "mode": incomingMode(mine)}, nil)
}

func (a *App) CancelPairing(id string) error {
	return a.request(context.Background(), http.MethodPost, "pair/nearby/cancel", map[string]string{"id": id}, nil)
}

// SyncAskReply is what the other device said about keeping a folder in sync.
type SyncAskReply struct {
	State string `json:"state"`
}

// AskSync asks another device to accept a folder. It is called again until someone answers there.
func (a *App) AskSync(peer, pin, name string) (SyncAskReply, error) {
	var out SyncAskReply
	err := a.call(context.Background(), http.MethodPost, "sync/ask", map[string]string{"peer": peer, "fingerprint": pin, "name": name}, &out, requestOptions{timeout: 12 * time.Second})
	return out, err
}

// AnswerSync allows or refuses a folder another device wants to keep in sync here.
func (a *App) AnswerSync(id string, accept bool, folder string) error {
	return a.request(context.Background(), http.MethodPost, "sync/answer", map[string]any{"id": id, "accept": accept, "root": folder}, nil)
}

// OpenWebsite opens MeDrop's own page and nothing else.
func (a *App) OpenWebsite() { runtime.BrowserOpenURL(a.ctx, "https://moneytosms.github.io/MeDrop/") }

type PairingCode struct {
	Card string `json:"card"`
	PNG  []byte `json:"qr_png"`
}

func (a *App) PairingCode() (PairingCode, error) {
	var out PairingCode
	err := a.request(context.Background(), http.MethodPost, "pair/nearby/card", map[string]string{}, &out)
	return out, err
}

// AnswerIncoming accepts or declines a whole transfer.
func (a *App) AnswerIncoming(id string, accept bool) error {
	action := "decline"
	if accept {
		action = "approve"
	}
	return a.request(context.Background(), http.MethodPost, "incoming/decision", map[string]string{"id": id, "action": action}, nil)
}

func incomingMode(mine bool) string {
	if mine {
		return "automatic"
	}
	return "manual"
}

// SetMine chooses whether a device saves without asking.
func (a *App) SetMine(peer, pin string, mine bool) error {
	var view struct {
		Revision string `json:"revision"`
		Peers    []struct {
			Peer        string `json:"peer"`
			Fingerprint string `json:"fingerprint"`
			Mode        string `json:"mode"`
		} `json:"peers"`
	}
	if err := a.request(context.Background(), http.MethodGet, "incoming/policy", nil, &view); err != nil {
		return err
	}
	for _, p := range view.Peers {
		if p.Peer == peer && p.Fingerprint == pin {
			return a.request(context.Background(), http.MethodPost, "incoming/policy", map[string]string{
				"peer": peer, "fingerprint": pin, "revision": view.Revision, "expected_mode": p.Mode, "mode": incomingMode(mine)}, nil)
		}
	}
	return errors.New("that device is no longer here")
}

// ShowReceived points the file manager at a received file. It never opens it.
func (a *App) ShowReceived(path string) error {
	if !filepath.IsAbs(path) {
		return a.RevealInbox(path)
	}
	var list []inboxExport
	if err := a.request(context.Background(), http.MethodGet, "inbox", nil, &list); err != nil {
		return err
	}
	for _, item := range list {
		if item.Path != path {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("that file was moved or deleted")
		}
		plan, err := revealPlan(desktopGOOS, path)
		if err != nil {
			return err
		}
		if revealRunner(plan) != nil {
			return errors.New("could not open the file manager")
		}
		return nil
	}
	return errors.New("not a received file")
}
