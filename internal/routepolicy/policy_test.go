package routepolicy

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRoutePolicyParseAndMembership(t *testing.T) {
	for _, bad := range []string{"1.2.3.4", "10.0.0.0/33", "10.0.0.0/8,", "::ffff:10.0.0.0/104", strings.Repeat("10.0.0.0/8,", 65)} {
		if _, err := Parse(bad, ""); err == nil {
			t.Fatalf("accepted %q", bad)
		}
		if _, err := Parse("", bad); err == nil {
			t.Fatalf("accepted blocked %q", bad)
		}
	}
	p, err := Parse("10.2.3.4/8, fd00::/8, 127.0.0.0/8 ,10.0.0.0/8", "10.2.0.0/16,127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]bool{
		"10.1.2.3:443": true, "10.2.1.2:443": false, "[::ffff:10.2.1.2]:443": false, "[::ffff:10.1.2.3]:443": true,
		"127.0.0.1:123": false, "127.0.0.2:123": true, "[fd00::123]:1": true, "[fd00::123%eth0]:1": true,
		"localhost:123": false, "8.8.8.8:443": false, "0.0.0.0:1": false, "[::]:1": false,
	} {
		if p.permits(address) != want {
			t.Errorf("%s want %v", address, want)
		}
	}
	v := p.View()
	if !v.Active || len(v.Allow) != 3 || v.Allow[0].String() != "10.0.0.0/8" {
		t.Fatalf("%+v", v)
	}
}

func TestRoutePolicyEnforcesResolvedConnect(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	_, portString, _ := net.SplitHostPort(l.Addr().String())
	if port == 0 {
		t.Fatal("bad port")
	}
	blocked, err := Parse("0.0.0.0/0,::/0", "127.0.0.0/8,::1/128")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{l.Addr().String(), net.JoinHostPort("localhost", portString), "[::ffff:127.0.0.1]:" + portString} {
		conn, err := blocked.Dialer(time.Second)(t.Context(), "tcp", a)
		if conn != nil {
			conn.Close()
			t.Fatal("forbidden actual connect", a)
		}
		if !errors.Is(err, ErrBlocked) {
			t.Fatalf("%s: %v", a, err)
		}
	}
	allowed, err := Parse("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Policy{{}, allowed} {
		conn, err := p.Dialer(time.Second)(t.Context(), "tcp", net.JoinHostPort("localhost", portString))
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
	}
}

func TestPinSeesOnlyPrivateAddresses(t *testing.T) {
	var got []string
	SetPin(func(_ uintptr, to netip.Addr) { got = append(got, to.String()) })
	defer SetPin(nil)
	for _, address := range []string{"127.0.0.1:1", "100.100.0.1:1", "192.168.0.1:1", "8.8.8.8:1"} {
		pinSocket(address, fakeSocket{})
	}
	if len(got) != 1 || got[0] != "192.168.0.1" {
		t.Fatalf("pinned %v", got)
	}
}

type fakeSocket struct{ syscall.RawConn }

func (fakeSocket) Control(f func(uintptr)) error { f(3); return nil }
