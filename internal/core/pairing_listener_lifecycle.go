package core

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

var pairingMeshRange = netip.MustParsePrefix("100.64.0.0/10")

// remotePairBind accepts only the concrete private address already used for
// transfers. It does not create a listener and must follow local user opt-in.
func remotePairBind(transferAddress string) (string, error) {
	host, _, err := net.SplitHostPort(transferAddress)
	if err != nil {
		return "", errRemotePairing
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return "", errRemotePairing
	}
	ip = ip.Unmap()
	if !ip.IsPrivate() && !pairingMeshRange.Contains(ip) {
		return "", errRemotePairing
	}
	return net.JoinHostPort(ip.String(), "0"), nil
}

// servePairingLease owns a previously and explicitly bound private listener.
// A successful or exhausted lease stops accepting immediately, but a winner
// survives in memory for local review until daemon cancellation or expiry.
func servePairingLease(ctx context.Context, raw net.Listener, cert tls.Certificate, l *remotePairLease) (<-chan struct{}, error) {
	if raw == nil {
		return nil, errRemotePairing
	}
	if l == nil || raw.Addr().String() != l.host || ctx.Err() != nil || !time.Now().Before(l.deadline) {
		_ = raw.Close()
		return nil, errRemotePairing
	}
	if _, err := remotePairBind(l.host); err != nil {
		_ = raw.Close()
		return nil, err
	}
	limited := boundedPairingListener(raw)
	s := l.server(cert)
	terminal := make(chan struct{})
	var once sync.Once
	s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.ServeHTTP(w, r)
		l.mu.Lock()
		spent := l.code == ""
		l.mu.Unlock()
		if spent {
			once.Do(func() { close(terminal) })
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer l.close()
		defer s.Close()
		defer limited.Close()
		expiry := time.NewTimer(time.Until(l.deadline))
		defer expiry.Stop()
		ended := make(chan error, 1)
		go func() { ended <- s.ServeTLS(limited, "", "") }()
		select {
		case <-ctx.Done():
			return
		case <-expiry.C:
			return
		case <-ended:
			return
		case <-terminal:
		}
		// Shutdown closes the accept path first and lets the winning response
		// finish. Cancellation and expiry can still interrupt graceful draining.
		drained := make(chan error, 1)
		go func() {
			drain, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			drained <- s.Shutdown(drain)
		}()
		select {
		case <-ctx.Done():
			return
		case <-expiry.C:
			return
		case err := <-drained:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				_ = s.Close()
			}
		}
		select {
		case <-ctx.Done():
		case <-expiry.C:
		}
	}()
	return done, nil
}
