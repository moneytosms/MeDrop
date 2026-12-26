package core

import "net/http"

type remoteState struct{}

// remoteView tells whether paired devices can reach this one over the internet.
type remoteView struct {
	On    bool   `json:"on"`
	State string `json:"state"` // off, connecting, ready or blocked
}

func (d *daemon) remoteView() remoteView { return remoteView{State: "off"} }

func (d *daemon) controlRemote(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not available yet", http.StatusNotImplemented)
}
