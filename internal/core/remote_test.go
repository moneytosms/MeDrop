package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"deviceshare/internal/remote"
	"deviceshare/internal/remote/remotetest"
)

// home and away switch both engines between one Wi-Fi and two networks that
// only the internet connects.
type testNetwork struct {
	mu    sync.Mutex
	near  bool
	relay *remotetest.Relay
	cable remotetest.Cable
	nodes map[string]*daemon // by identity
}

func (n *testNetwork) set(near bool) { n.mu.Lock(); n.near = near; n.mu.Unlock() }

// startApart gives two paired engines that met once and then went to
// different networks.
func startApart(t *testing.T, modes ...string) (*testNetwork, *testDaemon, *testDaemon) {
	t.Helper()
	n := &testNetwork{near: true, relay: remotetest.NewRelay(t), nodes: map[string]*daemon{}}
	stun := remotetest.NewSTUN(t, false)
	a, b := n.start(t, remote.Options{Relays: []string{n.relay.URL}, STUN: []string{stun},
		Test: remote.TestOptions{Loopback: true, HTTP: n.relay.HTTP, WrapUDP: n.cable.Wrap}}, append(modes, "automatic")[0])
	return n, a, b
}

func (n *testNetwork) start(t *testing.T, opts remote.Options, mode string) (a, b *testDaemon) {
	t.Helper()
	a, b = n.engines(t, opts)
	pairApart(t, a, b, mode)
	n.set(false)
	for _, d := range []*testDaemon{a, b} {
		waitFor(t, "the local network to go", func() bool { return strings.HasSuffix(getStatus(t, d).Address, ":0") })
	}
	return a, b
}

func (n *testNetwork) engines(t *testing.T, opts remote.Options) (a, b *testDaemon) {
	t.Helper()
	oldNetworks, oldOptions := localNetworks, remoteOptions
	localNetworks = func() ([]localNetwork, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		if !n.near {
			return nil, nil
		}
		return []localNetwork{{Kind: "mesh", Interface: "test0", Address: "127.0.0.1", Prefix: netip.MustParsePrefix("127.0.0.0/8")}}, nil
	}
	remoteOptions = func(d *daemon) (remote.Options, bool) {
		n.mu.Lock()
		n.nodes[d.ownPin()] = d
		n.mu.Unlock()
		return opts, true
	}
	t.Cleanup(func() { localNetworks, remoteOptions = oldNetworks, oldOptions }) // after the engines have stopped
	a, b = startAlone(t, "A", ListenAuto), startAlone(t, "B", ListenAuto)
	for _, d := range []*testDaemon{a, b} {
		post(t, d, "/v1/listening", map[string]bool{"on": true}, 200)
		waitFor(t, "an address", func() bool { d.status = getStatus(t, d); return !strings.HasSuffix(d.status.Address, ":0") })
	}
	return a, b
}

func pairApart(t *testing.T, a, b *testDaemon, mode string) {
	t.Helper()
	va, vb := startPair(t, a, b)
	post(t, a, "/v1/pair/nearby/confirm", map[string]string{"id": va.ID, "mode": "automatic"}, 200)
	post(t, b, "/v1/pair/nearby/confirm", map[string]string{"id": vb.ID, "mode": mode}, 200)
	waitFor(t, "one shared secret", func() bool {
		x, y := secretsOf(t, a)[b.status.Fingerprint], secretsOf(t, b)[a.status.Fingerprint]
		return x != "" && x == y
	})
}

func secretsOf(t *testing.T, d *testDaemon) map[string]string {
	t.Helper()
	var f remoteFile
	raw, err := os.ReadFile(filepath.Join(d.dir, remoteFileName))
	// Windows refuses to open a file in the instant the engine replaces it.
	for i := 0; i < 100 && err != nil && !os.IsNotExist(err); i++ {
		time.Sleep(10 * time.Millisecond)
		raw, err = os.ReadFile(filepath.Join(d.dir, remoteFileName))
	}
	if err == nil {
		err = json.Unmarshal(raw, &f)
	}
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return f.Pairs
}

func waitLong(t *testing.T, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func randomFile(t *testing.T, dir, name string, size int) []byte {
	t.Helper()
	data := make([]byte, size)
	_, _ = rand.Read(data)
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	return data
}

func sendState(t *testing.T, d *testDaemon, id string) homeSend {
	t.Helper()
	// background: looking at progress must not count as an open window
	for _, s := range controlJSON[homeView](t, d, "/v1/home?background=1").Sending {
		if s.ID == id {
			return s
		}
	}
	return homeSend{}
}

func sendPaths(t *testing.T, d *testDaemon, peer string, paths ...string) string {
	t.Helper()
	var j Job
	if err := json.Unmarshal(post(t, d, "/v1/send", map[string]any{"peer": peer, "kind": "file", "paths": paths}, 202), &j); err != nil {
		t.Fatal(err)
	}
	return j.ID
}

func inboxOf(t *testing.T, d *testDaemon) map[string]Item {
	t.Helper()
	out := map[string]Item{}
	for _, i := range controlJSON[[]Item](t, d, "/v1/inbox") {
		out[i.Name] = i
	}
	return out
}

func TestSendsOverTheInternetWhenApart(t *testing.T) {
	n, a, b := startApart(t)
	src := canonicalTempDir(t)
	one := randomFile(t, src, "one.bin", 3000)
	id := sendPaths(t, a, "B", filepath.Join(src, "one.bin"))
	waitLong(t, "one file with no window open", 40*time.Second, func() bool { return sendState(t, a, id).State == "done" })
	item := inboxOf(t, b)["one.bin"]
	if got, err := os.ReadFile(filepath.Join(b.dir, item.Path)); err != nil || !bytes.Equal(got, one) {
		t.Fatalf("damaged: %v", err)
	}
	// The address that stands for "over the internet" is never saved.
	if raw := fmt.Sprint(controlJSON[[]Peer](t, a, "/v1/peers")); strings.Contains(raw, "fd6b:") {
		t.Fatalf("saved %s", raw)
	}

	big := randomFile(t, src, "big.bin", 50<<20)
	folder := filepath.Join(src, "many")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		randomFile(t, folder, fmt.Sprintf("f%03d", i), 500+i)
	}
	idBig, idMany := sendPaths(t, a, "B", filepath.Join(src, "big.bin")), sendPaths(t, a, "B", folder)
	waitLong(t, "50 MB and 200 files", 100*time.Second, func() bool {
		return sendState(t, a, idBig).State == "done" && sendState(t, a, idMany).State == "done"
	})
	inbox := inboxOf(t, b)
	if got, err := os.ReadFile(filepath.Join(b.dir, inbox["big.bin"].Path)); err != nil || !bytes.Equal(got, big) {
		t.Fatalf("damaged: %v", err)
	}
	if len(inbox) != 202 {
		t.Fatalf("%d files arrived", len(inbox))
	}

	// With a window open the device shows as ready, and how.
	waitLong(t, "ready over the internet", 20*time.Second, func() bool {
		p := controlJSON[homeView](t, b, "/v1/home").People[0]
		return p.Presence == "ready" && p.Via == "internet"
	})
	if v := controlJSON[homeView](t, a, "/v1/home").Remote; !v.On || v.State != "ready" {
		t.Fatalf("remote %+v", v)
	}
	// Nothing a server saw names a device, its identity or a file, and no
	// secret is in any answer.
	secret := secretsOf(t, a)[b.status.Fingerprint]
	for _, frame := range n.relay.Seen() {
		for _, private := range []string{a.status.Fingerprint, b.status.Fingerprint, secret, "one.bin", "127.0.0.1"} {
			if strings.Contains(frame, private) {
				t.Fatalf("a server was told %q", private)
			}
		}
	}
	for _, path := range []string{"/v1/home", "/v1/status", "/v1/peers", "/v1/config", "/v1/remote", "/v1/queue", "/v1/networks/outbound-policy"} {
		if _, raw := callControl(a, "GET", path, nil); bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("%s gives the secret away", path)
		}
	}

	// Back on one Wi-Fi, that wins again.
	n.set(true)
	waitFor(t, "an address", func() bool { b.status = getStatus(t, b); return !strings.HasSuffix(b.status.Address, ":0") })
	post(t, a, "/v1/peers", map[string]any{"name": "B", "fingerprint": b.status.Fingerprint, "address": b.status.Address, "require_existing": true}, 200)
	waitLong(t, "the local route", 30*time.Second, func() bool {
		p := controlJSON[homeView](t, a, "/v1/home").People[0]
		return p.Presence == "ready" && p.Via != "internet"
	})
}

// This one uses the real public servers, so it only runs when asked for:
// DEVICE_SHARE_PUBLIC_TEST=public offers only the address the internet sees,
// DEVICE_SHARE_PUBLIC_TEST=wifi also this computer's own.
func TestThroughPublicServers(t *testing.T) {
	kind := os.Getenv("DEVICE_SHARE_PUBLIC_TEST")
	if kind == "" {
		t.Skip("contacts public servers")
	}
	var hosts []netip.Prefix
	if kind == "wifi" {
		hosts = remoteHosts()
	}
	n := &testNetwork{near: true, nodes: map[string]*daemon{}}
	a, b := n.start(t, remote.Options{Hosts: func() []netip.Prefix { return hosts }}, "automatic")
	start := time.Now()
	src := canonicalTempDir(t)
	small, big := randomFile(t, src, "one.bin", 3000), randomFile(t, src, "big.bin", 50<<20)
	for name, data := range map[string][]byte{"one.bin": small, "big.bin": big} {
		id := sendPaths(t, a, "B", filepath.Join(src, name))
		waitLong(t, name, 50*time.Second, func() bool { return sendState(t, a, id).State == "done" })
		t.Logf("%s after %v", name, time.Since(start))
		if got, err := os.ReadFile(filepath.Join(b.dir, inboxOf(t, b)[name].Path)); err != nil || !bytes.Equal(got, data) {
			t.Fatalf("damaged: %v", err)
		}
	}
	for _, d := range []*testDaemon{a, b} {
		t.Logf("%+v", controlJSON[remoteView](t, d, "/v1/remote"))
	}
}

func TestApprovalWorksOverTheInternet(t *testing.T) {
	_, a, b := startApart(t, "manual")
	src := canonicalTempDir(t)
	randomFile(t, src, "yes.bin", 100)
	randomFile(t, src, "no.bin", 100)
	ask := func(name string) (string, incomingNotice) {
		id := sendPaths(t, a, "B", filepath.Join(src, name))
		var rows []incomingNotice
		waitLong(t, "a question", 40*time.Second, func() bool {
			rows = controlJSON[homeView](t, b, "/v1/home?background=1").Incoming
			return len(rows) == 1
		})
		return id, rows[0]
	}
	id, notice := ask("yes.bin")
	if len(inboxOf(t, b)) != 0 {
		t.Fatal("arrived before anyone agreed")
	}
	decide(t, b, notice, "approve")
	waitLong(t, "the accepted file", 30*time.Second, func() bool { return sendState(t, a, id).State == "done" })
	id, notice = ask("no.bin")
	decide(t, b, notice, "decline")
	waitLong(t, "the refusal", 30*time.Second, func() bool { return sendState(t, a, id).State == "declined" })
	if _, arrived := inboxOf(t, b)["no.bin"]; arrived {
		t.Fatal("a declined file arrived")
	}
}

func decide(t *testing.T, d *testDaemon, n incomingNotice, action string) {
	t.Helper()
	post(t, d, "/v1/incoming/decision", map[string]any{"id": n.ID, "action": action}, 200)
}

// midway starts a large send and returns once part of it has arrived.
func midway(t *testing.T, a *testDaemon) (id string, data []byte) {
	t.Helper()
	src := canonicalTempDir(t)
	data = randomFile(t, src, "large.bin", 192<<20)
	id = sendPaths(t, a, "B", filepath.Join(src, "large.bin"))
	waitLong(t, "part of the file", 60*time.Second, func() bool { return sendState(t, a, id).Sent > 8<<20 })
	return id, data
}

func partialBytes(t *testing.T, d *testDaemon) (total int64) {
	t.Helper()
	_ = filepath.WalkDir(filepath.Join(d.dir, ".partial"), func(path string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			// Not e.Info: Windows lists an open file with an old size.
			if i, err := os.Stat(path); err == nil {
				total += i.Size()
			}
		}
		return nil
	})
	return total
}

func TestSwitchedOffMidwayThenResumes(t *testing.T) {
	n, a, b := startApart(t)
	id, data := midway(t, a)
	start := time.Now()
	if v := decodeRemote(t, post(t, b, "/v1/remote", map[string]bool{"on": false}, 200)); v.On || v.State != "off" {
		t.Fatalf("remote %+v", v)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("switching off took %v", took)
	}
	waitLong(t, "the send to stop", 10*time.Second, func() bool { return sendState(t, a, id).State == "waiting" })
	kept := partialBytes(t, b)
	if kept == 0 || kept >= int64(len(data)) {
		t.Fatalf("%d bytes were kept", kept)
	}
	// Off means no contact at all.
	waitLong(t, "one listener", 5*time.Second, func() bool { return n.relay.Subscribers() <= 1 })
	if v := controlJSON[remoteView](t, b, "/v1/remote"); v.On || v.State != "off" {
		t.Fatalf("remote %+v", v)
	}
	post(t, b, "/v1/remote", map[string]bool{"on": true}, 200)
	waitLong(t, "the rest", 90*time.Second, func() bool { return sendState(t, a, id).State == "done" })
	if got, err := os.ReadFile(filepath.Join(b.dir, inboxOf(t, b)["large.bin"].Path)); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("damaged: %v", err)
	}
}

func TestCutMidwayThenResumes(t *testing.T) {
	n, a, b := startApart(t)
	id, data := midway(t, a)
	n.cable.Cut.Store(true)
	waitLong(t, "the send to notice", 40*time.Second, func() bool { return sendState(t, a, id).State == "waiting" })
	kept := partialBytes(t, b)
	if kept == 0 || kept >= int64(len(data)) {
		t.Fatalf("%d bytes were kept", kept)
	}
	n.cable.Cut.Store(false)
	var from int64 // the first progress after the cut
	waitLong(t, "the rest", 90*time.Second, func() bool {
		s := sendState(t, a, id)
		if from == 0 && s.State == "sending" {
			from = s.Sent
		}
		return s.State == "done"
	})
	if from != 0 && from < kept/2 {
		t.Fatalf("started again at %d with %d kept", from, kept)
	}
	if got, err := os.ReadFile(filepath.Join(b.dir, inboxOf(t, b)["large.bin"].Path)); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("damaged: %v", err)
	}
}

func TestClipboardAndSyncAskOverTheInternet(t *testing.T) {
	_, a, b := startApart(t)
	post(t, b, "/v1/clipboard/offer", map[string]string{"peer": "A", "text": "synthetic text"}, 200)
	if raw := post(t, a, "/v1/clipboard/pull", map[string]string{"peer": "B"}, 200); !bytes.Contains(raw, []byte("synthetic text")) {
		t.Fatalf("pulled %s", raw)
	}
	shareSwitch(t, a, true)
	shareSwitch(t, b, true)
	shareText(t, a, "copied here")
	waitText(t, b, "copied here")
	raw := post(t, a, localSyncAskPath, map[string]string{"peer": "B", "fingerprint": b.status.Fingerprint, "name": "docs"}, 200)
	if asks := controlJSON[homeView](t, b, "/v1/home?background=1").SyncAsks; len(asks) != 1 || asks[0].Name != "docs" {
		t.Fatalf("answer %s, asked %+v", raw, asks)
	}
}

func decodeRemote(t *testing.T, raw []byte) (v remoteView) {
	t.Helper()
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRevokedMidwayIsCutOff(t *testing.T) {
	for _, path := range []string{"/v1/revoke", "/v1/peers/block"} {
		t.Run(path, func(t *testing.T) {
			_, a, b := startApart(t)
			id, _ := midway(t, a)
			post(t, b, path, map[string]string{"name": "A", "fingerprint": a.status.Fingerprint}, 200)
			waitLong(t, "the send to stop", 5*time.Second, func() bool { return sendState(t, a, id).State != "sending" })
			if len(secretsOf(t, b)) != 0 {
				t.Fatal("the secret was kept")
			}
			kept := partialBytes(t, b)
			time.Sleep(3 * time.Second)
			if partialBytes(t, b) != kept || len(inboxOf(t, b)) != 0 {
				t.Fatal("a removed device kept sending")
			}
		})
	}
}

// The command line names only the device.
func TestRemovedByNameLosesItsSecretAtOnce(t *testing.T) {
	_, _, b := startApart(t)
	post(t, b, "/v1/revoke", map[string]string{"name": "A"}, 200)
	if len(secretsOf(t, b)) != 0 {
		t.Fatal("the secret was kept")
	}
}

func TestReceivingOffClosesTheInternetRouteToo(t *testing.T) {
	_, a, b := startApart(t)
	id, _ := midway(t, a)
	post(t, b, "/v1/listening", map[string]bool{"on": false}, 200)
	waitLong(t, "the send to stop", 10*time.Second, func() bool { return sendState(t, a, id).State == "waiting" })
	kept := partialBytes(t, b)
	time.Sleep(4 * time.Second)
	if partialBytes(t, b) != kept {
		t.Fatal("still receiving")
	}
	// It may still send.
	src := canonicalTempDir(t)
	randomFile(t, src, "out.bin", 100)
	back := sendPaths(t, b, "A", filepath.Join(src, "out.bin"))
	waitLong(t, "a send from the device that does not receive", 40*time.Second, func() bool { return sendState(t, b, back).State == "done" })
	if partialBytes(t, b) != kept {
		t.Fatal("its own connection let something in")
	}
}

func TestPairingAgainMakesANewSecret(t *testing.T) {
	n, a, b := startApart(t)
	old := secretsOf(t, a)[b.status.Fingerprint]
	n.set(true)
	for _, d := range []*testDaemon{a, b} {
		waitFor(t, "an address", func() bool { d.status = getStatus(t, d); return !strings.HasSuffix(d.status.Address, ":0") })
	}
	va, vb := startPair(t, a, b)
	post(t, a, "/v1/pair/nearby/confirm", map[string]string{"id": va.ID, "mode": "automatic"}, 200)
	post(t, b, "/v1/pair/nearby/confirm", map[string]string{"id": vb.ID, "mode": "automatic"}, 200)
	waitLong(t, "a new shared secret", 20*time.Second, func() bool {
		x, y := secretsOf(t, a)[b.status.Fingerprint], secretsOf(t, b)[a.status.Fingerprint]
		return x != "" && x == y && x != old
	})
	ownerOnly(t, filepath.Join(a.dir, remoteFileName))
	ownerOnly(t, filepath.Join(a.dir, identityKeyFile))
}

func TestSecretExchangeIsForPairedDevicesNearby(t *testing.T) {
	n, a, b := startApart(t)
	n.set(true)
	waitFor(t, "an address", func() bool { b.status = getStatus(t, b); return !strings.HasSuffix(b.status.Address, ":0") })
	stranger := startAlone(t, "S", "127.0.0.1:0")
	ask := func(from *testDaemon, body string) (int, string) {
		cert, err := identity(from.dir)
		if err != nil {
			t.Fatal(err)
		}
		d := &daemon{dir: t.TempDir(), cert: cert}
		c, tr := d.clipboardPeerClient(b.status.Fingerprint)
		defer tr.CloseIdleConnections()
		tr.DialContext = nil
		res, err := c.Post(peerURL(b.status.Address, peerRemotePath), "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
		return res.StatusCode, string(raw)
	}
	secret := secretsOf(t, b)[a.status.Fingerprint]
	if code, body := ask(stranger, `{}`); code != http.StatusForbidden || strings.Contains(body, secret) {
		t.Fatalf("a stranger got %d %s", code, body)
	}
	if a.status.Fingerprint < b.status.Fingerprint { // B takes what A picks
		for _, bad := range []string{`{}`, `{"secret":"short"}`, `{"secret":"` + strings.Repeat("Z", 64) + `"}`, `{"secret":"` + strings.Repeat("a", 2000) + `"}`} {
			if code, _ := ask(a, bad); code != http.StatusBadRequest {
				t.Fatalf("%s got %d", bad, code)
			}
		}
	} else if _, body := ask(a, `{"secret":"`+strings.Repeat("a", 64)+`"}`); !strings.Contains(body, secret) {
		t.Fatal("the device that picks was overruled") // B picks
	}
	if secretsOf(t, b)[a.status.Fingerprint] != secret {
		t.Fatal("the secret was changed")
	}
}

func TestAConnectionActsOnlyForItsOwnDevice(t *testing.T) {
	n, a, b := startApart(t)
	stranger := startAlone(t, "S", "127.0.0.1:0")
	n.mu.Lock()
	from := n.nodes[a.status.Fingerprint]
	n.mu.Unlock()
	ask := func(as *testDaemon, path string) (int, error) {
		cert, err := identity(as.dir)
		if err != nil {
			t.Fatal(err)
		}
		c, tr := (&daemon{cert: cert}).clipboardPeerClient(b.status.Fingerprint)
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return from.dialRemote(ctx, b.status.Fingerprint)
		}
		res, err := c.Post("https://device"+path, "application/json", strings.NewReader(`{"secret":"`+strings.Repeat("a", 64)+`"}`))
		if err != nil {
			return 0, err
		}
		res.Body.Close()
		return res.StatusCode, nil
	}
	// The secret is only ever agreed nearby.
	if code, err := ask(a, peerRemotePath); err != nil || code != http.StatusNotFound {
		t.Fatalf("asking for the secret from afar: %d %v", code, err)
	}
	if code, err := ask(stranger, peerRemotePath); err == nil {
		t.Fatalf("another identity reached the server and got %d", code)
	}
}

func TestANewPairIsReadyAtOnce(t *testing.T) {
	n := &testNetwork{near: true, relay: remotetest.NewRelay(t), nodes: map[string]*daemon{}}
	a, b := n.engines(t, remote.Options{Relays: []string{n.relay.URL}, Test: remote.TestOptions{Loopback: true, HTTP: n.relay.HTTP}})
	va, vb := startPair(t, a, b)
	post(t, a, "/v1/pair/nearby/confirm", map[string]string{"id": va.ID, "mode": "automatic"}, 200)
	// The first look comes too early: the other person has not agreed yet.
	for range 20 {
		controlJSON[homeView](t, a, "/v1/home")
		time.Sleep(100 * time.Millisecond)
	}
	post(t, b, "/v1/pair/nearby/confirm", map[string]string{"id": vb.ID, "mode": "automatic"}, 200)
	// The next one comes after 10 seconds.
	waitLong(t, "ready", 5*time.Second, func() bool {
		p := controlJSON[homeView](t, a, "/v1/home").People
		return len(p) == 1 && p[0].Presence == "ready"
	})
}

// A firewall that drops everything coming in: only the direct connection
// works, but the device is still on this network and is shown that way.
func TestFirewalledDeviceNearby(t *testing.T) {
	n := &testNetwork{near: true, relay: remotetest.NewRelay(t), nodes: map[string]*daemon{}}
	a, b := n.start(t, remote.Options{Relays: []string{n.relay.URL}, STUN: []string{remotetest.NewSTUN(t, true)},
		Hosts: func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("127.0.0.1/8")} },
		Test:  remote.TestOptions{Loopback: true, HTTP: n.relay.HTTP}}, "automatic")
	pin := b.status.Fingerprint
	n.mu.Lock()
	d := n.nodes[a.status.Fingerprint]
	n.mu.Unlock()
	check := func() {
		t.Helper()
		waitLong(t, "ready over a direct connection", 30*time.Second, func() bool {
			p := controlJSON[homeView](t, a, "/v1/home").People[0]
			d.live.mu.Lock()
			defer d.live.mu.Unlock()
			return p.Presence == "ready" && d.live.presence[pin].route == remoteRoute(pin)
		})
		if p := controlJSON[homeView](t, a, "/v1/home").People[0]; p.Via != "lan" {
			t.Fatalf("shown as %q", p.Via)
		}
	}
	check()
	src := canonicalTempDir(t)
	randomFile(t, src, "x.bin", 100)
	id := sendPaths(t, a, "B", filepath.Join(src, "x.bin"))
	waitLong(t, "the file", 20*time.Second, func() bool { return sendState(t, a, id).State == "done" })
	check()
}

func TestAnOlderPartnerHasNoInternetRoute(t *testing.T) {
	// 1.0 has no secret. Sends go on waiting for the same network.
	d := &daemon{data: db{Peers: map[string]Peer{}}}
	p := Peer{Name: "Old", Fingerprint: strings.Repeat("ab", 32), Address: "192.0.2.9:1"}
	if d.remoteReady(p.Fingerprint) {
		t.Fatal("ready without a secret")
	}
	if got := d.sendRoutes(context.Background(), p); len(got) != 1 || got[0] != p.Address {
		t.Fatalf("routes %v", got)
	}
	d.remote.saved.Pairs = map[string]string{p.Fingerprint: strings.Repeat("cd", 32)}
	if _, err := d.dialRoute(p.Fingerprint, time.Second)(context.Background(), "tcp", remoteRoute(p.Fingerprint)); !networkDialFailure(err) {
		t.Fatalf("not being connected must count as away: %v", err)
	}
}

func TestAnEngineConfinedByHandStaysConfined(t *testing.T) {
	relay := remotetest.NewRelay(t)
	old := remoteOptions
	remoteOptions = func(*daemon) (remote.Options, bool) {
		return remote.Options{Relays: []string{relay.URL}, Test: remote.TestOptions{HTTP: relay.HTTP}}, true
	}
	t.Cleanup(func() { remoteOptions = old })
	a, b := startDaemonPair(t) // both on loopback only
	time.Sleep(1500 * time.Millisecond)
	if v := controlJSON[remoteView](t, a, "/v1/remote"); !v.On || v.State != "off" {
		t.Fatalf("%+v", v)
	}
	if relay.Contacts() != 0 || len(secretsOf(t, a))+len(secretsOf(t, b)) != 0 {
		t.Fatal("a loopback engine went to the internet")
	}
	post(t, a, "/v1/remote", map[string]any{}, 400)
}

func TestDamagedRemoteFileMeansOff(t *testing.T) {
	d := &daemon{dir: canonicalTempDir(t)}
	if err := os.WriteFile(filepath.Join(d.dir, remoteFileName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	d.loadRemote()
	if d.remoteView().On {
		t.Fatal("a damaged file turned the internet route on")
	}
}

func TestRemoteRouteStandsForOneDevice(t *testing.T) {
	a, b := strings.Repeat("ab", 32), strings.Repeat("ac", 32)
	if remoteRoute(a) == remoteRoute(b) || remoteRoute("x") != "" || !permittedProbeEndpoint(remoteRoute(a)) || !validEndpoint(remoteRoute(a)) {
		t.Fatal(remoteRoute(a))
	}
	for route, want := range map[string]string{remoteRoute(a): "internet", "100.101.2.3:49821": "mesh", "192.168.1.4:49821": "lan"} {
		if got := routeVia(a, presence{route: route}); got != want {
			t.Errorf("%s: %s", route, got)
		}
	}
}
