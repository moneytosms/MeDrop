package core

import (
	"net/http"
	"time"
)

const (
	visibilityEveryone = "everyone"
	visibilityMine     = "mine"
	visibilityOff      = "off"
)

func validVisibilityMode(mode string) bool {
	return mode == visibilityEveryone || mode == visibilityMine || mode == visibilityOff
}

// normalizeVisibility migrates legacy configs: receiving on becomes everyone,
// otherwise off (keeping the existing Asked flag for new installs).
func normalizeVisibility(cfg DaemonConfig) string {
	if validVisibilityMode(cfg.Visibility) {
		return cfg.Visibility
	}
	if cfg.Listening.On {
		return visibilityEveryone
	}
	return visibilityOff
}

// visibility says who can see this device: everyone nearby, only paired
// devices, or nobody because receiving is off.
func (d *daemon) visibility() string {
	if d.auto == nil {
		if d.listeningView().On {
			return visibilityEveryone
		}
		return visibilityOff
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return normalizeVisibility(d.data.Config)
}

func (d *daemon) visibilityLocked() string {
	return normalizeVisibility(d.data.Config)
}

func (d *daemon) saveVisibility(mode string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	oldVis := d.data.Config.Visibility
	oldListen := d.data.Config.Listening
	d.data.Config.Visibility = mode
	d.data.Config.Listening = ListeningSettings{Asked: true, On: mode != visibilityOff}
	if err := d.save(); err != nil {
		d.data.Config.Visibility = oldVis
		d.data.Config.Listening = oldListen
		return err
	}
	return nil
}

// applyVisibility drops in-flight stranger pairing state as appropriate,
// reconciles listeners/announcers immediately, and wakes home long-pollers.
func (d *daemon) applyVisibility(mode string) {
	p := &d.nearby
	p.mu.Lock()
	switch mode {
	case visibilityOff:
		p.qrUntil = time.Time{}
		if p.session != nil && p.session.incoming {
			p.clearLocked()
		}
	case visibilityMine:
		if p.session != nil && p.session.incoming && p.session.code == "" && !time.Now().Before(p.qrUntil) {
			p.clearLocked()
		}
	}
	p.mu.Unlock()
	if d.auto != nil {
		d.auto.follow(d.runCtx, d)
	}
	d.wakeHome()
}

func (d *daemon) controlVisibility(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var q struct {
			Mode string `json:"mode"`
		}
		if !decode(w, r, &q) {
			return
		}
		if !validVisibilityMode(q.Mode) {
			http.Error(w, "invalid visibility mode", http.StatusBadRequest)
			return
		}
		if d.auto == nil {
			http.Error(w, "this device was started on one fixed address", http.StatusConflict)
			return
		}
		if err := d.saveVisibility(q.Mode); err != nil {
			http.Error(w, "could not save the setting", http.StatusInternalServerError)
			return
		}
		d.applyVisibility(q.Mode)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	emit(w, struct {
		Mode string `json:"mode"`
	}{d.visibility()})
}
