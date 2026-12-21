package core

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPeerBookFiltersStalePins(t *testing.T) {
	b := peerBook{
		Favorites: map[string]string{"active": "a", "replacement": "b"},
		Groups:    map[string]map[string]string{"home": {"active": "a", "replacement": "b"}},
	}
	peers := map[string]Peer{"active": {Fingerprint: "a"}, "replacement": {Fingerprint: "c"}}
	v := b.view(peers)
	if len(v.Favorites) != 1 || v.Favorites[0] != "active" || len(v.Groups["home"]) != 1 || v.Groups["home"][0] != "active" {
		t.Fatalf("stale peer was retained: %+v", v)
	}
}

func TestPeerEditPreconditions(t *testing.T) {
	pin, stale := strings.Repeat("a", 64), strings.Repeat("b", 64)
	d := &daemon{dir: t.TempDir(), data: db{Peers: map[string]Peer{"peer": {
		Name: "peer", Address: "127.0.0.1:9000", Fingerprint: pin, Endpoints: []string{"127.0.0.1:9001"},
	}}}}
	cleanupFixtureStore(t, d)
	call := func(route, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest("POST", "/v1/"+route, strings.NewReader(body)), Peer{})
		if w.Code != want {
			t.Fatalf("%s: %d, want %d (%s)", route, w.Code, want, w.Body)
		}
	}
	call("peers", `{"name":"peer","require_existing":true,"fingerprint":"`+stale+`"}`, 409)
	call("revoke", `{"name":"peer","fingerprint":"`+stale+`"}`, 409)
	call("peers", `{"name":"peer","require_new":true,"fingerprint":"`+pin+`","address":"127.0.0.1:9003"}`, 409)
	call("peers", `{"name":"peer","require_existing":true,"fingerprint":"`+pin+`","permissions":{"files":true}}`, 200)
	p := d.data.Peers["peer"]
	if p.Address != "127.0.0.1:9000" || len(p.Endpoints) != 1 || p.Endpoints[0] != "127.0.0.1:9001" || !p.Permissions.Files {
		t.Fatalf("permission mutation changed routing: %+v", p)
	}
}

func TestFavoritePinGuardsStaleActions(t *testing.T) {
	pin, stale := strings.Repeat("a", 64), strings.Repeat("b", 64)
	d := &daemon{dir: t.TempDir(), data: db{Peers: map[string]Peer{"home": {Name: "home", Fingerprint: pin}}}}
	cleanupFixtureStore(t, d)
	post := func(action, target string, expected int) {
		t.Helper()
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest("POST", "/v1/peer-book",
			strings.NewReader(`{"peer":"home","action":"`+action+`","target_fingerprint":"`+target+`"}`)), Peer{})
		if w.Code != expected {
			t.Fatalf("%s: got %d, wanted %d (%s)", action, w.Code, expected, w.Body)
		}
	}
	post("favorite", stale, 409)
	post("favorite", pin, 200)
	post("unfavorite", stale, 409)
	if d.data.PeerBook.Favorites["home"] != pin {
		t.Fatal("stale action changed saved favorite")
	}
	post("unfavorite", pin, 200)
	if len(d.data.PeerBook.Favorites) != 0 {
		t.Fatal("exact pinned removal did not apply")
	}
}
