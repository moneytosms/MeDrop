package bindings

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSetLocalNetworksAndAutoListening(t *testing.T) {
	t.Cleanup(func() { _ = SetLocalNetworks("") })

	if err := SetLocalNetworks("not json"); err == nil {
		t.Fatal("expected invalid JSON error")
	}
	if err := SetLocalNetworks(`[{"kind":"lan","interface":"wlan0","address":"192.168.1.5","prefix":24,"extra":1}]`); err == nil {
		t.Fatal("expected unknown field error")
	}
	// Mobile data, public IP, non-Tailscale VPN, bad prefixes and IPv6 are dropped;
	// only private loopback/LAN/Tailscale candidates pass core validation.
	if err := SetLocalNetworks(`[
		{"kind":"lan","interface":"rmnet_data0","address":"10.1.2.3","prefix":24},
		{"kind":"lan","interface":"wlan0","address":"203.0.113.5","prefix":24},
		{"kind":"lan","interface":"wlan0","address":"192.168.1.5","prefix":7},
		{"kind":"lan","interface":"wlan0","address":"192.168.1.5","prefix":33},
		{"kind":"mesh","interface":"tun0","address":"10.8.0.2","prefix":24},
		{"kind":"mesh","interface":"tun0","address":"100.101.2.3","prefix":32}
	]`); err != nil {
		t.Fatalf("SetLocalNetworks: %v", err)
	}
	if err := SetLocalNetworks(`[{"kind":"mesh","interface":"test0","address":"127.0.0.1","prefix":32}]`); err != nil {
		t.Fatalf("SetLocalNetworks test loopback: %v", err)
	}

	s := Start(t.TempDir(), "auto", "phone")
	defer s.Stop()
	awaitStatus(t, s)
	if s.Ended() {
		t.Fatal("running session reported Ended() == true")
	}

	raw, err := s.HomeQuiet("")
	if err != nil {
		t.Fatalf("HomeQuiet initial: %v", err)
	}
	var first struct {
		Revision  string `json:"revision"`
		Listening struct {
			Asked     bool `json:"asked"`
			On        bool `json:"on"`
			Reachable bool `json:"reachable"`
		} `json:"listening"`
		Self struct {
			Name    string `json:"name"`
			Address string `json:"address"`
		} `json:"self"`
	}
	if err := json.Unmarshal([]byte(raw), &first); err != nil {
		t.Fatalf("decode home: %v", err)
	}
	if first.Revision == "" || first.Listening.Asked || first.Listening.On {
		t.Fatalf("unexpected initial home: %+v", first)
	}
	if first.Self.Name != "phone" {
		t.Fatalf("unexpected self name: %q", first.Self.Name)
	}

	// Long-poll returns immediately when listening flips on (quiet mode).
	ch := make(chan string, 1)
	go func() {
		next, err := s.HomeQuiet(first.Revision)
		if err == nil {
			ch <- next
		}
	}()
	time.Sleep(150 * time.Millisecond)
	if _, err := s.SetListening(true); err != nil {
		t.Fatalf("SetListening(true): %v", err)
	}
	select {
	case nextRaw := <-ch:
		var next struct {
			Revision  string `json:"revision"`
			Listening struct {
				Asked bool `json:"asked"`
				On    bool `json:"on"`
			} `json:"listening"`
		}
		if err := json.Unmarshal([]byte(nextRaw), &next); err != nil {
			t.Fatalf("decode updated home: %v", err)
		}
		if next.Revision == first.Revision || !next.Listening.Asked || !next.Listening.On {
			t.Fatalf("HomeQuiet long poll did not wake: %+v", next)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("HomeQuiet long poll did not wake after SetListening(true)")
	}
	s.Stop()
	if !s.Ended() {
		t.Fatal("stopped session reported Ended() == false")
	}
}

func TestSessionEndedAfterSelfStop(t *testing.T) {
	s := Start(t.TempDir(), "127.0.0.1:0", "self-stop")
	awaitStatus(t, s)
	if s.Ended() {
		t.Fatal("running session reported Ended() == true")
	}
	if _, err := s.call("POST", "stop", "{}"); err != nil {
		t.Fatalf("POST /v1/stop: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s.Ended() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("session did not report Ended() after engine exited")
}

func TestNearbyPairAndIncomingBindings(t *testing.T) {
	a := Start(t.TempDir(), "127.0.0.1:0", "Alice")
	defer a.Stop()
	b := Start(t.TempDir(), "127.0.0.1:0", "Bob")
	defer b.Stop()
	awaitStatus(t, a)
	sb := awaitStatus(t, b)

	cardRaw, err := b.PairNearbyCard()
	if err != nil {
		t.Fatalf("PairNearbyCard: %v", err)
	}
	var cardResp struct {
		Card string `json:"card"`
		PNG  string `json:"qr_png"`
	}
	if err := json.Unmarshal([]byte(cardRaw), &cardResp); err != nil || cardResp.Card == "" || cardResp.PNG == "" {
		t.Fatalf("unexpected card response: %s (%v)", cardRaw, err)
	}

	if _, err := a.PairNearbyStart("", "", cardResp.Card); err != nil {
		t.Fatalf("PairNearbyStart: %v", err)
	}
	if _, err := a.PairNearbyConfirm("bad", "invalid"); err == nil {
		t.Fatal("allowed invalid pairing mode")
	}

	waitCompare := func(s *Session) string {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			raw, err := s.Home("")
			if err == nil {
				var v struct {
					Pairing *struct {
						ID    string `json:"id"`
						State string `json:"state"`
						Code  string `json:"code"`
					} `json:"pairing"`
				}
				if json.Unmarshal([]byte(raw), &v) == nil && v.Pairing != nil && v.Pairing.State == "compare" {
					return v.Pairing.ID
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("timed out waiting for compare state")
		return ""
	}
	idA := waitCompare(a)
	idB := waitCompare(b)

	if _, err := a.PairNearbyConfirm(idA, "automatic"); err != nil {
		t.Fatalf("confirm A: %v", err)
	}
	if _, err := b.PairNearbyConfirm(idB, "manual"); err != nil {
		t.Fatalf("confirm B: %v", err)
	}

	deadline := time.Now().Add(8 * time.Second)
	for {
		raw, err := a.Home("")
		if err == nil {
			var v struct {
				People []struct {
					Name        string `json:"name"`
					Fingerprint string `json:"fingerprint"`
					Mine        bool   `json:"mine"`
				} `json:"people"`
			}
			if json.Unmarshal([]byte(raw), &v) == nil && len(v.People) == 1 {
				if v.People[0].Fingerprint != sb["fingerprint"] || !v.People[0].Mine {
					t.Fatalf("unexpected paired person on A: %+v", v.People[0])
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for paired device")
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Cancel done session cleanly.
	_, _ = a.PairNearbyCancel(idA)
	_, _ = b.PairNearbyCancel(idB)

	// Toggle mine -> someone else's -> mine on A.
	if err := a.SetDeviceMine("Bob", sb["fingerprint"], false); err != nil {
		t.Fatalf("SetDeviceMine(false): %v", err)
	}
	if err := a.SetDeviceMine("Bob", sb["fingerprint"], true); err != nil {
		t.Fatalf("SetDeviceMine(true): %v", err)
	}

	// Send text from B -> A, then from A -> B (B is manual, so it raises an incoming ask).
	if _, err := a.Call("POST", "send", `{"peer":"Bob","kind":"text","text":"hello bob"}`); err != nil {
		t.Fatalf("send to Bob: %v", err)
	}
	var askID string
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := b.Home("")
		if err == nil {
			var v struct {
				Incoming []struct {
					ID string `json:"id"`
				} `json:"incoming"`
			}
			if json.Unmarshal([]byte(raw), &v) == nil && len(v.Incoming) == 1 {
				askID = v.Incoming[0].ID
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	if askID == "" {
		t.Fatal("expected incoming request on Bob")
	}
	if _, err := b.AnswerIncoming(askID, true); err != nil {
		t.Fatalf("AnswerIncoming(true): %v", err)
	}

	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := b.Home("")
		if err == nil && strings.Contains(raw, "text.txt") {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("expected accepted text to arrive in Bob's received list")
}
