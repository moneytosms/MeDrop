package core

import "net/http"

// visibility says who can see this device: everyone nearby, only paired
// devices, or nobody because receiving is off.
func (d *daemon) visibility() string {
	if d.listeningView().On {
		return "everyone"
	}
	return "off"
}

func (d *daemon) controlVisibility(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not available yet", http.StatusNotImplemented)
}
