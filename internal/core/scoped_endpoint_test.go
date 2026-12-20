package core

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
)

func TestScopedIPv6PeerURLReachesDialer(t *testing.T) {
	addr := "[fe80::1234%eth0]:7890"
	if !validEndpoint(addr) {
		t.Fatal("valid scoped endpoint rejected")
	}
	contacted := false
	tr := &http.Transport{DialContext: func(_ context.Context, network, target string) (net.Conn, error) {
		contacted = true
		if network != "tcp" || target != addr {
			t.Errorf("dial target %s %s, want tcp %s", network, target, addr)
		}
		return nil, errors.New("test only: no network connection")
	}}
	client := &http.Client{Transport: tr}
	for _, path := range []string{"/peer/v1/transfer-0", "/peer/v1/sync"} {
		contacted = false
		req, err := http.NewRequest(http.MethodHead, peerURL(addr, path), nil)
		if err != nil || req.URL.Path != path {
			t.Fatalf("request invalid: %v", err)
		}
		if _, err := client.Do(req); err == nil || !contacted {
			t.Fatalf("expected dialer to receive the original scoped address, got %v", err)
		}
	}
}
