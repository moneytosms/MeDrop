package core

import (
	"context"
	"crypto/tls"
	"net"
	"testing"
	"time"
)

type reportedPairingListener struct {
	net.Listener
	reported net.Addr
}

func (l reportedPairingListener) Addr() net.Addr { return l.reported }

func TestRemotePairBindPrivateLiteralOnly(t *testing.T) {
	for _, a := range []string{"192.168.1.30:4567", "100.64.0.2:8000", "[fd00::1]:443"} {
		if _, err := remotePairBind(a); err != nil {
			t.Errorf("rejected private address %s", a)
		}
	}
	for _, a := range []string{"localhost:9", "127.0.0.1:8000", "0.0.0.0:9", "[::]:9", "1.1.1.1:443", "[fe80::1%eth0]:9"} {
		if _, err := remotePairBind(a); err == nil {
			t.Errorf("accepted nonprivate or ambiguous address %s", a)
		}
	}
}

func TestRemotePairLeaseListenerStopsButPreservesPending(t *testing.T) {
	issuer, clientCert, offer, claimant := remotePairFixture(t)
	wire := remotePairWire(t, offer)
	lease, err := newRemotePairLease(issuer, wire, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	address, err := net.ResolveTCPAddr("tcp", offer.ClaimAddress)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done, err := servePairingLease(ctx, reportedPairingListener{raw, address}, issuer, lease)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(ctx context.Context, n, p string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, n, raw.Addr().String())
	}
	got, err := redeemRemotePairVia(ctx, clientCert, wire, claimant, dial)
	if err != nil || got != offer.Identity {
		t.Fatalf("winning response did not flush: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", raw.Addr().String(), 50*time.Millisecond)
		if err != nil {
			break
		}
		_ = c.Close()
		if time.Now().After(deadline) {
			t.Fatal("winning listener still accepts")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, ok := lease.pendingIdentity(time.Now()); !ok || got != claimant {
		t.Fatal("winning identity discarded before review")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancel did not stop listener")
	}
	if _, ok := lease.pendingIdentity(time.Now()); ok {
		t.Fatal("cancel did not clear pending identity")
	}
}

func TestRemotePairListenerRejectsUnmatchedBind(t *testing.T) {
	issuer, _, offer, _ := remotePairFixture(t)
	lease, err := newRemotePairLease(issuer, remotePairWire(t, offer), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := servePairingLease(t.Context(), raw, tls.Certificate(issuer), lease); err == nil {
		_ = raw.Close()
		t.Fatal("accepted mismatched listener")
	}
	if c, err := net.DialTimeout("tcp", raw.Addr().String(), 100*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("rejected listener was not closed")
	}
}
