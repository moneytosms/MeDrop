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
	"os"
	"time"
)

const (
	peerCancelPath          = "/peer/v1/cancel"
	sendAttemptHeader       = "X-Send-Attempt"
	cancelledAttemptTTL     = 2 * time.Minute
	maxCancelledTotal       = 256
	maxCancelledPerPeer     = 32
	maxCancelBodyBytes      = 512
	maxCancelResponseBytes  = 512
	alreadyDeliveredMessage = "Already delivered"
)

type cancelKey struct {
	pin     string
	job     string
	attempt string
}

type publishedAttempt struct {
	expires  time.Time
	expected int
	seen     map[int]struct{}
	conflict bool
}

type activeSend struct {
	peer    Peer
	attempt string
}

type cancelRequest struct {
	Job     string `json:"job"`
	Attempt string `json:"attempt"`
}

type cancelResponse struct {
	Job       string `json:"job,omitempty"`
	Attempt   string `json:"attempt,omitempty"`
	Delivered bool   `json:"delivered"`
	Files     int    `json:"files,omitempty"`
}

func (d *daemon) pruneCancelledLocked(now time.Time) {
	for k, exp := range d.cancelledAttempts {
		if !now.Before(exp) {
			delete(d.cancelledAttempts, k)
		}
	}
}

func (d *daemon) prunePublishedLocked(now time.Time) {
	for k, entry := range d.publishedAttempts {
		if !now.Before(entry.expires) {
			delete(d.publishedAttempts, k)
		}
	}
}

func (d *daemon) recordPublishedAttemptLocked(pin, job, attempt string, index, totalFiles int, now time.Time) {
	if attempt == "" || !validReceivingFingerprint(job) || !validReceivingFingerprint(attempt) || index < 0 || index >= maxJobFiles {
		return
	}
	d.prunePublishedLocked(now)
	key := cancelKey{pin: pin, job: job, attempt: attempt}
	if d.publishedAttempts == nil {
		d.publishedAttempts = make(map[cancelKey]publishedAttempt)
	}
	entry, exists := d.publishedAttempts[key]
	if !exists {
		if totalFiles <= 0 || totalFiles > maxJobFiles || index >= totalFiles {
			return
		}
		perPeer := 0
		var oldestPeerKey, oldestAnyKey cancelKey
		var oldestPeerExp, oldestAnyExp time.Time
		for k, v := range d.publishedAttempts {
			if oldestAnyExp.IsZero() || v.expires.Before(oldestAnyExp) {
				oldestAnyKey, oldestAnyExp = k, v.expires
			}
			if k.pin == pin {
				perPeer++
				if oldestPeerExp.IsZero() || v.expires.Before(oldestPeerExp) {
					oldestPeerKey, oldestPeerExp = k, v.expires
				}
			}
		}
		if perPeer >= maxCancelledPerPeer {
			delete(d.publishedAttempts, oldestPeerKey)
		} else if len(d.publishedAttempts) >= maxCancelledTotal {
			delete(d.publishedAttempts, oldestAnyKey)
		}
		entry = publishedAttempt{
			expected: totalFiles,
			seen:     make(map[int]struct{}),
		}
	}
	if totalFiles <= 0 || totalFiles > maxJobFiles || index >= totalFiles || totalFiles != entry.expected {
		entry.conflict = true
		entry.seen = nil
	} else if !entry.conflict {
		entry.seen[index] = struct{}{}
	}
	entry.expires = now.Add(cancelledAttemptTTL)
	d.publishedAttempts[key] = entry
}

func (d *daemon) deliveredAttemptLocked(key cancelKey, now time.Time) (bool, int) {
	if len(d.publishedAttempts) == 0 {
		return false, 0
	}
	entry, ok := d.publishedAttempts[key]
	if !ok {
		return false, 0
	}
	if !now.Before(entry.expires) {
		delete(d.publishedAttempts, key)
		return false, 0
	}
	if entry.conflict || entry.expected <= 0 || len(entry.seen) != entry.expected {
		return false, 0
	}
	return true, entry.expected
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
	d.prunePublishedLocked(now)
	delivered, files := d.deliveredAttemptLocked(key, now)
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
			if delivered {
				emit(w, cancelResponse{Job: req.Job, Attempt: req.Attempt, Delivered: true, Files: files})
				return
			}
			http.Error(w, "too many cancelled transfers", http.StatusTooManyRequests)
			return
		}
	}
	d.cancelledAttempts[key] = now.Add(cancelledAttemptTTL)
	d.mu.Unlock()
	emit(w, cancelResponse{Job: req.Job, Attempt: req.Attempt, Delivered: delivered, Files: files})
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
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return
	}
	if files, ok := parseCancelResponse(res.Body, jobID, attempt); ok {
		d.markCancelledJobDelivered(p.Fingerprint, jobID, attempt, files)
	}
}

func parseCancelResponse(r io.Reader, jobID, attempt string) (int, bool) {
	raw, err := io.ReadAll(io.LimitReader(r, maxCancelResponseBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxCancelResponseBytes {
		return 0, false
	}
	var resp cancelResponse
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&resp); err != nil || dec.Decode(new(any)) != io.EOF {
		return 0, false
	}
	if !resp.Delivered || resp.Job != jobID || resp.Attempt != attempt || resp.Files <= 0 || resp.Files > maxJobFiles {
		return 0, false
	}
	return resp.Files, true
}

func (d *daemon) markCancelledJobDelivered(pin, jobID, attempt string, files int) {
	if pin == "" || jobID == "" || attempt == "" || files <= 0 {
		return
	}
	d.mu.Lock()
	idx := -1
	for i := range d.data.Queue {
		if d.data.Queue[i].ID == jobID {
			idx = i
			break
		}
	}
	if idx < 0 {
		d.mu.Unlock()
		return
	}
	v := &d.data.Queue[idx]
	if v.Status != "cancelled" || v.TargetFingerprint != pin || v.sendAttempt != attempt || len(v.Files) != files {
		d.mu.Unlock()
		return
	}
	prevStatus, prevError := v.Status, v.Error
	v.Status = "complete"
	v.Error = alreadyDeliveredMessage
	if err := d.save(); err != nil {
		v.Status = prevStatus
		v.Error = prevError
		d.mu.Unlock()
		return
	}
	if d.jobCancels[v.ID] == nil {
		if v.Kind != "file" && !v.Spooled && len(v.Files) > 0 {
			_ = os.Remove(v.Files[0].Path)
		}
		if v.Spooled {
			d.removeSpool(v.ID)
		}
	}
	d.signalQueueLocked()
	d.mu.Unlock()
	d.wakeHome()
}
