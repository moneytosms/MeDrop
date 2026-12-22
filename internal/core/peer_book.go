package core

import (
	"maps"
	"net/http"
	"regexp"
	"sort"
)

const peerBookLimit = 64

var groupNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

type peerBook struct {
	Favorites map[string]string            `json:"favorites,omitempty"`
	Groups    map[string]map[string]string `json:"groups,omitempty"`
}

func (b peerBook) copy() peerBook {
	c := peerBook{Favorites: make(map[string]string), Groups: make(map[string]map[string]string)}
	maps.Copy(c.Favorites, b.Favorites)
	for name, group := range b.Groups {
		c.Groups[name] = maps.Clone(group)
	}
	return c
}

func (b peerBook) withoutPeer(peer string) peerBook {
	c := b.copy()
	delete(c.Favorites, peer)
	for name, group := range c.Groups {
		delete(group, peer)
		if len(group) == 0 {
			delete(c.Groups, name)
		}
	}
	return c
}

type pinnedGroupMember struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
}

// Optional guarded group action fields preserve the legacy name-only API but
// allow reviewed clients to atomically reject stale identities/membership.
type expectedPeerGroup struct {
	Present *bool             `json:"present"`
	Members map[string]string `json:"members"`
}

type peerBookView struct {
	Favorites []string            `json:"favorites"`
	Groups    map[string][]string `json:"groups"`
}

func (b peerBook) view(peers map[string]Peer) peerBookView {
	live := func(group map[string]string) []string {
		names := []string{}
		for name, pin := range group {
			if p, ok := peers[name]; ok && p.Fingerprint == pin {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		return names
	}
	v := peerBookView{Favorites: live(b.Favorites), Groups: map[string][]string{}}
	for name, group := range b.Groups {
		if names := live(group); len(names) != 0 {
			v.Groups[name] = names
		}
	}
	return v
}

func (d *daemon) controlPeerBook(w http.ResponseWriter, r *http.Request) {
	var q struct {
		TargetFingerprint string             `json:"target_fingerprint,omitempty"`
		Action            string             `json:"action"`
		Peer              string             `json:"peer"`
		Group             string             `json:"group"`
		Peers             []string           `json:"peers"`
		ExpectedMembers   map[string]string  `json:"expected_members,omitempty"`
		ExpectedGroup     *expectedPeerGroup `json:"expected_group,omitempty"`
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !decode(w, r, &q) {
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.Method == http.MethodGet {
		if r.URL.Query().Has("resolve") {
			name := r.URL.Query().Get("resolve")
			group := d.data.PeerBook.Groups[name]
			if !groupNamePattern.MatchString(name) || len(group) == 0 {
				http.Error(w, "unknown or empty group", 404)
				return
			}
			members := []pinnedGroupMember{}
			for peer, pin := range group {
				if p, ok := d.data.Peers[peer]; ok && p.Fingerprint == pin {
					members = append(members, pinnedGroupMember{peer, pin})
				}
			}
			sort.Slice(members, func(i, j int) bool { return members[i].Name < members[j].Name })
			emit(w, members)
			return
		}
		emit(w, d.data.PeerBook.view(d.data.Peers))
		return
	}
	if q.TargetFingerprint != "" {
		if q.Action != "favorite" && q.Action != "unfavorite" {
			http.Error(w, "target fingerprint only applies to favorites", 400)
			return
		}
		if peer, ok := d.data.Peers[q.Peer]; !ok || peer.Fingerprint != q.TargetFingerprint {
			http.Error(w, "peer changed; reload before editing favorites", 409)
			return
		}
	}
	if q.ExpectedMembers != nil || q.ExpectedGroup != nil {
		valid := q.ExpectedGroup != nil && q.ExpectedGroup.Present != nil && groupNamePattern.MatchString(q.Group)
		if q.Action == "set-group" {
			valid = valid && q.ExpectedMembers != nil && len(q.ExpectedMembers) == len(q.Peers) && len(q.Peers) > 0 && len(q.Peers) <= peerBookLimit
		} else if q.Action == "remove-group" {
			valid = valid && q.ExpectedMembers == nil && q.ExpectedGroup != nil && q.ExpectedGroup.Present != nil && *q.ExpectedGroup.Present
		} else {
			valid = false
		}
		if !valid || len(q.ExpectedGroup.Members) > peerBookLimit || (!*q.ExpectedGroup.Present && len(q.ExpectedGroup.Members) != 0) || (*q.ExpectedGroup.Present && len(q.ExpectedGroup.Members) == 0) {
			http.Error(w, "invalid reviewed group precondition", 400)
			return
		}
		existing, present := d.data.PeerBook.Groups[q.Group]
		if present != *q.ExpectedGroup.Present || !maps.Equal(existing, q.ExpectedGroup.Members) {
			http.Error(w, "group changed; reload before editing", 409)
			return
		}
		if q.Action == "set-group" {
			for _, name := range q.Peers {
				pin, ok := q.ExpectedMembers[name]
				if !ok || pin == "" {
					http.Error(w, "missing reviewed group member identity", 400)
					return
				}
				peer, ok := d.data.Peers[name]
				if !ok || peer.Fingerprint != pin {
					http.Error(w, "group member identity changed; reload before editing", 409)
					return
				}
			}
		}
	}
	next := d.data.PeerBook.copy()
	switch q.Action {
	case "favorite":
		peer, ok := d.data.Peers[q.Peer]
		if !ok {
			http.Error(w, "unknown paired peer", 400)
			return
		}
		if _, exists := next.Favorites[q.Peer]; !exists && len(next.Favorites) >= peerBookLimit {
			http.Error(w, "too many favorites", 400)
			return
		}
		next.Favorites[q.Peer] = peer.Fingerprint
	case "unfavorite":
		delete(next.Favorites, q.Peer)
	case "set-group":
		if !groupNamePattern.MatchString(q.Group) || len(q.Peers) == 0 || len(q.Peers) > peerBookLimit {
			http.Error(w, "invalid group name or member count", 400)
			return
		}
		if _, exists := next.Groups[q.Group]; !exists && len(next.Groups) >= peerBookLimit {
			http.Error(w, "too many groups", 400)
			return
		}
		members := make(map[string]string, len(q.Peers))
		for _, name := range q.Peers {
			peer, ok := d.data.Peers[name]
			if !ok {
				http.Error(w, "unknown paired peer", 400)
				return
			}
			if _, exists := members[name]; exists {
				http.Error(w, "duplicate group member", 400)
				return
			}
			members[name] = peer.Fingerprint
		}
		next.Groups[q.Group] = members
	case "remove-group":
		if !groupNamePattern.MatchString(q.Group) {
			http.Error(w, "invalid group name", 400)
			return
		}
		delete(next.Groups, q.Group)
	default:
		http.Error(w, "unknown peer-book action", 400)
		return
	}
	old := d.data.PeerBook
	d.data.PeerBook = next
	if err := d.save(); err != nil {
		d.data.PeerBook = old
		http.Error(w, "could not save peer book", 500)
		return
	}
	emit(w, next.view(d.data.Peers))
}
