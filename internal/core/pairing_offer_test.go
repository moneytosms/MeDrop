package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"deviceshare/internal/paircard"
)

func TestPairingOffersExpiryCancelAndRateLimit(t *testing.T) {
	var offers pairingOffers
	now := time.Now()
	identity := paircard.Card{Name: "Test device", Address: "127.0.0.1:9911", Fingerprint: strings.Repeat("a", 64)}
	first, status := offers.create(now, 30*time.Second, identity)
	if status != 201 || len(first.Code) != 11 || first.Code[5] != '-' {
		t.Fatal("invalid offer")
	}
	for _, c := range first.Code[:5] + first.Code[6:] {
		if !strings.ContainsRune(pairingCodeAlphabet, c) {
			t.Fatal("ambiguous code character")
		}
	}
	if _, status := offers.create(now, time.Minute, identity); status != 409 {
		t.Fatal("replaced active offer")
	}
	if offers.cancel(now, "wrong id") || !offers.cancel(now, first.ID) {
		t.Fatal("cancel did not require the active ID")
	}
	if _, status := offers.create(now, time.Minute, identity); status != 429 {
		t.Fatal("missing creation throttle")
	}
	now = now.Add(pairingCreateDelay)
	second, status := offers.create(now, 30*time.Second, identity)
	if status != 201 || offers.cancel(now, first.ID) {
		t.Fatal("stale cancellation affected new offer")
	}
	if _, status := offers.claim(now.Add(30*time.Second), second.Code); status != 404 {
		t.Fatal("expired offer was claimable")
	}
	now = now.Add(31 * time.Second)
	third, status := offers.create(now, time.Minute, identity)
	if status != 201 {
		t.Fatal("could not create offer after expiry")
	}
	for i := range pairingMaxFailures {
		want := 404
		if i == pairingMaxFailures-1 {
			want = 429
		}
		if _, status := offers.claim(now, "short"); status != want {
			t.Fatalf("incorrect attempt status at %d: %d", i, status)
		}
	}
	if _, status := offers.claim(now, third.Code); status != 404 {
		t.Fatal("locked offer was claimable")
	}
}

func TestPairingControlConcurrentClaimNeverAddsTrust(t *testing.T) {
	receiver, _ := startDaemonPair(t)
	unauthed := *receiver
	unauthed.token = ""
	if code, _ := callControl(&unauthed, http.MethodPost, "/v1/pair/offers", []byte("{}")); code != 403 {
		t.Fatal("offer was accessible without control auth")
	}
	if code, _ := callControl(receiver, http.MethodPost, "/v1/pair/offers", []byte(`{"ttl_seconds":301}`)); code != 400 {
		t.Fatal("unbounded TTL accepted")
	}
	code, body := callControl(receiver, http.MethodPost, "/v1/pair/offers", []byte(`{"ttl_seconds":60}`))
	var offer pairingOffer
	if code != 201 || json.Unmarshal(body, &offer) != nil || offer.Code == "" {
		t.Fatalf("offer status %d or missing response fields", code)
	}
	self, err := paircard.Parse(offer.Card)
	if err != nil || self.Fingerprint != receiver.status.Fingerprint {
		t.Fatal("offer does not contain the actual local v1 card")
	}
	v2, err := paircard.ParseOffer(offer.OfferCard)
	if err != nil || v2.Identity != self || v2.Code != offer.Code || !v2.ExpiresAt.Equal(offer.ExpiresAt.Truncate(time.Second)) {
		t.Fatal("v2 offer did not reproduce this device and one-time code")
	}
	wantPNG, err := paircard.OfferPNG(v2)
	if err != nil || len(offer.QRPNG) == 0 || !bytes.Equal(wantPNG, offer.QRPNG) {
		t.Fatal("missing or incorrect offer QR")
	}
	preview, err := json.Marshal(map[string]string{"card": offer.OfferCard})
	if err != nil {
		t.Fatal(err)
	}
	code, body = callControl(receiver, http.MethodPost, "/v1/pair-card/preview", preview)
	var view struct {
		paircard.Card
		Version   int       `json:"version"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if code != 200 || json.Unmarshal(body, &view) != nil || view.Card != self || view.Version != 2 ||
		!view.ExpiresAt.Equal(v2.ExpiresAt) || bytes.Contains(body, []byte(offer.Code)) {
		t.Fatal("preview did not return just the v2 identity and expiry")
	}
	candidate, err := paircard.Encode(paircard.Card{Name: "New device", Address: "127.0.0.1:2", Fingerprint: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]string{"code": strings.ToLower(offer.Code), "card": candidate})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		code int
		body string
	}
	results := make(chan result, 8)
	var wg sync.WaitGroup
	for range cap(results) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, body := callControl(receiver, http.MethodPost, "/v1/pair/claim", payload)
			results <- result{code, string(body)}
		}()
	}
	wg.Wait()
	close(results)
	winners := 0
	for r := range results {
		if strings.Contains(strings.ToUpper(r.body), offer.Code) {
			t.Fatal("claim echoed the code")
		}
		switch r.code {
		case 200:
			winners++
			if !strings.Contains(r.body, "verify_fingerprints_on_both_devices") || !strings.Contains(r.body, "New device") {
				t.Fatal("claim did not return pending verification")
			}
		case 404:
		default:
			t.Errorf("unexpected claim status %d", r.code)
		}
	}
	if winners != 1 {
		t.Fatalf("got %d successful claims, want exactly one", winners)
	}
	code, body = callControl(receiver, http.MethodGet, "/v1/peers", nil)
	var peers []Peer
	if code != 200 || json.Unmarshal(body, &peers) != nil || len(peers) != 1 || peers[0].Name != "B" {
		t.Fatal("claim modified trusted peers")
	}
}
