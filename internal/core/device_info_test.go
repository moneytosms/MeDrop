package core

import (
	"bytes"
	"crypto/tls"
	"deviceshare/internal/peerinfo"
	"deviceshare/internal/routepolicy"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

func TestDeviceInfoPairedReadOnlyAndExactPin(t *testing.T) {
	a, b := startDaemonPair(t)
	q := map[string]string{"peer": "B", "target_fingerprint": b.status.Fingerprint}
	// Put a wrong-certificate endpoint before the actual peer; never reach
	// its HTTP handler, even though the endpoint belongs to the reviewed alias.
	fakeCert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var requests syncatomic.Int32
	fake := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); emit(w, peerinfo.Local()) }))
	fake.TLS = &tls.Config{Certificates: []tls.Certificate{fakeCert}, MinVersion: tls.VersionTLS13}
	fake.StartTLS()
	defer fake.Close()
	p := b.status
	p.Address = strings.TrimPrefix(fake.URL, "https://")
	p.Endpoints = []string{"8.8.8.8:443", "example.com:443", b.status.Address}
	post(t, a, "/v1/peers", p, 200)
	post(t, a, localDeviceInfoPath, map[string]string{"peer": "B", "target_fingerprint": strings.Repeat("f", 64)}, 409)
	if code, _ := callControl(a, "GET", localDeviceInfoPath, nil); code != 405 {
		t.Fatal("GET unexpectedly triggers probe")
	}
	if code, _ := callControl(a, "POST", localDeviceInfoPath, []byte(`{"peer":"B","peer":"B","target_fingerprint":"`+b.status.Fingerprint+`"}`)); code != 400 {
		t.Fatal("duplicate selection accepted")
	}
	unauth := *a
	unauth.token = "invalid"
	raw, _ := json.Marshal(q)
	if code, _ := callControl(&unauth, "POST", localDeviceInfoPath, raw); code != 403 {
		t.Fatal("unauthenticated diagnostics")
	}
	var obs peerinfo.Observation
	if err = json.Unmarshal(post(t, a, localDeviceInfoPath, q, 200), &obs); err != nil || obs.Peer != "B" || obs.Fingerprint != b.status.Fingerprint || obs.ObservedAt.IsZero() || !obs.SelfReported || !reflect.DeepEqual(obs.Info, peerinfo.Local()) || requests.Load() != 0 {
		t.Fatalf("invalid observation %+v", obs)
	}
	var rows []Peer
	code, peersRaw := callControl(a, http.MethodGet, "/v1/peers", nil)
	if code != http.StatusOK || json.Unmarshal(peersRaw, &rows) != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], p) {
		t.Fatal("observation mutated trust or routes")
	}
	for _, d := range []*testDaemon{a, b} {
		for _, path := range []string{"/v1/inbox", "/v1/queue", localReachabilityPath} {
			code, raw := callControl(d, "GET", path, nil)
			if code != 200 || string(bytes.TrimSpace(raw)) != "[]" {
				t.Fatal("device info stored or transferred data")
			}
		}
	}
	post(t, b, "/v1/revoke", a.status, 200)
	post(t, a, localDeviceInfoPath, q, 502)
}

func TestDeviceInfoStaleMalformedAndPolicyBound(t *testing.T) {
	a, b := startDaemonPair(t)
	cert, err := identity(b.dir)
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}, 1), make(chan struct{})
	var mode syncatomic.Int32
	var requests syncatomic.Int32
	fake := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != peerDeviceInfoPath || r.Method != http.MethodGet || r.TLS == nil || fingerprint(r.TLS.PeerCertificates[0].Raw) != a.status.Fingerprint {
			t.Error("unexpected peer request")
			http.NotFound(w, r)
			return
		}
		switch mode.Load() {
		case 0:
			_, _ = w.Write([]byte(`{"protocol":"v1","os":"linux","device_type":"generic","capabilities":["device-info-v1"],"private":"not allowed"}`))
		case 1:
			_, _ = w.Write([]byte(strings.Repeat("x", peerinfo.MaxAdvertisementBytes+1)))
		case 2:
			http.Redirect(w, r, "https://127.0.0.1:1/other", http.StatusTemporaryRedirect)
		case 3:
			started <- struct{}{}
			<-release
			emit(w, peerinfo.Local())
		default:
			emit(w, peerinfo.Local())
		}
	}))
	fake.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert}
	fake.StartTLS()
	defer fake.Close()
	defer close(release)
	p := b.status
	p.Address = strings.TrimPrefix(fake.URL, "https://")
	post(t, a, "/v1/peers", p, 200)
	q := map[string]string{"peer": "B", "target_fingerprint": b.status.Fingerprint}
	for _, m := range []int32{0, 1, 2} {
		mode.Store(m)
		post(t, a, localDeviceInfoPath, q, 502)
	}
	if requests.Load() != 3 {
		t.Fatal("redirect or repeated request")
	}
	// Explicit CIDR block of the exact host cannot be bypassed by this probe.
	policy, err := routepolicy.Parse("", "127.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{routePolicy: policy, cert: cert}
	if _, ok := d.deviceInfoEndpoint(t.Context(), p.Address, p.Fingerprint); ok || requests.Load() != 3 {
		t.Fatal("blocked policy was bypassed")
	}
	// Public and hostname configured addresses are never dialed.
	for _, ep := range []string{"8.8.8.8:443", "example.com:443"} {
		if _, ok := d.deviceInfoEndpoint(t.Context(), ep, p.Fingerprint); ok {
			t.Fatal("unpermitted endpoint")
		}
	}
	mode.Store(3)
	payload, _ := json.Marshal(q)
	result := make(chan int, 1)
	go func() { code, _ := callControl(a, "POST", localDeviceInfoPath, payload); result <- code }()
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("probe did not start")
	}
	// Both reachability and device-info use the same diagnostic mutex.
	post(t, a, localDeviceInfoPath, q, 429)
	post(t, a, localReachabilityPath, q, 429)
	// Exact identity still present but route changed while response in flight.
	post(t, a, "/v1/peers", b.status, 200)
	mode.Store(4)
	release <- struct{}{}
	select {
	case code := <-result:
		if code != 409 {
			t.Fatalf("stale device info result %d", code)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("probe did not stop")
	}
	post(t, a, localDeviceInfoPath, q, 200)
}
