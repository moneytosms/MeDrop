package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func aboutRequest(d *daemon) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, pairPathPrefix+"about", nil)
	w := httptest.NewRecorder()
	d.receivePairing(w, r, "peer-pin")
	return w
}

func TestAboutReturnsOnlyIdentityAndIsRateLimited(t *testing.T) {
	d := &daemon{label: "Desk", auto: &autoListener{open: map[string]*openListener{"10.0.0.2": {address: "10.0.0.2:49821"}}},
		data: db{Config: DaemonConfig{Listening: ListeningSettings{On: true}}}}
	w := aboutRequest(d)
	if w.Code != http.StatusOK {
		t.Fatalf("about status %d: %s", w.Code, w.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got) != 2 || got["name"] != "Desk" || got["device"] != ownDevice() {
		t.Fatalf("unexpected about response %s (%v)", w.Body, err)
	}
	if got := aboutRequest(d).Code; got != http.StatusTooManyRequests {
		t.Fatalf("second about status %d", got)
	}
}

func TestAboutIsUnavailableWhenReceivingIsOff(t *testing.T) {
	d := &daemon{label: "Desk", auto: &autoListener{open: map[string]*openListener{"10.0.0.2": {address: "10.0.0.2:49821"}}}}
	if got := aboutRequest(d).Code; got != http.StatusForbidden {
		t.Fatalf("about status %d while off", got)
	}
}

func TestLyingAboutCannotChangeTrust(t *testing.T) {
	d := &daemon{data: db{Peers: map[string]Peer{"real": {Name: "Real", Fingerprint: "real"}}}}
	before := d.data.Peers["real"]
	// An identity answer is display data only; no path in the answer handler
	// calls trustPeer or writes the peer book.
	d.label = "Liar"
	d.data.Config.Listening.On = true
	d.auto = &autoListener{open: map[string]*openListener{"10.0.0.2": {address: "10.0.0.2:49821"}}}
	_ = aboutRequest(d)
	after := d.data.Peers["real"]
	if after.Name != before.Name || after.Fingerprint != before.Fingerprint || len(d.data.Peers) != 1 {
		t.Fatal("about changed paired identity state")
	}
}
