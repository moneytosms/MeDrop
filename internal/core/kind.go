package core

import (
	"net/http"
	"slices"
)

// What a person can say this device is. It picks the drawing on other devices;
// the headless ones also start receiving from the person's own devices, since
// nobody is there to turn it on.
var kinds = []string{"laptop", "desktop", "server", "nas", "pi", "phone", "tablet"}

func validKind(k string) bool { return slices.Contains(kinds, k) }

func headlessKind(k string) bool { return k == "server" || k == "nas" || k == "pi" }

// controlSelfKind serves POST /v1/self/kind {"kind":"laptop"}.
func (d *daemon) controlSelfKind(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var q struct {
		Kind string `json:"kind"`
	}
	if !decode(w, r, &q) {
		return
	}
	// No kind: the person skipped the first-run questions.
	if q.Kind == "" {
		d.mu.Lock()
		old := d.data.Config.SetupSkipped
		d.data.Config.SetupSkipped = true
		err := d.save()
		if err != nil {
			d.data.Config.SetupSkipped = old
		}
		d.mu.Unlock()
		if err != nil {
			http.Error(w, "could not save the setting", http.StatusInternalServerError)
			return
		}
		d.wakeHome()
		emit(w, map[string]string{"kind": ""})
		return
	}
	if !validKind(q.Kind) {
		http.Error(w, "kind must be laptop, desktop, server, nas, pi, phone or tablet", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	old := d.data.Config.SelfKind
	d.data.Config.SelfKind = q.Kind
	unset := d.data.Config.Visibility == "" && !d.data.Config.Listening.Asked
	if err := d.save(); err != nil {
		d.data.Config.SelfKind = old
		d.mu.Unlock()
		http.Error(w, "could not save the setting", http.StatusInternalServerError)
		return
	}
	d.mu.Unlock()
	// A choice already made about who can send is left alone.
	if headlessKind(q.Kind) && unset {
		if err := d.saveVisibility("mine"); err != nil {
			http.Error(w, "could not save the setting", http.StatusInternalServerError)
			return
		}
	}
	d.wakeHome()
	emit(w, map[string]string{"kind": q.Kind})
}
