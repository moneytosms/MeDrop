package core

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExpiredClipboardOffer(t *testing.T) {
	raw := []byte("synthetic certificate fingerprint fixture")
	pin := fingerprint(raw)
	d := daemon{data: db{Peers: map[string]Peer{"other": {Name: "other", Fingerprint: pin}}},
		clipboardOffer: &clipboardOffer{peer: "other", pin: pin, text: "expired synthetic fixture", expires: time.Now().Add(-time.Second)}}
	r := httptest.NewRequest(http.MethodPost, "https://localhost/peer/v1/clipboard/pull", nil)
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: raw}}}
	w := httptest.NewRecorder()
	d.receiveClipboard(w, r)
	if w.Code != http.StatusNotFound || d.clipboardOffer != nil {
		t.Fatalf("expired offer not discarded, status %d", w.Code)
	}
}

func TestClipboardPullRequiresLocalPermission(t *testing.T) {
	d := daemon{data: db{Peers: map[string]Peer{"other": {Name: "other", Permissions: &Permissions{}}}}}
	r := httptest.NewRequest(http.MethodPost, "http://localhost/v1/clipboard/pull", strings.NewReader(`{"peer":"other"}`))
	w := httptest.NewRecorder()
	d.controlClipboard(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("local permission did not block pull, status %d", w.Code)
	}
}

func TestCancelClipboardOfferReceipt(t *testing.T) {
	id := strings.Repeat("A", 26)
	o := &clipboardOffer{id: id, expires: time.Now().Add(time.Minute)}
	d := daemon{clipboardOffer: o}
	cancel := func(receipt string, status int, reply string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "http://localhost/v1/clipboard/cancel",
			strings.NewReader(`{"offer_id":"`+receipt+`"}`))
		w := httptest.NewRecorder()
		d.controlClipboard(w, r)
		if w.Code != status || !strings.Contains(w.Body.String(), reply) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("cancel got %d %s", w.Code, w.Body.String())
		}
	}
	cancel("invalid", http.StatusBadRequest, "provide an offer ID")
	cancel(strings.Repeat("B", 26), http.StatusOK, `"cancelled":false`)
	if d.clipboardOffer != o {
		t.Fatal("mismatched receipt removed current offer")
	}
	cancel(id, http.StatusOK, `"cancelled":true`)
	if d.clipboardOffer != nil {
		t.Fatal("matching receipt failed to remove current offer")
	}
	cancel(id, http.StatusOK, `"cancelled":false`)

	d.clipboardOffer = &clipboardOffer{id: id, expires: time.Now().Add(-time.Second)}
	cancel(id, http.StatusOK, `"cancelled":false`)
	if d.clipboardOffer != nil {
		t.Fatal("expired offer was retained")
	}
}
