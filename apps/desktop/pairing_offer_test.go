package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPairingOfferBridgeUsesLocalControlOnly(t *testing.T) {
	const id = "fixture-offer"
	const offerCard = "deviceshare://pair?v=2&code=ABCDE-FG234"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Errorf("unexpected request to the local control service")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/v1/pair/offers":
			var request map[string]int
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["ttl_seconds"] != 180 {
				t.Error("expected bounded offer lifetime")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(PairingOfferView{ID: id, Code: "ABCDE-FG234",
				OfferCard: offerCard, QRPNG: "iVBORw0KGgo=", ExpiresAt: time.Now().Add(time.Minute)})
		case "/v1/pair/offers/cancel":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["id"] != id {
				t.Error("expected exact offer ID")
			}
			w.WriteHeader(http.StatusNotFound) // Already expired/consumed is safe to dismiss.
		default:
			t.Error("offer workflow attempted a trust or unrelated request")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := daemonFixture(t, strings.TrimPrefix(srv.URL, "http://"))
	offer, err := a.StartPairingOffer()
	if err != nil || offer.ID != id || offer.OfferCard != offerCard {
		t.Fatal("the offer was not returned to the WebView")
	}
	if err := a.CancelPairingOffer(offer.ID); err != nil {
		t.Fatal(err)
	}
}

func TestPairingOfferBridgeDropsInvalidResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(PairingOfferView{ID: "not-displayable", Code: "ABCDE-FG234",
			OfferCard: "deviceshare://pair?v=2", QRPNG: "not-a-PNG", ExpiresAt: time.Now().Add(time.Minute)})
	}))
	defer srv.Close()
	a := daemonFixture(t, strings.TrimPrefix(srv.URL, "http://"))
	if v, err := a.StartPairingOffer(); err == nil || v.Code != "" || v.OfferCard != "" {
		t.Fatal("malformed offer sent credentials to the WebView")
	}
}
