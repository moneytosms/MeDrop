package core

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A device that cannot be dialled keeps its job queued past the attempt
// limit. Any other failure still fails it at the limit.
func TestUnreachableDeviceJobWaitsPastAttemptLimit(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closed.Addr().String()
	closed.Close()
	// Accepts and hangs up, so the failure is a TLS read, not a dial.
	hangup, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hangup.Close() })
	go func() {
		for {
			c, err := hangup.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	pinAway, pinBad := strings.Repeat("a", 64), strings.Repeat("b", 64)
	d := &daemon{dir: t.TempDir(), jobCancels: map[string]context.CancelFunc{}, outbound: map[string]*transferProgress{},
		data: db{Peers: map[string]Peer{
			"away": {Name: "away", Address: closedAddr, Fingerprint: pinAway},
			"bad":  {Name: "bad", Address: hangup.Addr().String(), Fingerprint: pinBad},
		}}}
	cleanupFixtureStore(t, d)
	src := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(src, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, peer := range []string{"away", "bad"} {
		b, _ := json.Marshal(map[string]any{"peer": peer, "paths": []string{src}})
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest(http.MethodPost, "/v1/send", bytes.NewReader(b)), Peer{})
		if w.Code != 202 {
			t.Fatalf("send to %s: %d %s", peer, w.Code, w.Body)
		}
	}
	// Start both at the last attempt before the limit.
	d.mu.Lock()
	for i := range d.data.Queue {
		d.data.Queue[i].Attempts = 15
	}
	d.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.workLane(ctx, false)
	}()
	defer func() {
		cancel()
		<-done
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		d.mu.Lock()
		settled := 0
		for _, j := range d.data.Queue {
			if j.Attempts == 16 {
				settled++
			}
		}
		d.mu.Unlock()
		if settled == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("both jobs did not reach their attempt")
		}
		time.Sleep(20 * time.Millisecond)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, j := range d.data.Queue {
		switch j.TargetFingerprint {
		case pinAway:
			if j.Status != "queued" || !j.networkRetryEligible || !j.Next.After(time.Now()) {
				t.Fatalf("unreachable device job: status %s eligible %v next %v", j.Status, j.networkRetryEligible, j.Next)
			}
		case pinBad:
			if j.Status != "failed" {
				t.Fatalf("refused job at the limit: status %s error %q", j.Status, j.Error)
			}
		}
	}
}

// A device coming back makes its waiting retries due now; a device that was
// already ready, or a job that was not waiting on the network, is left alone.
func TestDeviceReturningWakesWaitingRetries(t *testing.T) {
	pin := strings.Repeat("a", 64)
	future := time.Now().Add(5 * time.Minute)
	d := &daemon{dir: t.TempDir(), jobCancels: map[string]context.CancelFunc{}}
	cleanupFixtureStore(t, d)
	d.data.Queue = []Job{
		{ID: "waiting", Status: "queued", TargetFingerprint: pin, Next: future, Attempts: 20, networkRetryEligible: true},
		{ID: "plain", Status: "queued", TargetFingerprint: pin, Next: future, Attempts: 3},
		{ID: "other", Status: "queued", TargetFingerprint: strings.Repeat("b", 64), Next: future, Attempts: 3, networkRetryEligible: true},
	}
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	d.setPresence(pin, presence{})
	d.setPresence(pin, presence{ready: true, known: true, route: "127.0.0.1:1"})
	next := func(id string) time.Time {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, j := range d.data.Queue {
			if j.ID == id {
				return j.Next
			}
		}
		t.Fatalf("no job %s", id)
		return time.Time{}
	}
	if w := next("waiting"); w.After(time.Now()) {
		t.Fatalf("waiting retry still due in %v", time.Until(w))
	}
	if next("plain") != future || next("other") != future {
		t.Fatal("ineligible job was advanced")
	}
	d.mu.Lock()
	d.data.Queue[0].Next = future
	d.mu.Unlock()
	d.setPresence(pin, presence{ready: true, known: true, route: "127.0.0.1:1"})
	if next("waiting") != future {
		t.Fatal("already-ready device advanced its retry again")
	}
}

func TestOneMissedCheckDoesNotMakeADeviceAway(t *testing.T) {
	pin := strings.Repeat("a", 64)
	d := &daemon{dir: t.TempDir(), jobCancels: map[string]context.CancelFunc{}}
	cleanupFixtureStore(t, d)
	ready := presence{ready: true, known: true, route: "127.0.0.1:1"}
	miss := presence{known: true}
	d.setProbed(pin, ready)
	d.setProbed(pin, miss)
	d.setProbed(pin, miss)
	d.setProbed(pin, ready) // an answer starts the count again
	d.setProbed(pin, miss)
	d.setProbed(pin, miss)
	if !d.live.presence[pin].ready {
		t.Fatal("away too soon")
	}
	d.setProbed(pin, miss)
	if d.live.presence[pin].ready {
		t.Fatal("still ready after three misses")
	}
}
