package core

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"deviceshare/internal/paircard"
)

const (
	remotePairClaimPath = "/peer/v1/pair/claim"
	remotePairBodyLimit = 6*paircard.MaxCard + 128
	remotePairTimeout   = 5 * time.Second
)

var errRemotePairing = errors.New("remote pairing claim failed")

type remotePairClaimRequest struct {
	Code string `json:"code"`
	Card string `json:"card"`
}
type remotePairClaimResponse struct {
	Card string `json:"card"`
}

// remotePairLease proves possession of an offer and a device certificate.
// A pending identity is not approval or trust. No listener is started here.
type remotePairLease struct {
	mu         sync.Mutex
	code       string
	failures   int
	deadline   time.Time
	host       string
	issuer     paircard.Card
	issuerWire string
	pending    paircard.Card
}

func newRemotePairLease(cert tls.Certificate, wire string, now time.Time) (*remotePairLease, error) {
	offer, err := paircard.ParseRemoteOffer(wire)
	if err != nil || !now.Before(offer.ExpiresAt) || offer.ExpiresAt.Sub(now) > 5*time.Minute ||
		validCert(cert.Certificate) != nil || fingerprint(cert.Certificate[0]) != offer.Identity.Fingerprint {
		return nil, errRemotePairing
	}
	issuerWire, err := paircard.Encode(offer.Identity)
	if err != nil {
		return nil, errRemotePairing
	}
	return &remotePairLease{code: offer.Code, deadline: offer.ExpiresAt, host: offer.ClaimAddress, issuer: offer.Identity, issuerWire: issuerWire}, nil
}

func (l *remotePairLease) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.code = ""
	l.pending = paircard.Card{}
}
func (l *remotePairLease) pendingIdentity(now time.Time) (paircard.Card, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.deadline) {
		l.code = ""
		l.pending = paircard.Card{}
	}
	return l.pending, l.pending.Fingerprint != ""
}
func (l *remotePairLease) claim(now time.Time, req remotePairClaimRequest, peer paircard.Card) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.deadline) {
		l.code = ""
		l.pending = paircard.Card{}
	}
	if l.code == "" {
		return http.StatusNotFound
	}
	if subtle.ConstantTimeCompare([]byte(req.Code), []byte(l.code)) != 1 {
		l.failures++
		if l.failures >= pairingMaxFailures {
			l.code = ""
			return http.StatusTooManyRequests
		}
		return http.StatusNotFound
	}
	l.code = ""
	l.pending = peer
	return http.StatusOK
}

// Keep this separate from both existing daemon listeners. The eventual
// caller must constrain the explicitly selected private bind and lifetime.
func (l *remotePairLease) server(cert tls.Certificate) *http.Server {
	proto := new(http.Protocols)
	proto.SetHTTP1(true)
	s := &http.Server{
		Handler: l, Protocols: proto, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: remotePairTimeout,
		WriteTimeout: remotePairTimeout, IdleTimeout: 2 * time.Second, MaxHeaderBytes: 4096, ErrorLog: log.New(io.Discard, "", 0),
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
			ClientAuth: tls.RequireAnyClientCert, SessionTicketsDisabled: true,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error { return validCert(raw) },
		},
	}
	s.SetKeepAlivesEnabled(false)
	return s
}

func (l *remotePairLease) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.URL.Path != remotePairClaimPath || r.URL.RawPath != "" ||
		r.URL.RawQuery != "" || r.URL.ForceQuery || r.Host != l.host || r.Header.Get("Origin") != "" ||
		r.Header.Get("Content-Type") != "application/json" || r.TLS == nil || r.TLS.Version != tls.VersionTLS13 ||
		len(r.TLS.PeerCertificates) != 1 {
		http.Error(w, "Pairing claim unavailable.", http.StatusNotFound)
		return
	}
	var req remotePairClaimRequest
	if err := decodeRemotePairJSON(http.MaxBytesReader(w, r.Body, remotePairBodyLimit), &req); err != nil {
		http.Error(w, "Invalid pairing request.", http.StatusBadRequest)
		return
	}
	peer, err := paircard.Parse(req.Card)
	if err != nil || peer.Fingerprint == l.issuer.Fingerprint || peer.Fingerprint != fingerprint(r.TLS.PeerCertificates[0].Raw) {
		http.Error(w, "Invalid pairing request.", http.StatusBadRequest)
		return
	}
	if status := l.claim(time.Now(), req, peer); status != http.StatusOK {
		http.Error(w, "Pairing claim unavailable.", status)
		return
	}
	emit(w, remotePairClaimResponse{Card: l.issuerWire})
}

func decodeRemotePairJSON(src io.Reader, dst any) error {
	data, err := io.ReadAll(io.LimitReader(src, remotePairBodyLimit+1))
	if err != nil || len(data) > remotePairBodyLimit {
		return errRemotePairing
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		return errRemotePairing
	}
	return nil
}

func redeemRemotePair(ctx context.Context, cert tls.Certificate, wire string, self paircard.Card) (paircard.Card, error) {
	return redeemRemotePairVia(ctx, cert, wire, self, (&net.Dialer{Timeout: remotePairTimeout}).DialContext)
}

func redeemRemotePairVia(ctx context.Context, cert tls.Certificate, wire string, self paircard.Card,
	dial func(context.Context, string, string) (net.Conn, error)) (paircard.Card, error) {
	offer, err := paircard.ParseRemoteOffer(wire)
	if err != nil || !time.Now().Before(offer.ExpiresAt) || validCert(cert.Certificate) != nil ||
		fingerprint(cert.Certificate[0]) != self.Fingerprint || offer.Identity.Fingerprint == self.Fingerprint {
		return paircard.Card{}, errRemotePairing
	}
	card, err := paircard.Encode(self)
	if err != nil {
		return paircard.Card{}, errRemotePairing
	}
	body, err := json.Marshal(remotePairClaimRequest{Code: offer.Code, Card: card})
	if err != nil {
		return paircard.Card{}, errRemotePairing
	}
	address := (&url.URL{Scheme: "https", Host: offer.ClaimAddress, Path: remotePairClaimPath}).String()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return paircard.Card{}, errRemotePairing
	}
	req.Header.Set("Content-Type", "application/json")
	proto := new(http.Protocols)
	proto.SetHTTP1(true)
	tr := &http.Transport{Protocols: proto, DisableKeepAlives: true, DisableCompression: true,
		TLSHandshakeTimeout: remotePairTimeout, ResponseHeaderTimeout: remotePairTimeout, MaxResponseHeaderBytes: 4096,
		DialContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			if target != offer.ClaimAddress {
				return nil, errRemotePairing
			}
			return dial(ctx, network, target)
		},
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
			// This is an existing self-signed daemon identity. Full-pin and validity
			// checks are mandatory in the handshake, before the claim is sent.
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				if validCert(raw) != nil || fingerprint(raw[0]) != offer.Identity.Fingerprint {
					return errRemotePairing
				}
				return nil
			},
		},
	}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, Timeout: remotePairTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		return paircard.Card{}, errRemotePairing
	}
	defer resp.Body.Close()
	var reply remotePairClaimResponse
	if resp.StatusCode != http.StatusOK || decodeRemotePairJSON(resp.Body, &reply) != nil {
		return paircard.Card{}, errRemotePairing
	}
	returned, err := paircard.Parse(reply.Card)
	if err != nil || returned != offer.Identity {
		return paircard.Card{}, errRemotePairing
	}
	return returned, nil
}
