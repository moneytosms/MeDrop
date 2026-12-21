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

	"deviceshare/internal/clipboard"
)

func TestLocalClipboardAcceptStrictProjection(t *testing.T) {
	const text = "<b>literal</b>"
	meta, err := clipboard.Describe("html", text)
	if err != nil {
		t.Fatal(err)
	}
	valid, _ := json.Marshal(localClipboardAcceptReply{State: "accepted", Text: text, Metadata: meta})
	if got, ok := decodeLocalClipboardAcceptReply(valid, len(text)); !ok || got.Text != text || got.Metadata != meta {
		t.Fatal("valid literal clipboard text was lost")
	}
	for _, invalid := range [][]byte{
		[]byte(strings.Replace(string(valid), `"state":"accepted"`, `"state":"unknown","state":"accepted"`, 1)),
		[]byte(strings.Replace(string(valid), `"html"`, `"png"`, 1)),
		[]byte(strings.Replace(string(valid), `"html"`, `""`, 1)),
		[]byte(strings.Replace(string(valid), meta.Digest, strings.Repeat("a", 64), 1)),
		[]byte(strings.Replace(string(valid), `"size":14`, `"size":13`, 1)),
		[]byte(strings.TrimSuffix(string(valid), "}") + `,"file_request":"not authorized"}`),
		append(append([]byte(nil), valid...), []byte("{}")...),
	} {
		if _, ok := decodeLocalClipboardAcceptReply(invalid, len(text)); ok {
			t.Fatal("broker accepted malformed or unapproved clipboard fields")
		}
	}
	if _, ok := decodeLocalClipboardAcceptReply(valid, len(text)-1); ok {
		t.Fatal("broker exceeded configured text cap")
	}
}

func TestLocalClipboardAcceptRefusesChangedPolicyAndNeverFallsBack(t *testing.T) {
	for _, row := range []struct {
		name       string
		initialCap int
		change     string
		status     int
		want       string
	}{
		{"literal only", 512, "", http.StatusOK, "accepted"},
		{"revoked mid-flight", 512, "revoked", http.StatusOK, "unknown"},
		{"smaller cap mid-flight", 512, "cap", http.StatusOK, "unknown"},
		{"small cap initially", 2, "", http.StatusOK, "unknown"},
		{"old peer", 512, "", http.StatusNotFound, "unknown"},
		{"redirect peer", 512, "", http.StatusTemporaryRedirect, "unknown"},
	} {
		t.Run(row.name, func(t *testing.T) {
			cert, err := identity(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			peerCert, err := identity(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			pin := fingerprint(peerCert.Certificate[0])
			generation := strings.Repeat("b", 64)
			const text = "<b>literal</b>"
			meta, err := clipboard.Describe("html", text)
			if err != nil {
				t.Fatal(err)
			}
			d := &daemon{cert: cert, data: db{Peers: map[string]Peer{},
				Config: DaemonConfig{Clipboard: ClipboardSettings{MaxPayloadBytes: row.initialCap}}}}
			var sent syncatomic.Int32
			peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent.Add(1)
				raw, err := io.ReadAll(io.LimitReader(r.Body, 513))
				if err != nil || r.Method != http.MethodPost || r.URL.Path != "/peer/v1/clipboard/accept-pending" ||
					string(raw) != fmt.Sprintf(`{"generation":%q}`, generation) || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 ||
					fingerprint(r.TLS.PeerCertificates[0].Raw) != fingerprint(cert.Certificate[0]) {
					t.Error("unexpected peer request; expected exact pinned accept")
				}
				d.mu.Lock()
				switch row.change {
				case "revoked":
					p := d.data.Peers["peer"]
					p.Permissions = &Permissions{Text: true}
					d.data.Peers["peer"] = p
				case "cap":
					d.data.Config.Clipboard.MaxPayloadBytes = 2
				}
				d.mu.Unlock()
				if row.status == http.StatusTemporaryRedirect {
					w.Header().Set("Location", "/peer/v1/clipboard/pull")
				}
				w.WriteHeader(row.status)
				emit(w, localClipboardAcceptReply{State: "accepted", Text: text, Metadata: meta})
			}))
			peer.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{peerCert}, ClientAuth: tls.RequireAnyClientCert}
			peer.StartTLS()
			defer peer.Close()
			d.data.Peers["peer"] = Peer{Name: "peer", Address: peer.Listener.Addr().String(), Fingerprint: pin}
			control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { d.control(w, r, Peer{}) }))
			defer control.Close()
			payload := fmt.Sprintf(`{"peer":"peer","target_fingerprint":%q,"generation":%q}`, pin, generation)
			res, err := control.Client().Post(control.URL+localClipboardAcceptPendingPath, "application/json", strings.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || sent.Load() != 1 || res.StatusCode != http.StatusOK {
				t.Fatal("broker did not make exactly one request with a neutral result status")
			}
			if row.want == "unknown" {
				if strings.TrimSpace(string(raw)) != `{"state":"unknown"}` {
					t.Fatal("unverified response exposed clipboard data")
				}
			} else if got, ok := decodeLocalClipboardAcceptReply(raw, 512); !ok || got.Text != text {
				t.Fatal("literal accepted data did not survive a valid projection")
			}
		})
	}
}
