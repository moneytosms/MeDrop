package core

import (
	"net/http"
	"time"
)

type guestState struct{}

// guestView is the open page for a phone without MeDrop.
type guestView struct {
	URL     string    `json:"url"`
	Expires time.Time `json:"expires"`
	Files   []string  `json:"files"`   // names offered for download
	Visited bool      `json:"visited"` // somebody opened the page
}

func (d *daemon) guestView() *guestView { return nil }

func (d *daemon) controlGuest(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not available yet", http.StatusNotImplemented)
}
