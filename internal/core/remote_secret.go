package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

// Two paired devices share one secret, agreed the next time they meet on the
// same network. The one with the lower identity picks it and the other takes
// it, so it does not matter who asks, how often, or whether both ask at once.
const (
	peerRemotePath   = "/peer/v1/remote"
	remoteMeetAgain  = 10 * time.Minute
	remoteBodyLimit  = 1 << 10
	remoteViaAddress = "internet"
)

type remoteSecretMessage struct {
	Secret string `json:"secret,omitempty"`
}

var errNotPaired = errors.New("not paired")

// keepRemoteSecret stores the secret for a device that is still paired. An
// empty one means: the one we have, or a new one.
func (d *daemon) keepRemoteSecret(pin, secret string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, _, ok := d.findPeerByFingerprintLocked(pin); !ok {
		return "", errNotPaired
	}
	s := &d.remote
	s.mu.Lock()
	defer s.mu.Unlock()
	old, had := s.saved.Pairs[pin]
	if secret == "" {
		if secret = old; !had {
			secret = random()
		}
	}
	if secret == old {
		return secret, nil
	}
	if s.saved.Pairs == nil {
		s.saved.Pairs = map[string]string{}
	}
	if !had && len(s.saved.Pairs) >= remotePairLimit {
		return "", errors.New("too many devices")
	}
	s.saved.Pairs[pin] = secret
	if err := d.saveRemoteLocked(); err != nil {
		delete(s.saved.Pairs, pin)
		if had {
			s.saved.Pairs[pin] = old
		}
		return "", err
	}
	d.kickRemoteLocked()
	d.probePeerNow(pin, "") // a new pair should not wait for the next look
	return secret, nil
}

// forgetRemoteLocked cuts a device off and drops its secret. Caller holds
// d.mu. If the file cannot be written, the secret is still unused: only
// devices that are paired count, and pairing again replaces it.
func (d *daemon) forgetRemoteLocked(pin string) {
	s := &d.remote
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.node != nil {
		s.node.Drop(pin)
	}
	delete(s.met, pin)
	delete(s.probed, pin)
	if _, ok := s.saved.Pairs[pin]; ok {
		delete(s.saved.Pairs, pin)
		_ = d.saveRemoteLocked()
	}
}

// renewRemoteLocked starts over after a pairing. Caller holds d.mu.
func (d *daemon) renewRemoteLocked(p Peer) {
	d.forgetRemoteLocked(p.Fingerprint)
	if d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	d.background.Go(func() {
		if d.remoteConfined() {
			return
		}
		// The other person may confirm a little later, and either device may
		// leave soon. Do not wait for someone to open the window.
		for wait := 500 * time.Millisecond; wait < 20*time.Second; wait *= 2 {
			select {
			case <-d.runCtx.Done():
				return
			case <-time.After(wait):
			}
			current, ok := d.peerByFingerprint(p.Fingerprint)
			if !ok {
				return
			}
			ctx, cancel := context.WithTimeout(d.runCtx, 8*time.Second)
			seen := d.probePeer(ctx, d.localRoutes(current), p.Fingerprint, func(f func()) { go f() })
			done := seen.ready && d.meetRemote(ctx, p.Fingerprint, seen.route)
			cancel()
			if done {
				return
			}
		}
	})
}

// maybeMeetRemote agrees on the secret when a device is near, at most every
// few minutes.
func (d *daemon) maybeMeetRemote(ctx context.Context, pin, route string) {
	s := &d.remote
	s.mu.Lock()
	due := time.Now().After(s.met[pin])
	s.mu.Unlock()
	if due && route != remoteRoute(pin) && !d.remoteConfined() {
		d.meetRemote(ctx, pin, route)
	}
}

func (d *daemon) meetRemote(ctx context.Context, pin, route string) bool {
	picks := d.ownPin() < pin
	var ask remoteSecretMessage
	if picks {
		var err error
		if ask.Secret, err = d.keepRemoteSecret(pin, ""); err != nil {
			return false
		}
	}
	reply, status, err := d.askRemoteSecret(ctx, pin, route, ask)
	ok := err == nil && status == http.StatusOK
	if ok && !picks {
		if !validReceivingFingerprint(reply.Secret) {
			ok = false
		} else if _, err = d.keepRemoteSecret(pin, reply.Secret); err != nil {
			ok = false
		}
	}
	again := remoteMeetAgain
	if err != nil || status == http.StatusForbidden {
		again = 0
	} else if !ok {
		again = peekRetry // an older MeDrop
	}
	d.remote.mu.Lock()
	if d.remote.met == nil {
		d.remote.met = map[string]time.Time{}
	}
	d.remote.met[pin] = time.Now().Add(again)
	d.remote.mu.Unlock()
	return ok
}

func (d *daemon) askRemoteSecret(ctx context.Context, pin, route string, ask remoteSecretMessage) (reply remoteSecretMessage, status int, err error) {
	raw, err := json.Marshal(ask)
	if err != nil {
		return reply, 0, err
	}
	c, tr := d.clipboardPeerClient(pin)
	defer tr.CloseIdleConnections()
	dial := d.routePolicy.Dialer(2 * time.Second)
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, "tcp", route) }
	tr.MaxResponseHeaderBytes = 4 << 10
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(route, peerRemotePath), bytes.NewReader(raw))
	if err != nil {
		return reply, 0, err
	}
	res, err := c.Do(req)
	if err != nil {
		return reply, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return reply, res.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, remoteBodyLimit))
	if err != nil {
		return reply, 0, err
	}
	return reply, res.StatusCode, json.Unmarshal(body, &reply)
}

// receiveRemoteSecret answers a paired device that is near. servePeer has
// already checked who is asking.
func (d *daemon) receiveRemoteSecret(w http.ResponseWriter, r *http.Request, pin string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.RemoteAddr == remoteViaAddress || d.remoteConfined() {
		http.NotFound(w, r)
		return
	}
	var q remoteSecretMessage
	r.Body = http.MaxBytesReader(w, r.Body, remoteBodyLimit)
	if !decode(w, r, &q) {
		return
	}
	picks := d.ownPin() < pin
	secret := ""
	if !picks {
		if secret = q.Secret; !validReceivingFingerprint(secret) {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
	}
	secret, err := d.keepRemoteSecret(pin, secret)
	if errors.Is(err, errNotPaired) {
		http.Error(w, "not paired", http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, "could not save", http.StatusInternalServerError)
		return
	}
	if !picks {
		secret = ""
	}
	emit(w, remoteSecretMessage{Secret: secret})
}
