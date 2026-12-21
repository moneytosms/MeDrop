package core

import (
	"errors"
	"net"
	"testing"
	"time"
)

func TestPairingAdmissionsBoundsRawSockets(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := boundedPairingListener(raw)
	t.Cleanup(func() { _ = l.Close() })
	dial := func() net.Conn {
		t.Helper()
		c, err := net.DialTimeout("tcp", l.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	var opened []net.Conn
	for range maxRemotePairSockets {
		dial()
		c, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		opened = append(opened, c)
	}
	dial()
	next := make(chan net.Conn, 1)
	go func() { c, _ := l.Accept(); next <- c }()
	select {
	case c := <-next:
		if c != nil {
			_ = c.Close()
		}
		t.Fatal("accepted above socket cap")
	case <-time.After(30 * time.Millisecond):
	}
	_ = opened[0].Close()
	_ = opened[0].Close()
	select {
	case c := <-next:
		if c == nil {
			t.Fatal("freed slot did not admit socket")
		}
		t.Cleanup(func() { _ = c.Close() })
	case <-time.After(time.Second):
		t.Fatal("freed slot did not wake accept")
	}
	waiting := make(chan error, 1)
	go func() { _, err := l.Accept(); waiting <- err }()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-waiting:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("accept after close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("close left accept waiting")
	}
}
