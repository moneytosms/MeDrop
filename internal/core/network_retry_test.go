package core

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNetworkRetryClassifiesOnlyConcreteDialFailures(t *testing.T) {
	wrap := func(op string, err error) error {
		return &url.Error{Op: "Head", URL: "https://fixture.invalid", Err: &net.OpError{Op: op, Net: "tcp", Err: err}}
	}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{wrap("dial", &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}), true},
		{wrap("dial", syscall.ENETUNREACH), true},
		{wrap("dial", syscall.EHOSTUNREACH), true},
		{wrap("dial", syscall.ETIMEDOUT), true},
		{wrap("read", syscall.ECONNRESET), false},
		{wrap("dial", errors.New("native outbound destination blocked by CIDR policy")), false},
		{wrap("dial", syscall.EACCES), false},
		{wrap("dial", context.Canceled), false},
		{wrap("dial", &net.DNSError{Err: "lookup failed", Name: "fixture.invalid"}), false},
		{errors.New("paired certificate mismatch"), false},
		{errors.New("source changed since queueing"), false},
		{errors.New("receiver status 403"), false},
		{nil, false},
	} {
		if networkDialFailure(tc.err) != tc.want {
			t.Errorf("%v: want %v", tc.err, tc.want)
		}
	}
}

func TestNetworkRetryDebounceStableAdditionsOnly(t *testing.T) {
	now := time.Unix(1, 0)
	var d membershipDebounce
	check := func(offset int, sample []string, err error, want bool) {
		t.Helper()
		if got := d.observe(now.Add(time.Duration(offset)*time.Second), sample, err); got != want {
			t.Fatalf("offset %d got %v want %v", offset, got, want)
		}
	}
	a := []string{"1/10.0.0.2/24"}
	b := []string{"1/10.0.0.2/24", "2/100.64.0.3/32"}
	c := []string{"2/100.64.0.3/32"}
	e := []string{"2/100.64.0.3/32", "3/fd00::5/64"}
	check(0, a, nil, false)
	check(30, a, nil, false) // Stable startup is not a wake.
	check(60, b, nil, false)
	check(90, a, nil, false) // transient addition
	check(120, b, nil, false)
	check(150, nil, errors.New("partial read"), false)
	check(180, b, nil, false)
	check(210, b, nil, true)
	check(240, c, nil, false)
	check(270, c, nil, false) // only removal
	check(300, e, nil, false)
	check(310, e, nil, false) // cooldown
	check(360, e, nil, false) // no delayed wake for suppressed observation
	check(390, b, nil, false)
	check(420, b, nil, true)
}

func TestNetworkRetryWakePreservesQueueSemantics(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	future := now.Add(3 * time.Minute)
	past := now.Add(-time.Second)
	pin := strings.Repeat("a", 64)
	d := &daemon{dir: t.TempDir(), data: db{Peers: map[string]Peer{"peer": {Name: "peer", Address: "127.0.0.1:12345", Fingerprint: pin}}}, jobCancels: map[string]context.CancelFunc{}}
	job := func(id, status string) Job {
		return Job{ID: id, Peer: "peer", TargetFingerprint: pin, Status: status, Next: future, Attempts: 5, Error: "prior dial failure", networkRetryEligible: true}
	}
	for i := 0; i < 10; i++ {
		d.data.Queue = append(d.data.Queue, job(string(rune('a'+i)), "queued"))
	}
	extras := []Job{job("paused", "paused"), job("failed", "failed"), job("cancelled", "cancelled"), job("complete", "complete"), job("expired", "queued"), job("unclassified", "queued"), job("active", "queued"), job("replaced", "queued"), job("ready", "queued")}
	extras[4].Expires = &past
	extras[5].networkRetryEligible = false
	extras[7].TargetFingerprint = strings.Repeat("b", 64)
	extras[8].Next = past
	d.data.Queue[0].Attempts = 40 // away for a long time still counts
	d.jobCancels["active"] = func() {}
	d.data.Queue = append(d.data.Queue, extras...)
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	defer d.store.Close()
	before := append([]Job(nil), d.data.Queue...)
	if n := d.advanceNetworkRetries(now); n != networkWakeLimit {
		t.Fatalf("advanced %d", n)
	}
	for i, j := range d.data.Queue {
		old := before[i]
		if i < networkWakeLimit {
			if !j.Next.Equal(now) || j.networkRetryEligible {
				t.Fatalf("did not consume wake %s", j.ID)
			}
		} else if !j.Next.Equal(old.Next) || j.networkRetryEligible != old.networkRetryEligible {
			t.Fatalf("changed ineligible %s", j.ID)
		}
		if j.Status != old.Status || j.Attempts != old.Attempts || j.Error != old.Error || j.TargetFingerprint != old.TargetFingerprint || j.Expires != old.Expires {
			t.Fatalf("queue semantics altered %s", j.ID)
		}
	}
	check, err := d.store.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(check.Queue) != len(before) || !check.Queue[0].Next.Equal(now) || check.Queue[0].networkRetryEligible {
		t.Fatal("retry advance not durable or private classification persisted")
	}
}

func TestRetryDelayCapsNetworkOnlyAt30Seconds(t *testing.T) {
	for _, tc := range []struct {
		attempts    int
		networkOnly bool
		want        time.Duration
	}{
		{1, true, 2 * time.Second},
		{2, true, 4 * time.Second},
		{3, true, 8 * time.Second},
		{4, true, 16 * time.Second},
		{5, true, 30 * time.Second},
		{8, true, 30 * time.Second},
		{12, true, 30 * time.Second},
		{1, false, 250 * time.Millisecond},
		{2, false, 4 * time.Second},
		{5, false, 32 * time.Second},
		{8, false, 256 * time.Second},
		{12, false, 256 * time.Second},
	} {
		if got := retryDelay(tc.attempts, tc.networkOnly); got != tc.want {
			t.Errorf("retryDelay(%d, %v) = %v, want %v", tc.attempts, tc.networkOnly, got, tc.want)
		}
	}
}
