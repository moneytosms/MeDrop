package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/remote/remotetest"
)

func testCert(t testing.TB) tls.Certificate {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	c := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

type device struct {
	*Node
	cable  *remotetest.Cable
	links  atomic.Int32
	hellos atomic.Int32
}

type world struct {
	relays []*remotetest.Relay
	stun   []string
}

func newWorld(t testing.TB, relays int) *world {
	w := &world{stun: []string{remotetest.NewSTUN(t, false)}}
	for range relays {
		w.relays = append(w.relays, remotetest.NewRelay(t))
	}
	return w
}

func (w *world) join(t testing.TB, cert tls.Certificate, tune func(*Options)) *device {
	t.Helper()
	d := &device{cable: &remotetest.Cable{}}
	o := Options{Cert: cert, Hosts: func() []netip.Prefix { return nil }, STUN: w.stun,
		OnLink: func(_ string, up bool) {
			if up {
				d.links.Add(1)
			} else {
				d.links.Add(-1)
			}
		},
		OnHello: func(string) { d.hellos.Add(1) },
		Test:    TestOptions{Loopback: true, WrapUDP: d.cable.Wrap}}
	for _, r := range w.relays {
		o.Relays = append(o.Relays, r.URL)
		o.Test.HTTP = r.HTTP // httptest uses one certificate for all
	}
	if tune != nil {
		tune(&o)
	}
	d.Node = Start(o)
	t.Cleanup(func() { d.Close() })
	d.SetAccept(true)
	return d
}

// pairUp returns two devices that share a secret, the one that leads first.
func pairUp(t testing.TB, w *world, tuneA, tuneB func(*Options)) (a, b *device) {
	t.Helper()
	ca, cb := testCert(t), testCert(t)
	if fingerprint(ca.Certificate[0]) > fingerprint(cb.Certificate[0]) {
		ca, cb = cb, ca
	}
	a, b = w.join(t, ca, tuneA), w.join(t, cb, tuneB)
	s := newSecret()
	a.SetPairs(map[string]Secret{b.own: s})
	b.SetPairs(map[string]Secret{a.own: s})
	go echo(a.Node)
	go echo(b.Node)
	return a, b
}

func newSecret() (s Secret) { _, _ = rand.Read(s[:]); return s }

func echo(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
	}
}

func say(d *device, to string, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	c, err := d.Dial(ctx, to)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(wait))
	if _, err := c.Write([]byte("ping")); err != nil {
		return err
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(c, got); err != nil {
		return err
	}
	if string(got) != "ping" {
		return fmt.Errorf("got %q", got)
	}
	return nil
}

func eventually(t testing.TB, what string, wait time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestConnectsInBothDirections(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 5)
	a, b := pairUp(t, w, nil, nil)
	if err := say(b, a.own, 15*time.Second); err != nil { // the one that does not lead asks
		t.Fatal(err)
	}
	if err := say(a, b.own, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if a.State() != "ready" || !a.Up(b.own) {
		t.Fatalf("state %s", a.State())
	}
	eventually(t, "both to notice", 2*time.Second, func() bool { return a.links.Load() == 1 && b.links.Load() == 1 })
	// The servers saw text of one length, and nothing about either device.
	events := 0
	for _, r := range w.relays {
		for _, raw := range r.Events() {
			events++
			var e event
			if json.Unmarshal(raw, &e) != nil || len(e.Content) != base64.StdEncoding.EncodedLen(wireSize) || len(e.Tags) != 1 || len(e.Tags[0][1]) != 64 {
				t.Fatalf("unexpected event %s", raw)
			}
		}
		for _, frame := range r.Seen() {
			if strings.Contains(frame, a.own) || strings.Contains(frame, b.own) || strings.Contains(frame, "127.0.0.1") {
				t.Fatalf("a server was told %s", frame)
			}
		}
	}
	if events == 0 {
		t.Fatal("no introduction was needed")
	}
}

func TestBothAskAtOnce(t *testing.T) {
	t.Parallel()
	a, b := pairUp(t, newWorld(t, 3), nil, nil)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() { errs[0] = say(a, b.own, 20*time.Second) })
	wg.Go(func() { errs[1] = say(b, a.own, 20*time.Second) })
	wg.Wait()
	if errors.Join(errs...) != nil {
		t.Fatal(errs)
	}
}

func TestWrongCertificateIsRefused(t *testing.T) {
	t.Parallel()
	// Someone who somehow learned the pair secret still is not the device.
	w := newWorld(t, 1)
	victim, thief := w.join(t, testCert(t), nil), w.join(t, testCert(t), nil)
	real := fingerprint(testCert(t).Certificate[0])
	s := newSecret()
	victim.SetPairs(map[string]Secret{real: s})
	go echo(victim.Node)
	thief.own = real // topics and keys as the real device would derive them
	thief.SetPairs(map[string]Secret{victim.own: s})
	if err := say(thief, victim.own, 20*time.Second); err == nil {
		t.Fatal("a stranger got in")
	}
	if victim.Up(real) || victim.links.Load() != 0 {
		t.Fatal("the victim trusts the stranger")
	}
}

func TestReceivingOffLetsNothingIn(t *testing.T) {
	t.Parallel()
	a, b := pairUp(t, newWorld(t, 1), nil, nil)
	b.SetAccept(false)
	if err := say(a, b.own, 3*time.Second); err == nil {
		t.Fatal("connected to a device that is not receiving")
	}
	// It can still send, but nothing may be started towards it.
	if err := say(b, a.own, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := say(a, b.own, 3*time.Second); err == nil {
		t.Fatal("used the other device's own connection to get in")
	}
	b.SetAccept(true)
	c, err := a.Dial(t.Context(), b.own)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte("x"))
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	b.SetAccept(false)
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, io.EOF) == false && strings.Contains(err.Error(), "deadline") {
		t.Fatalf("a running stream was not cut: %v", err)
	}
}

func TestRemovedDeviceIsCutOff(t *testing.T) {
	t.Parallel()
	a, b := pairUp(t, newWorld(t, 1), nil, nil)
	c, err := a.Dial(t.Context(), b.own)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan error, 1)
	go func() {
		for {
			if _, err := c.Write(make([]byte, 64<<10)); err != nil {
				stop <- err
				return
			}
			if _, err := io.ReadFull(c, make([]byte, 64<<10)); err != nil {
				stop <- err
				return
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	b.SetPairs(nil)
	select {
	case <-stop:
	case <-time.After(3 * time.Second):
		t.Fatal("still connected")
	}
	if err := say(a, b.own, 5*time.Second); err == nil {
		t.Fatal("came back")
	}
}

func TestServersThatReplayAlterOrFlood(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(string) []string{
		"replay": func(c string) []string { return []string{c, c, c, c} },
		"garbage first": func(c string) []string {
			raw, _ := base64.StdEncoding.DecodeString(c)
			raw[40] ^= 1
			return []string{base64.StdEncoding.EncodeToString(raw), "short", strings.Repeat("A", len(c)), c}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, 1)
			w.relays[0].Change(change)
			a, b := pairUp(t, w, nil, nil)
			if err := say(a, b.own, 20*time.Second); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("altered", func(t *testing.T) {
		w := newWorld(t, 1)
		w.relays[0].Change(func(c string) []string {
			raw, _ := base64.StdEncoding.DecodeString(c)
			raw[len(raw)-1] ^= 1
			return []string{base64.StdEncoding.EncodeToString(raw)}
		})
		a, b := pairUp(t, w, nil, nil)
		if err := say(a, b.own, 4*time.Second); err == nil {
			t.Fatal("accepted altered messages")
		}
		if b.hellos.Load() != 0 {
			t.Fatal("believed an altered message")
		}
	})
	t.Run("flood", func(t *testing.T) {
		w := newWorld(t, 1)
		a, b := pairUp(t, w, nil, nil)
		eventually(t, "both to listen", 5*time.Second, func() bool { return w.relays[0].Subscribers() == 2 })
		eventually(t, "an event", 5*time.Second, func() bool { return len(w.relays[0].Events()) > 0 })
		w.relays[0].Change(func(string) []string { return []string{"x"} })
		for range relayEventLimit + 10 {
			for _, e := range w.relays[0].Events()[:1] {
				w.relays[0].Pass(e)
			}
		}
		eventually(t, "the flooded device to hang up", 5*time.Second, func() bool { return w.relays[0].Subscribers() < 2 })
		_, _ = a, b
	})
}

func TestMessageCountsOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 1)
	a, b := pairUp(t, w, nil, nil)
	eventually(t, "the greeting", 5*time.Second, func() bool { return b.hellos.Load() > 0 })
	a.mu.Lock()
	out, err := a.sealLocked(a.pairs[b.own], message{Kind: "hello"})
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	again := func() int32 {
		b.mu.Lock()
		b.pairs[a.own].hello = time.Time{} // only the memory of messages may stop it
		b.mu.Unlock()
		before := b.hellos.Load()
		b.receive(out.topic, out.content)
		time.Sleep(100 * time.Millisecond)
		return b.hellos.Load() - before
	}
	if first, second := again(), again(); first != 1 || second != 0 {
		t.Fatalf("counted %d and then %d times", first, second)
	}
}

func TestOldMessagesAreRefusedEvenWithFreshMemory(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 1)
	later := time.Now().Add(maxSkew + time.Minute)
	a, b := pairUp(t, w, nil, func(o *Options) { o.Test.Now = func() time.Time { return later } })
	if err := say(a, b.own, 4*time.Second); err == nil {
		t.Fatal("accepted a message from too long ago")
	}
}

func TestClockTenMinutesOff(t *testing.T) {
	t.Parallel()
	for _, off := range []time.Duration{-10 * time.Minute, 10 * time.Minute} {
		w := newWorld(t, 1)
		a, b := pairUp(t, w, nil, func(o *Options) { o.Test.Now = func() time.Time { return time.Now().Add(off) } })
		if err := say(a, b.own, 20*time.Second); err != nil {
			t.Fatalf("%v: %v", off, err)
		}
	}
}

func TestEveryServerDown(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 3)
	for _, r := range w.relays {
		r.Refuse(true)
	}
	a, b := pairUp(t, w, nil, nil)
	if err := say(a, b.own, 12*time.Second); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
	eventually(t, "blocked", 5*time.Second, func() bool { return a.State() == "blocked" })
	// A new network is a new chance, without waiting for the backoff.
	for _, r := range w.relays {
		r.Refuse(false)
	}
	a.NetworkChanged()
	b.NetworkChanged()
	eventually(t, "ready", 5*time.Second, func() bool { return a.State() == "ready" && len(b.connected()) > 0 })
	if err := say(a, b.own, 20*time.Second); err != nil {
		t.Fatal(err)
	}
}

func (d *device) connected() []*relayConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]*relayConn(nil), d.conns...)
}

func TestSTUNDeadOrUDPBlocked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 1)
	w.stun = []string{remotetest.NewSTUN(t, true)}
	a, b := pairUp(t, w, nil, nil)
	if err := say(a, b.own, 20*time.Second); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
	if a.State() != "blocked" {
		t.Fatalf("state %s", a.State())
	}
	// UDP that dies after the introduction fails the same way.
	w = newWorld(t, 1)
	a, b = pairUp(t, w, nil, nil)
	b.cable.Cut.Store(true)
	if err := say(a, b.own, 25*time.Second); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
}

func TestCutLinkIsNoticedAndReplaced(t *testing.T) {
	t.Parallel()
	a, b := pairUp(t, newWorld(t, 1), nil, nil)
	if err := say(a, b.own, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	a.cable.Cut.Store(true)
	eventually(t, "both to notice", 30*time.Second, func() bool { return !a.Up(b.own) && !b.Up(a.own) })
	eventually(t, "both to be told", 2*time.Second, func() bool { return a.links.Load() == 0 && b.links.Load() == 0 })
	a.cable.Cut.Store(false)
	if err := say(a, b.own, 20*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestIdleLinkCloses(t *testing.T) {
	t.Parallel()
	short := func(o *Options) { o.Idle = time.Second }
	a, b := pairUp(t, newWorld(t, 1), short, short)
	c, err := a.Dial(t.Context(), b.own)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte("x")) // the other side hears of a stream with its first byte
	time.Sleep(2500 * time.Millisecond)
	if !a.Up(b.own) {
		t.Fatal("closed while in use")
	}
	c.Close()
	eventually(t, "the idle link to close", 10*time.Second, func() bool { return !a.Up(b.own) && !b.Up(a.own) })
}

func TestStopEndsEverythingAndStaysQuiet(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 3)
	a, b := pairUp(t, w, nil, nil)
	c, err := a.Dial(t.Context(), b.own)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	a.Close()
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("took %v", took)
	}
	if _, err := c.Write(make([]byte, 1)); err == nil {
		t.Fatal("still open")
	}
	b.Close()
	eventually(t, "the servers to be left alone", 3*time.Second, func() bool {
		return w.relays[0].Subscribers()+w.relays[1].Subscribers()+w.relays[2].Subscribers() == 0
	})
	before := w.relays[0].Contacts() + w.relays[1].Contacts() + w.relays[2].Contacts()
	if _, err := a.Dial(t.Context(), b.own); !errors.Is(err, ErrUnreachable) {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if after := w.relays[0].Contacts() + w.relays[1].Contacts() + w.relays[2].Contacts(); after != before {
		t.Fatal("a stopped node called out")
	}
}

func TestNobodyToReachMeansNoContact(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 2)
	a := w.join(t, testCert(t), nil)
	time.Sleep(300 * time.Millisecond)
	if w.relays[0].Contacts()+w.relays[1].Contacts() != 0 {
		t.Fatal("called out without a paired device")
	}
	a.SetPairs(map[string]Secret{strings.Repeat("ab", 32): newSecret()})
	eventually(t, "a connection", 5*time.Second, func() bool { return w.relays[0].Contacts()+w.relays[1].Contacts() > 0 })
}

func TestComingOnlineIsAnnounced(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 1)
	a, b := pairUp(t, w, nil, nil)
	eventually(t, "an announcement", 10*time.Second, func() bool { return a.hellos.Load()+b.hellos.Load() > 0 })
}

func TestBulkBothWays(t *testing.T) {
	t.Parallel()
	a, b := pairUp(t, newWorld(t, 1), nil, nil)
	c, err := a.Dial(t.Context(), b.own)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	data := make([]byte, 8<<20)
	_, _ = rand.Read(data)
	go func() { _, _ = c.Write(data) }()
	got := make([]byte, len(data))
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("damaged: %v", err)
	}
}

func TestSealBindsPairDirectionAndDay(t *testing.T) {
	t.Parallel()
	s, m := newSecret(), message{Kind: "offer", Session: "x"}
	text, err := seal(s, "a", "b", 7, m)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := open(s, "a", "b", 7, text); err != nil || got.Session != "x" {
		t.Fatal(err)
	}
	for _, bad := range []func() error{
		func() error { _, _, err := open(newSecret(), "a", "b", 7, text); return err },
		func() error { _, _, err := open(s, "b", "a", 7, text); return err },
		func() error { _, _, err := open(s, "a", "b", 8, text); return err },
	} {
		if bad() == nil {
			t.Fatal("opened with the wrong key")
		}
	}
	if topicFor(s, "a", "b", 7) == topicFor(s, "a", "b", 8) || topicFor(s, "a", "b", 7) == topicFor(s, "b", "a", 7) {
		t.Fatal("topics repeat")
	}
	if _, err := seal(s, "a", "b", 7, message{Ufrag: strings.Repeat("u", plainSize)}); err == nil {
		t.Fatal("sealed more than fits")
	}
}

func TestCandidatesFromTheOtherDeviceAreChecked(t *testing.T) {
	t.Parallel()
	n := &Node{}
	for _, bad := range []string{"", "h", "x1.2.3.4:5", "h1.2.3.4", "h1.2.3.4:0", "h127.0.0.1:5", "h0.0.0.0:5", "s224.0.0.1:5", "h[fe80::1%en0]:5", "h[::1]:5", "hexample.com:5", "h169.254.1.1:80"} {
		if _, err := n.candidate(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, good := range []string{"h192.168.1.2:5000", "s8.8.8.8:1", "s[2606:4700::1]:9"} {
		if _, err := n.candidate(good); err != nil {
			t.Errorf("refused %q: %v", good, err)
		}
	}
}
