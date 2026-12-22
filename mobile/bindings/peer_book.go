package bindings

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"deviceshare/internal/client"
)

var errPeerBook = errors.New("peer book change not confirmed; reload and review")
var androidGroupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

type peerBookNames struct {
	Favorites []string            `json:"favorites"`
	Groups    map[string][]string `json:"groups"`
}
type androidPeerBook struct {
	Peers     []client.ReviewedGroupMember `json:"peers"`
	Favorites map[string]string            `json:"favorites"`
	Groups    map[string]map[string]string `json:"groups"`
}

func (s *Session) peerBook() (androidPeerBook, error) {
	out := androidPeerBook{Favorites: map[string]string{}, Groups: map[string]map[string]string{}}
	if s == nil || s.ctx == nil || s.ctx.Err() != nil {
		return out, errPeerBook
	}
	peers, e := client.ListReviewablePeers(s.ctx, s.state)
	if e != nil {
		return out, errPeerBook
	}
	out.Peers = peers
	byName := map[string]string{}
	for _, p := range peers {
		if !validReviewedBookPeer(p.Name, p.Fingerprint) {
			return out, errPeerBook
		}
		byName[p.Name] = p.Fingerprint
	}
	raw, e := s.callResponse(s.ctx, "GET", "peer-book", "", 1<<20, 16*time.Second)
	var names peerBookNames
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e != nil || d.Decode(&names) != nil || d.Decode(new(any)) != io.EOF || names.Favorites == nil || names.Groups == nil || len(names.Favorites) > 64 || len(names.Groups) > 64 {
		return out, errPeerBook
	}
	for _, name := range names.Favorites {
		pin, ok := byName[name]
		if !ok || out.Favorites[name] != "" {
			return out, errPeerBook
		}
		out.Favorites[name] = pin
	}
	for group, members := range names.Groups {
		if !androidGroupName.MatchString(group) || len(members) == 0 || len(members) > 64 {
			return out, errPeerBook
		}
		pinned := map[string]string{}
		for _, name := range members {
			pin, ok := byName[name]
			if !ok || pinned[name] != "" {
				return out, errPeerBook
			}
			pinned[name] = pin
		}
		// Resolve exact stored pin membership. If concurrent local edit changed the
		// book between reads, reject the whole snapshot rather than silently merge.
		current, e := client.ResolveReviewedSendGroup(s.ctx, s.state, group)
		if e != nil || len(current) != len(pinned) {
			return out, errPeerBook
		}
		for _, p := range current {
			if pinned[p.Name] != p.Fingerprint {
				return out, errPeerBook
			}
		}
		out.Groups[group] = pinned
	}
	return out, nil
}
func (s *Session) PeerBook() (string, error) {
	book, e := s.peerBook()
	if e != nil {
		return "", e
	}
	raw, e := json.Marshal(book)
	return string(raw), e
}

// SetPeerFavorite changes only the local book, using the exact currently
// paired pin. It is idempotent; no trust, permissions or peer network request.
func (s *Session) SetPeerFavorite(peer, pin string, desired bool) (bool, error) {
	if !validReviewedBookPeer(peer, pin) {
		return false, errPeerBook
	}
	book, e := s.peerBook()
	if e != nil {
		return false, e
	}
	found := false
	for _, p := range book.Peers {
		if p.Name == peer && p.Fingerprint == pin {
			found = true
		}
	}
	if !found {
		return false, errPeerBook
	}
	action := "unfavorite"
	if desired {
		action = "favorite"
	}
	raw, e := client.Call(s.ctx, s.state, "POST", "peer-book", map[string]string{"peer": peer, "target_fingerprint": pin, "action": action})
	var receipt peerBookNames
	if e != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Favorites == nil || receipt.Groups == nil || slices.Contains(receipt.Favorites, peer) != desired {
		return false, errPeerBook
	}
	return true, nil
}
func decodeGroupPins(raw string) (map[string]string, error) {
	if len(raw) > 32768 {
		return nil, errPeerBook
	}
	d := json.NewDecoder(strings.NewReader(raw))
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return nil, errPeerBook
	}
	out := map[string]string{}
	for d.More() {
		key, e := d.Token()
		name, ok := key.(string)
		var pin string
		if e != nil || !ok || d.Decode(&pin) != nil || !validReviewedBookPeer(name, pin) || out[name] != "" || len(out) >= 64 {
			return nil, errPeerBook
		}
		out[name] = pin
	}
	tok, e = d.Token()
	if e != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil, errPeerBook
	}
	return out, nil
}

// SetPeerGroup commits an exact reviewed old and new membership. The shared
// core atomically verifies both old stored map and every new paired pin.
func (s *Session) SetPeerGroup(group string, present bool, oldPins, newPins string) (bool, error) {
	if !androidGroupName.MatchString(group) {
		return false, errPeerBook
	}
	old, e := decodeGroupPins(oldPins)
	if e != nil {
		return false, e
	}
	next, e := decodeGroupPins(newPins)
	if e != nil || present != (len(old) > 0) || !present && len(next) == 0 {
		return false, errPeerBook
	}
	book, e := s.peerBook()
	if e != nil {
		return false, e
	}
	current, actual := book.Groups[group]
	if actual != present || !maps.Equal(old, current) {
		return false, errPeerBook
	}
	currentPeers := map[string]string{}
	for _, p := range book.Peers {
		currentPeers[p.Name] = p.Fingerprint
	}
	for n, p := range next {
		if currentPeers[n] != p {
			return false, errPeerBook
		}
	}
	action := "set-group"
	if len(next) == 0 {
		action = "remove-group"
	}
	payload := map[string]any{"action": action, "group": group, "expected_group": map[string]any{"present": present, "members": old}}
	if len(next) > 0 {
		names := make([]string, 0, len(next))
		for n := range next {
			names = append(names, n)
		}
		slices.Sort(names)
		payload["peers"] = names
		payload["expected_members"] = next
	}
	raw, e := client.Call(s.ctx, s.state, "POST", "peer-book", payload)
	var receipt peerBookNames
	if e != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Groups == nil || receipt.Favorites == nil {
		return false, errPeerBook
	}
	names, exists := receipt.Groups[group]
	if len(next) == 0 {
		if exists {
			return false, errPeerBook
		}
		return true, nil
	}
	if !exists || len(names) != len(next) {
		return false, errPeerBook
	}
	for _, n := range names {
		if next[n] == "" {
			return false, errPeerBook
		}
	}
	return true, nil
}
