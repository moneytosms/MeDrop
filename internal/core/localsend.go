package core

import "net/http"

type localSendState struct{}

func (d *daemon) localSendNearby() []homeNearby { return nil }

func (d *daemon) controlLocalSend(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not available yet", http.StatusNotImplemented)
}
