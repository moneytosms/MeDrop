package bindings

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAndroidPeerBookExactPinnedReview(t *testing.T) {
	left := Start(t.TempDir(), "127.0.0.1:0", "android")
	defer left.Stop()
	awaitStatus(t, left)
	one := Start(t.TempDir(), "127.0.0.1:0", "one")
	defer one.Stop()
	a := awaitStatus(t, one)
	two := Start(t.TempDir(), "127.0.0.1:0", "two")
	defer two.Stop()
	b := awaitStatus(t, two)
	for _, p := range []map[string]string{a, b} {
		raw, _ := json.Marshal(map[string]any{"name": p["name"], "address": p["address"], "fingerprint": p["fingerprint"]})
		if _, e := left.Call("POST", "peers", string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	if ok, e := left.SetPeerFavorite("one", strings.Repeat("a", 64), true); ok || e == nil {
		t.Fatal("wrong favorite pin accepted")
	}
	if ok, e := left.SetPeerFavorite("one", a["fingerprint"], true); !ok || e != nil {
		t.Fatal("favorite failed", e)
	}
	full, _ := json.Marshal(map[string]string{"one": a["fingerprint"], "two": b["fingerprint"]})
	if ok, e := left.SetPeerGroup("team", false, "{}", string(full)); !ok || e != nil {
		t.Fatal("create group failed", e)
	}
	raw, e := left.PeerBook()
	var book androidPeerBook
	if e != nil || json.Unmarshal([]byte(raw), &book) != nil || book.Favorites["one"] != a["fingerprint"] || len(book.Groups["team"]) != 2 {
		t.Fatal("book missing exact pins", e)
	}
	if ok, e := left.SetPeerGroup("team", false, "{}", string(full)); ok || e == nil {
		t.Fatal("stale create accepted")
	}
	next, _ := json.Marshal(map[string]string{"two": b["fingerprint"]})
	if ok, e := left.SetPeerGroup("team", true, string(full), string(next)); !ok || e != nil {
		t.Fatal("replace group failed", e)
	}
	if ok, e := left.SetPeerGroup("team", true, string(full), "{}"); ok || e == nil {
		t.Fatal("stale removal accepted")
	}
	if ok, e := left.SetPeerGroup("team", true, string(next), "{}"); !ok || e != nil {
		t.Fatal("reviewed remove failed", e)
	}
	if ok, e := left.SetPeerFavorite("one", a["fingerprint"], false); !ok || e != nil {
		t.Fatal("remove favorite failed", e)
	}
	raw, e = left.PeerBook()
	book = androidPeerBook{}
	if e != nil || json.Unmarshal([]byte(raw), &book) != nil || len(book.Groups) != 0 || len(book.Favorites) != 0 || len(book.Peers) != 2 {
		t.Fatal("book changes changed trust", e, raw)
	}
	queue, e := left.Call("GET", "queue", "")
	if e != nil || queue != "[]\n" && queue != "[]" {
		t.Fatal("book change queued transfer", e, queue)
	}
}
