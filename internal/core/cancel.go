package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

const (
	peerCancelPath      = "/peer/v1/cancel"
	sendAttemptHeader   = "X-Send-Attempt"
	cancelledAttemptTTL = 2 * time.Minute
	maxCancelledTotal   = 256
	maxCancelledPerPeer = 32
	maxCancelBodyBytes  = 512
)

type cancelKey struct {
	pin     string
	job     string
	attempt string
}

type activeSend struct {
	peer    Peer
	attempt string
}

type cancelRequest struct {
	Job     string `json:"job"`
	Attempt string `json:"attempt"`
}

func (d *daemon) pruneCancelledLocked(now time.Time) {
	for k, exp := range d.cancelledAttempts {
		if !now.Before(exp) {
			delete(d.cancelledAttempts, k)
		}
	}
}

func (d *daemon) isTransferCancelledLocked(pin, job, attempt string) bool {
	if attempt == "" || len(d.cancelledAttempts) == 0 {
		return false
	}
	key := cancelKey{pin: pin, job: job, attempt: attempt}
	exp, ok := d.cancelledAttempts[key]
	if !ok {
		return false
	}
	if !time.Now().Before(exp) {
		delete(d.cancelledAttempts, key)
		return false
	}
	return true
}

func (d *daemon) receiveCancel(w http.ResponseWriter, r *http.Request, pin string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCancelBodyBytes)
	var req cancelRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid cancel request", http.StatusBadRequest)
		return
	}
	if !validReceivingFingerprint(req.Job) || !validReceivingFingerprint(req.Attempt) {
		http.Error(w, "invalid cancel request", http.StatusBadRequest)
		return
	}
	now := time.Now()
	key := cancelKey{pin: pin, job: req.Job, attempt: req.Attempt}
	d.mu.Lock()
	if _, blocked := d.data.BlockedPeers[pin]; blocked {
		d.mu.Unlock()
		http.Error(w, "not paired", http.StatusForbidden)
		return
	}
	if _, _, ok := d.findPeerByFingerprintLocked(pin); !ok {
		d.mu.Unlock()
		http.Error(w, "not paired", http.StatusForbidden)
		return
	}
	d.pruneCancelledLocked(now)
	if d.cancelledAttempts == nil {
		d.cancelledAttempts = make(map[cancelKey]time.Time)
	}
	if _, exists := d.cancelledAttempts[key]; !exists {
		perPeer := 0
		for k := range d.cancelledAttempts {
			if k.pin == pin {
				perPeer++
			}
		}
		if len(d.cancelledAttempts) >= maxCancelledTotal || perPeer >= maxCancelledPerPeer {
			d.mu.Unlock()
			http.Error(w, "too many cancelled transfers", http.StatusTooManyRequests)
			return
		}
	}
	d.cancelledAttempts[key] = now.Add(cancelledAttemptTTL)
	d.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (d *daemon) notifyPeerCancel(target activeSend, jobID string) {
	if target.peer.Address == "" || target.peer.Fingerprint == "" || target.attempt == "" || jobID == "" {
		return
	}
	parent := d.runCtx
	if parent == nil {
		parent = context.Background()
	}
	run := func() {
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		defer cancel()
		d.sendPeerCancel(ctx, target.peer, jobID, target.attempt)
	}
	if d.runCtx != nil {
		d.background.Go(run)
		return
	}
	go run()
}

func (d *daemon) sendPeerCancel(ctx context.Context, p Peer, jobID, attempt string) {
	if ctx.Err() != nil {
		return
	}
	body, err := json.Marshal(cancelRequest{Job: jobID, Attempt: attempt})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(p.Address, peerCancelPath), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert}, InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if e := validCert(raw); e != nil {
			return e
		}
		if fingerprint(raw[0]) != p.Fingerprint {
			return errors.New("paired certificate mismatch")
		}
		return nil
	}}
	t := &http.Transport{TLSClientConfig: cfg, DialContext: d.dialRoute(p.Fingerprint, 2*time.Second), TLSHandshakeTimeout: 2 * time.Second, ResponseHeaderTimeout: 2 * time.Second, DisableKeepAlives: true}
	defer t.CloseIdleConnections()
	c := &http.Client{Transport: t, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		return
	}
	res.Body.Close()
}
