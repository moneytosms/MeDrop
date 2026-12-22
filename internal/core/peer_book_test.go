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

func TestGuardedGroupRejectsRePairAndStaleMembership(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	d := &daemon{dir: t.TempDir(), data: db{Peers: map[string]Peer{"home": {Name: "home", Fingerprint: a, Address: "127.0.0.1:8001"}, "work": {Name: "work", Fingerprint: b, Address: "127.0.0.1:8002"}}}}
	cleanupFixtureStore(t, d)
	call := func(route, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest("POST", "/v1/"+route, strings.NewReader(body)), Peer{})
		if w.Code != want {
			t.Fatalf("%s got %d want %d: %s", route, w.Code, want, w.Body)
		}
	}
	absent := `"expected_group":{"present":false,"members":{}}`
	create := `{"action":"set-group","group":"team","peers":["home","work"],"expected_members":{"home":"` + a + `","work":"` + b + `"},` + absent + `}`
	call("peer-book", create, 200)
	call("peer-book", create, 409)
	old := `"expected_group":{"present":true,"members":{"home":"` + a + `","work":"` + b + `"}}`
	// Legacy update remains supported, but an old reviewed deletion must not
	// silently remove the replacement membership.
	call("peer-book", `{"action":"set-group","group":"team","peers":["work"]}`, 200)
	call("peer-book", `{"action":"remove-group","group":"team",`+old+`}`, 409)
	if len(d.data.PeerBook.Groups["team"]) != 1 || d.data.PeerBook.Groups["team"]["work"] != b {
		t.Fatal("stale removal changed group")
	}
	call("revoke", `{"name":"home","fingerprint":"`+a+`","require_existing":true}`, 200)
	call("peers", `{"name":"home","address":"127.0.0.1:8003","fingerprint":"`+c+`","require_new":true}`, 200)
	call("peer-book", `{"action":"set-group","group":"new","peers":["home"],"expected_members":{"home":"`+a+`"},`+absent+`}`, 409)
	if _, ok := d.data.PeerBook.Groups["new"]; ok {
		t.Fatal("stale pin silently rebound")
	}
	current := `"expected_group":{"present":true,"members":{"work":"` + b + `"}}`
	call("peer-book", `{"action":"set-group","group":"team","peers":["home","work"],"expected_members":{"home":"`+c+`","work":"`+b+`"},`+current+`}`, 200)
	if d.data.PeerBook.Groups["team"]["home"] != c {
		t.Fatal("exact replacement did not apply")
	}
	call("peer-book", `{"action":"remove-group","group":"team",`+current+`}`, 409)
	call("peer-book", `{"action":"remove-group","group":"team","expected_group":{"present":true,"members":{"home":"`+c+`","work":"`+b+`"}}}`, 200)
	if _, ok := d.data.PeerBook.Groups["team"]; ok {
		t.Fatal("exact removal did not apply")
	}
	// Partial preconditions fail closed, while older omitted fields are still accepted.
	call("peer-book", `{"action":"set-group","group":"bad","peers":["work"],"expected_members":{"work":"`+b+`"}}`, 400)
	call("peer-book", `{"action":"remove-group","group":"bad","expected_group":{"present":false}}`, 400)
}
