package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"github.com/coder/websocket"
)

// Introductions travel over public Nostr servers as short-lived events. The
// servers pass them on and do not have to be trusted: they cannot read,
// change or repeat a message without it being dropped here.
const (
	eventKind       = 25050 // short-lived, for setting up direct connections
	relayReadLimit  = 8 << 10
	relayEventLimit = 120 // per minute; real traffic is a few an hour
	relayPing       = 50 * time.Second
	relayBackoff    = 5 * time.Second
	relayBackoffMax = 10 * time.Minute
)

type relay struct {
	url   string
	busy  bool
	fails int
	next  time.Time
}

type outgoing struct{ topic, content string }

// relayConn is one open connection to an introduction server.
type relayConn struct {
	send chan outgoing
	skew time.Duration // the server's clock minus this one
}

type event struct {
	ID      string     `json:"id"`
	Pubkey  string     `json:"pubkey"`
	Created int64      `json:"created_at"`
	Kind    int        `json:"kind"`
	Tags    [][]string `json:"tags"`
	Content string     `json:"content"`
	Sig     string     `json:"sig"`
}

// newEvent signs with a key made for this one event, so events cannot be
// linked by their author. The signature only satisfies the server; the
// content carries its own proof.
func newEvent(m outgoing, at time.Time) (event, error) {
	key, err := btcec.NewPrivateKey()
	if err != nil {
		return event{}, err
	}
	e := event{Pubkey: hex.EncodeToString(schnorr.SerializePubKey(key.PubKey())), Created: at.Unix(), Kind: eventKind, Tags: [][]string{{"x", m.topic}}, Content: m.content}
	raw, err := json.Marshal([]any{0, e.Pubkey, e.Created, e.Kind, e.Tags, e.Content})
	if err != nil {
		return event{}, err
	}
	id := sha256.Sum256(raw)
	sig, err := schnorr.Sign(key, id[:])
	if err != nil {
		return event{}, err
	}
	e.ID, e.Sig = hex.EncodeToString(id[:]), hex.EncodeToString(sig.Serialize())
	return e, nil
}

func jitter(d time.Duration) time.Duration { return d*4/5 + rand.N(d*2/5+1) }

func backoff(fails int, first, limit time.Duration) time.Duration {
	return jitter(min(first<<min(max(fails-1, 0), 16), limit))
}

// takeRelay picks a free server that is due, or says when to look again.
func (n *Node) takeRelay() (*relay, time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.needRelaysLocked() {
		return nil, time.Minute
	}
	wait := time.Minute
	now := time.Now()
	for _, r := range n.relays {
		if r.busy {
			continue
		}
		if d := r.next.Sub(now); d > 0 {
			wait = min(wait, d)
			continue
		}
		r.busy = true
		return r, 0
	}
	return nil, wait
}

// relaySlot keeps one connection open while there is a reason to.
func (n *Node) relaySlot() {
	for n.ctx.Err() == nil {
		wake := n.wakeChan()
		r, wait := n.takeRelay()
		if r == nil {
			t := time.NewTimer(wait)
			select {
			case <-n.ctx.Done():
			case <-wake:
			case <-t.C:
			}
			t.Stop()
			continue
		}
		start := time.Now()
		n.mu.Lock()
		epoch := n.epoch
		n.mu.Unlock()
		err := n.runRelay(r.url)
		n.mu.Lock()
		r.busy = false
		switch {
		case errors.Is(err, errNotNeeded) || epoch != n.epoch:
			r.fails, r.next = 0, time.Time{}
		default:
			if time.Since(start) > 2*relayPing {
				r.fails = 0
			}
			r.fails++
			r.next = time.Now().Add(backoff(r.fails, relayBackoff, relayBackoffMax))
		}
		n.mu.Unlock()
	}
}

var (
	errNotNeeded = errors.New("no reason to stay connected")
	errRefused   = errors.New("server refused")
	errFlood     = errors.New("server sent too much")
)

func (n *Node) runRelay(url string) error {
	ctx, cancel := context.WithCancel(n.ctx)
	defer cancel()
	n.mu.Lock()
	n.closers[&cancel] = cancel // a network change starts over
	n.mu.Unlock()
	defer func() { n.mu.Lock(); delete(n.closers, &cancel); n.mu.Unlock() }()

	dial, stop := context.WithTimeout(ctx, 10*time.Second)
	c, res, err := websocket.Dial(dial, url, &websocket.DialOptions{HTTPClient: n.http})
	stop()
	if err != nil {
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(relayReadLimit)
	rc := &relayConn{send: make(chan outgoing, 16)}
	// Servers refuse events that look a minute old, so stamp them with the
	// server's own time. Nothing else here trusts that clock.
	if at, err := http.ParseTime(res.Header.Get("Date")); err == nil {
		rc.skew = time.Until(at)
	}
	write := func(v ...any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		w, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		return c.Write(w, websocket.MessageText, raw)
	}
	failed := make(chan error, 1)
	confirmed := make(chan struct{})
	live := confirmed
	n.wg.Go(func() { failed <- n.readRelay(ctx, c, confirmed) })

	var topics []string
	defer n.relayDown(rc)
	ping := time.NewTicker(relayPing)
	defer ping.Stop()
	silent := time.After(10 * time.Second)
	for {
		wake := n.wakeChan()
		n.mu.Lock()
		needed, now := n.needRelaysLocked(), n.topicsLocked()
		n.mu.Unlock()
		if !needed {
			_ = write("CLOSE", "i")
			return errNotNeeded
		}
		if !sameTopics(topics, now) {
			topics = now
			if err := write("REQ", "i", map[string]any{"kinds": []int{eventKind}, "#x": topics, "limit": 0}); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-failed:
			return err
		case <-wake:
		case <-silent:
			if live != nil {
				return errRefused // never confirmed the subscription
			}
		case <-live:
			live = nil
			n.relayUp(rc)
		case <-ping.C:
			p, stop := context.WithTimeout(ctx, 15*time.Second)
			err := c.Ping(p)
			stop()
			if err != nil {
				return err
			}
		case m := <-rc.send:
			e, err := newEvent(m, time.Now().Add(rc.skew))
			if err == nil {
				err = write("EVENT", e)
			}
			if err != nil {
				return err
			}
		}
	}
}

// readRelay returns when the server is of no more use. confirmed is closed
// once the server has answered the first subscription.
func (n *Node) readRelay(ctx context.Context, c *websocket.Conn, confirmed chan struct{}) error {
	window, events, answered := time.Now(), 0, false
	for {
		_, raw, err := c.Read(ctx)
		if err != nil {
			return err
		}
		if time.Since(window) > time.Minute {
			window, events = time.Now(), 0
		}
		if events++; events > relayEventLimit {
			return errFlood
		}
		var parts []json.RawMessage
		var kind string
		if json.Unmarshal(raw, &parts) != nil || len(parts) < 2 || json.Unmarshal(parts[0], &kind) != nil {
			continue
		}
		switch kind {
		case "EOSE":
			if !answered {
				answered = true
				close(confirmed)
			}
		case "CLOSED":
			return errRefused
		case "OK":
			var accepted bool
			if len(parts) > 2 && json.Unmarshal(parts[2], &accepted) == nil && !accepted {
				return errRefused
			}
		case "EVENT":
			var e event
			if len(parts) == 3 && json.Unmarshal(parts[2], &e) == nil && len(e.Tags) == 1 && len(e.Tags[0]) == 2 {
				n.receive(e.Tags[0][1], e.Content)
			}
		}
	}
}

func sameTopics(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
