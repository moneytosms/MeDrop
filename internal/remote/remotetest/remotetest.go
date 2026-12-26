// Package remotetest plays the public servers in tests, on this machine only.
package remotetest

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/pion/stun/v4"
	"github.com/pion/transport/v5"
)

// Relay passes events to whoever subscribed to their topic.
type Relay struct {
	URL  string
	HTTP *http.Client // trusts this server

	mu     sync.Mutex
	subs   map[*websocket.Conn][]string
	seen   []string // every frame a device sent
	events []json.RawMessage
	change func(content string) []string // nil passes events on unchanged
	refuse bool
	count  int
}

func NewRelay(t testing.TB) *Relay {
	t.Helper()
	r := &Relay{subs: map[*websocket.Conn][]string{}}
	s := httptest.NewTLSServer(http.HandlerFunc(r.serve))
	t.Cleanup(func() {
		r.Kick()
		s.CloseClientConnections()
		s.Close()
	})
	r.URL, r.HTTP = "wss"+strings.TrimPrefix(s.URL, "https"), s.Client()
	return r
}

func (r *Relay) serve(w http.ResponseWriter, q *http.Request) {
	r.mu.Lock()
	r.count++
	refuse := r.refuse
	r.mu.Unlock()
	if refuse {
		http.Error(w, "closed", http.StatusServiceUnavailable)
		return
	}
	c, err := websocket.Accept(w, q, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	defer func() { r.mu.Lock(); delete(r.subs, c); r.mu.Unlock() }()
	ctx := context.Background()
	say := func(c *websocket.Conn, v ...any) {
		raw, _ := json.Marshal(v)
		_ = c.Write(ctx, websocket.MessageText, raw)
	}
	for {
		_, raw, err := c.Read(ctx)
		if err != nil {
			return
		}
		r.mu.Lock()
		r.seen = append(r.seen, string(raw))
		r.mu.Unlock()
		var parts []json.RawMessage
		var kind string
		if json.Unmarshal(raw, &parts) != nil || len(parts) < 2 || json.Unmarshal(parts[0], &kind) != nil {
			return
		}
		switch kind {
		case "REQ":
			var f struct {
				Topics []string `json:"#x"`
			}
			_ = json.Unmarshal(parts[2], &f)
			r.mu.Lock()
			r.subs[c] = f.Topics
			r.mu.Unlock()
			say(c, "EOSE", "i")
		case "EVENT":
			say(c, "OK", "", true, "")
			r.mu.Lock()
			r.events = append(r.events, parts[1])
			r.mu.Unlock()
			r.Pass(parts[1])
		}
	}
}

// Pass delivers an event to its subscribers, after any change.
func (r *Relay) Pass(raw json.RawMessage) {
	var e map[string]any
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	topic := e["tags"].([]any)[0].([]any)[1].(string)
	r.mu.Lock()
	contents := []string{e["content"].(string)}
	if r.change != nil {
		contents = r.change(contents[0])
	}
	var to []*websocket.Conn
	for c, topics := range r.subs {
		for _, t := range topics {
			if t == topic {
				to = append(to, c)
			}
		}
	}
	r.mu.Unlock()
	for _, content := range contents {
		e["content"] = content
		out, _ := json.Marshal([]any{"EVENT", "i", e})
		for _, c := range to {
			_ = c.Write(context.Background(), websocket.MessageText, out)
		}
	}
}

// Change makes the server misbehave: it returns what to deliver instead.
func (r *Relay) Change(f func(content string) []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.change = f
}

// Refuse turns new connections away.
func (r *Relay) Refuse(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refuse = on
}

// Kick drops every connection.
func (r *Relay) Kick() {
	r.mu.Lock()
	var all []*websocket.Conn
	for c := range r.subs {
		all = append(all, c)
	}
	r.mu.Unlock()
	for _, c := range all {
		_ = c.CloseNow()
	}
}

// Seen returns every frame devices sent.
func (r *Relay) Seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.seen...)
}

func (r *Relay) Events() []json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]json.RawMessage(nil), r.events...)
}

// Contacts counts connection attempts, Subscribers those that are listening.
func (r *Relay) Contacts() int { r.mu.Lock(); defer r.mu.Unlock(); return r.count }
func (r *Relay) Subscribers() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.subs)
}

// NewSTUN answers "which address do you see". A dead one never answers.
func NewSTUN(t testing.TB, dead bool) string {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			q := &stun.Message{Raw: append([]byte(nil), buf[:n]...)}
			if dead || q.Decode() != nil {
				continue
			}
			if a, err := stun.Build(q, stun.BindingSuccess, &stun.XORMappedAddress{IP: from.IP, Port: from.Port}); err == nil {
				_, _ = c.WriteToUDP(a.Raw, from)
			}
		}
	}()
	return c.LocalAddr().String()
}

// Cable is a device's network. Cutting it loses every packet.
type Cable struct{ Cut atomic.Bool }

type cableConn struct {
	transport.UDPConn
	cable *Cable
}

func (c *Cable) Wrap(u transport.UDPConn) transport.UDPConn { return &cableConn{u, c} }

func (c *cableConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, a, err := c.UDPConn.ReadFrom(b)
		if err != nil || !c.cable.Cut.Load() {
			return n, a, err
		}
	}
}

func (c *cableConn) WriteTo(b []byte, a net.Addr) (int, error) {
	if c.cable.Cut.Load() {
		return len(b), nil
	}
	return c.UDPConn.WriteTo(b, a)
}
