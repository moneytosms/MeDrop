package core

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	syncatomic "sync/atomic"
	"testing"
)

func TestLocalClipboardPendingPairedPeekAndDecline(t *testing.T) {
	a, b := startDaemonPair(t)
	sel := fmt.Sprintf(`{"peer":"B","target_fingerprint":%q}`, b.status.Fingerprint)
	call := func(path, body string) clipboardPendingReply {
		t.Helper()
		code, raw := callControl(a, http.MethodPost, path, []byte(body))
		var result clipboardPendingReply
		if code != 200 || json.Unmarshal(raw, &result) != nil || strings.Contains(string(raw), "fixture text") ||
			(result.State != "pending" && result.Generation != "") {
			t.Fatalf("unexpected broker status: %d", code)
		}
		return result
	}
	decline := func(g string) string {
		return call(localClipboardDeclinePendingPath, fmt.Sprintf(`{"peer":"B","target_fingerprint":%q,"generation":%q}`, b.status.Fingerprint, g)).State
	}
	offer := func(value string) {
		post(t, b, "/v1/clipboard/offer", map[string]string{"peer": "A", "text": "fixture text " + value, "format": "text"}, 200)
	}
	histCode, before := callControl(a, http.MethodGet, "/v1/clipboard/history", nil)
	if histCode != http.StatusOK {
		t.Fatal("history unavailable")
	}
	if call(localClipboardPendingPath, sel).State != "unknown" {
		t.Fatal("empty offer appeared pending")
	}
	offer("old")
	old := call(localClipboardPendingPath, sel)
	if old.State != "pending" || !validReceivingFingerprint(old.Generation) || call(localClipboardPendingPath, sel) != old {
		t.Fatal("peek did not recognize the exact live offer without consuming it")
	}
	offer("new")
	current := call(localClipboardPendingPath, sel)
	if current.State != "pending" || current.Generation == old.Generation || decline(old.Generation) != "unknown" ||
		call(localClipboardPendingPath, sel) != current {
		t.Fatal("stale token changed the replacement offer")
	}
	if decline(current.Generation) != "declined" || decline(current.Generation) != "unknown" ||
		call(localClipboardPendingPath, sel).State != "unknown" {
		t.Fatal("decline did not consume exactly one reviewed offer")
	}
	offer("permission check")
	denied := b.status
	denied.Permissions = &Permissions{Text: true}
	post(t, a, "/v1/peers", denied, 200)
	if call(localClipboardPendingPath, sel).State != "unknown" {
		t.Fatal("revealed offer after incoming permission revoked")
	}
	allowed := b.status
	allowed.Permissions = &Permissions{Clipboard: true}
	post(t, a, "/v1/peers", allowed, 200)
	if call(localClipboardPendingPath, sel).State != "pending" {
		t.Fatal("permission check consumed offer")
	}
	code, after := callControl(a, http.MethodGet, "/v1/clipboard/history", nil)
	if code != http.StatusOK || string(before) != string(after) {
		t.Fatal("discovery or decline wrote clipboard history")
	}
}

func TestLocalClipboardPendingStrictInputAndProjection(t *testing.T) {
	pin := strings.Repeat("a", 64)
	gen := strings.Repeat("b", 64)
	base := fmt.Sprintf(`"peer":"peer","target_fingerprint":%q`, pin)
	for _, row := range []struct {
		raw     string
		decline bool
		valid   bool
	}{
		{"{" + base + "}", false, true},
		{"{" + base + fmt.Sprintf(`,"generation":%q}`, gen), true, true},
		{"{" + base + "}", true, false},
		{"{" + base + `,"peer":"other"}`, false, false},
		{"{" + base + `,"text":"private"}`, false, false},
		{"{" + base + `,"generation":null}`, false, false},
		{"{" + base + fmt.Sprintf(`,"generation":%q}`, strings.ToUpper(gen)), true, false},
		{"{" + base + "}{}", false, false},
	} {
		if _, ok := decodeLocalClipboardPendingSelection(strings.NewReader(row.raw), row.decline); ok != row.valid {
			t.Fatalf("unexpected input validation: %v", row)
		}
	}
	for _, row := range []struct {
		raw     string
		decline bool
		state   string
	}{
		{fmt.Sprintf(`{"state":"pending","generation":%q}`, gen), false, "pending"},
		{fmt.Sprintf(`{"state":"pending","generation":%q,"text":"secret"}`, gen), false, "unknown"},
		{fmt.Sprintf(`{"state":"unknown","state":"pending","generation":%q}`, gen), false, "unknown"},
		{fmt.Sprintf(`{"state":"pending","generation":%q}`, gen), true, "unknown"},
		{`{"state":"declined"}`, true, "declined"},
		{`{"state":"declined"}`, false, "unknown"},
		{`{"state":"declined","generation":null}`, true, "unknown"},
		{`{"state":"declined"}{}`, true, "unknown"},
	} {
		if got := decodeLocalClipboardPendingReply([]byte(row.raw), row.decline); got.State != row.state ||
			(got.State != "pending" && got.Generation != "") {
			t.Fatalf("wrong projection for %q: %+v", row.raw, got)
		}
	}
}

func TestLocalClipboardPendingRefusesInFlightRevocation(t *testing.T) {
	for _, decline := range []bool{false, true} {
		name := "peek"
		if decline {
			name = "decline"
		}
		t.Run(name, func(t *testing.T) {
			cert, err := identity(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			peerCert, err := identity(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			pin := fingerprint(peerCert.Certificate[0])
			gen := strings.Repeat("b", 64)
			d := &daemon{cert: cert, data: db{Peers: map[string]Peer{}}}
			var sent syncatomic.Int32
			peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent.Add(1)
				if r.Method != http.MethodPost || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 ||
					fingerprint(r.TLS.PeerCertificates[0].Raw) != fingerprint(cert.Certificate[0]) {
					t.Error("peer request was not pinned clipboard POST")
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil || (decline && (r.URL.Path != peerClipboardDeclinePath || string(raw) != fmt.Sprintf(`{"generation":%q}`, gen))) ||
					(!decline && (r.URL.Path != peerClipboardPendingPath || len(raw) != 0)) {
					t.Error("broker sent unexpected clipboard request details")
				}
				d.mu.Lock()
				current := d.data.Peers["peer"]
				current.Permissions = &Permissions{Text: true}
				d.data.Peers["peer"] = current
				d.mu.Unlock()
				if decline {
					_, _ = fmt.Fprint(w, `{"state":"declined"}`)
				} else {
					_, _ = fmt.Fprintf(w, `{"state":"pending","generation":%q}`, gen)
				}
			}))
			peer.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{peerCert}, ClientAuth: tls.RequireAnyClientCert}
			peer.StartTLS()
			defer peer.Close()
			d.data.Peers["peer"] = Peer{Name: "peer", Address: peer.Listener.Addr().String(), Fingerprint: pin}
			control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { d.control(w, r, Peer{}) }))
			defer control.Close()
			path := localClipboardPendingPath
			payload := fmt.Sprintf(`{"peer":"peer","target_fingerprint":%q}`, pin)
			if decline {
				path = localClipboardDeclinePendingPath
				payload = fmt.Sprintf(`{"peer":"peer","target_fingerprint":%q,"generation":%q}`, pin, gen)
			}
			for range 2 {
				res, err := control.Client().Post(control.URL+path, "application/json", strings.NewReader(payload))
				if err != nil {
					t.Fatal(err)
				}
				raw, err := io.ReadAll(res.Body)
				res.Body.Close()
				if err != nil || res.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"state":"unknown"}` {
					t.Fatal("revocation leaked a pending token or gave unverified completion")
				}
			}
			if sent.Load() != 1 {
				t.Fatal("operation retried or request was sent despite revoked permission")
			}
		})
	}
}
