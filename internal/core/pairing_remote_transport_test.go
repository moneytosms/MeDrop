package core

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/paircard"
)

func remotePairFixture(t *testing.T) (tls.Certificate, tls.Certificate, paircard.RemoteOfferCard, paircard.Card) {
	t.Helper()
	issuer, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	claimant, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o := paircard.RemoteOfferCard{Identity: paircard.Card{Name: "Issuer", Address: "10.42.1.2:4321", Fingerprint: fingerprint(issuer.Certificate[0])}, ClaimAddress: "10.42.1.2:4567", Code: "23456-ABCDE", ExpiresAt: time.Now().Add(time.Minute).Truncate(time.Second)}
	c := paircard.Card{Name: "Claimant", Address: "10.42.1.3:4321", Fingerprint: fingerprint(claimant.Certificate[0])}
	return issuer, claimant, o, c
}

func remotePairWire(t *testing.T, offer paircard.RemoteOfferCard) string {
	t.Helper()
	wire, err := paircard.EncodeRemoteOffer(offer)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestRemotePairTransportPinnedOneTimeReceipt(t *testing.T) {
	issuer, clientCert, offer, claimant := remotePairFixture(t)
	wire := remotePairWire(t, offer)
	lease, err := newRemotePairLease(issuer, wire, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	srv := lease.server(issuer)
	var requests syncatomic.Int32
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		lease.ServeHTTP(w, r)
	})
	s := httptest.NewUnstartedServer(nil)
	s.Config, s.TLS = srv, srv.TLSConfig
	s.StartTLS()
	t.Cleanup(s.Close)
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != offer.ClaimAddress {
			t.Errorf("unexpected claim address: %s", address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
	}
	wrong := offer
	wrong.Identity.Fingerprint = strings.Repeat("1", 64)
	if _, err := redeemRemotePairVia(t.Context(), clientCert, remotePairWire(t, wrong), claimant, dial); err == nil {
		t.Fatal("wrong pin accepted")
	}
	if requests.Load() != 0 {
		t.Fatal("request sent before pin verification")
	}
	var wg sync.WaitGroup
	var successes syncatomic.Int32
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := redeemRemotePairVia(t.Context(), clientCert, wire, claimant, dial)
			if err == nil {
				successes.Add(1)
				if got != offer.Identity {
					t.Error("wrong issuer card")
				}
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("expected one winner: %d", successes.Load())
	}
	if got, ok := lease.pendingIdentity(time.Now()); !ok || got != claimant {
		t.Fatal("missing pending identity")
	}
	if _, err := redeemRemotePairVia(t.Context(), clientCert, wire, claimant, dial); err == nil {
		t.Fatal("consumed offer accepted")
	}
	lease.close()
	if _, ok := lease.pendingIdentity(time.Now()); ok {
		t.Fatal("stale pending identity")
	}
}

func TestRemotePairLeaseBounds(t *testing.T) {
	issuer, _, offer, claimant := remotePairFixture(t)
	wire := remotePairWire(t, offer)
	now := time.Now()
	for _, name := range []string{"expired", "cancelled", "attempt limit"} {
		t.Run(name, func(t *testing.T) {
			lease, err := newRemotePairLease(issuer, wire, now)
			if err != nil {
				t.Fatal(err)
			}
			at := now
			switch name {
			case "expired":
				at = offer.ExpiresAt
			case "cancelled":
				lease.close()
			case "attempt limit":
				for i := 1; i <= pairingMaxFailures; i++ {
					want := http.StatusNotFound
					if i == pairingMaxFailures {
						want = http.StatusTooManyRequests
					}
					if got := lease.claim(at, remotePairClaimRequest{Code: "34567-ABCDE"}, claimant); got != want {
						t.Fatalf("attempt %d: %d", i, got)
					}
				}
			}
			if lease.claim(at, remotePairClaimRequest{Code: offer.Code}, claimant) == http.StatusOK {
				t.Fatal("unavailable offer accepted")
			}
			if _, ok := lease.pendingIdentity(at); ok {
				t.Fatal("failed claim populated pending identity")
			}
		})
	}
}

func TestRemotePairBodyBounds(t *testing.T) {
	for _, input := range []string{`{"code":"a","unknown":true}`, `{} {}`, strings.Repeat("x", remotePairBodyLimit+1)} {
		var req remotePairClaimRequest
		if decodeRemotePairJSON(strings.NewReader(input), &req) == nil {
			t.Fatal("invalid body accepted")
		}
	}
}
