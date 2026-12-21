package core

import (
	"net"
	"sync"
)

const maxRemotePairSockets = 4

// pairingAdmissions bounds raw sockets before TLS, including incomplete
// handshakes. Closing the wrapper also unblocks an Accept waiting for room.
type pairingAdmissions struct {
	net.Listener
	slots   chan struct{}
	done    chan struct{}
	closing sync.Once
}

func boundedPairingListener(l net.Listener) *pairingAdmissions {
	return &pairingAdmissions{Listener: l, slots: make(chan struct{}, maxRemotePairSockets), done: make(chan struct{})}
}

func (l *pairingAdmissions) Accept() (net.Conn, error) {
	select {
	case <-l.done:
		return nil, net.ErrClosed
	case l.slots <- struct{}{}:
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &pairingSocket{Conn: c, release: func() { <-l.slots }}, nil
}

func (l *pairingAdmissions) Close() error {
	var err error
	l.closing.Do(func() {
		close(l.done)
		err = l.Listener.Close()
	})
	return err
}

type pairingSocket struct {
	net.Conn
	release func()
	closed  sync.Once
}

func (c *pairingSocket) Close() error {
	err := c.Conn.Close()
	c.closed.Do(c.release)
	return err
}
