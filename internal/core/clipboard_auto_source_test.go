package core

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestExplicitClipboardSourcePaired(t *testing.T) {
	a, b := startDaemonPair(t)
	patch := func(d *testDaemon, fields map[string]any) {
		t.Helper()
		post(t, d, "/v1/config", map[string]any{"clipboard": fields}, 200)
	}
	action := func(d *testDaemon, act string) {
		t.Helper()
		post(t, d, clipboardAutoPath, map[string]string{"action": act}, 200)
	}
	selectTarget := func(from, to *testDaemon) {
		t.Helper()
		post(t, from, clipboardAutoPath, map[string]string{"action": "select", "peer": to.status.Name, "fingerprint": to.status.Fingerprint}, 200)
		patch(from, map[string]any{"auto_sync": true, "max_payload_bytes": 128})
		action(from, "resume")
	}
	prepare := func(from, to *testDaemon, want int) string {
		t.Helper()
		data := post(t, from, clipboardSourcePath, map[string]string{"action": "prepare", "peer": to.status.Name, "fingerprint": to.status.Fingerprint}, want)
		if want != 200 {
			return ""
		}
		var v struct {
			State, Ticket string
			MaxBytes      int `json:"max_bytes"`
			Expires       time.Time
		}
		if json.Unmarshal(data, &v) != nil || v.State != "ready" || !validClipboardAutoPin(v.Ticket) || v.MaxBytes != 128 || !time.Now().Before(v.Expires) {
			t.Fatal("invalid explicit source preparation")
		}
		return v.Ticket
	}
	offer := func(d *testDaemon, ticket, text string, want int, state string) {
		t.Helper()
		data := post(t, d, clipboardSourcePath, map[string]string{"action": "offer", "ticket": ticket, "text": text}, want)
		if want == 200 {
			var receipt struct {
				State   string
				OfferID string `json:"offer_id"`
			}
			if json.Unmarshal(data, &receipt) != nil || receipt.State != state || (receipt.OfferID != "") != (state == "offered") || strings.Contains(string(data), ticket) || strings.Contains(string(data), text) {
				t.Fatal("invalid or leaky source receipt")
			}
		}
	}
	pull := func(from, to *testDaemon, status int, expected string) {
		t.Helper()
		data := post(t, from, "/v1/clipboard/pull", map[string]string{"peer": to.status.Name}, status)
		if status == 200 {
			var reply clipboardReply
			if json.Unmarshal(data, &reply) != nil || reply.Text != expected || reply.Format != "text" || !reply.Metadata.Verify(reply.Text) {
				t.Fatal("wrong paired offer content")
			}
		}
	}
	if code, _ := callControl(&testDaemon{addr: a.addr}, http.MethodPost, clipboardSourcePath, []byte(`{"action":"prepare"}`)); code != 403 {
		t.Fatal("unauthenticated explicit source accepted")
	}
	prepare(a, b, 409) // Off by default, no target.
	selectTarget(a, b)
	selectTarget(b, a)
	post(t, a, clipboardSourcePath, map[string]string{"action": "prepare", "peer": "B", "fingerprint": strings.Repeat("f", 64)}, 409)
	patch(a, map[string]any{"excluded_apps": []string{"password tool"}})
	prepare(a, b, 409) // Unattributed source never bypasses exclusion.
	patch(a, map[string]any{"excluded_apps": []string{}})
	ticket := prepare(a, b, 200)
	prepare(a, b, 409) // Single bounded reservation.
	action(a, "pause")
	action(a, "resume")
	offer(a, ticket, "old consent input", 409, "")
	pull(b, a, 404, "")
	offer(a, prepare(a, b, 200), "token=syntheticSECRET", 200, "skipped")
	pull(b, a, 404, "")
	offer(a, prepare(a, b, 200), strings.Repeat("x", 129), 409, "")
	pull(b, a, 404, "")
	ticket = prepare(a, b, 200)
	post(t, a, "/v1/clipboard/offer", map[string]string{"peer": "B", "format": "text", "text": "manual fixture"}, 200)
	offer(a, ticket, "cannot overwrite manual", 409, "")
	pull(b, a, 200, "manual fixture")
	const sample = "explicit source fixture\nsecond line"
	ticket = prepare(a, b, 200)
	offer(a, ticket, sample, 200, "offered")
	offer(a, ticket, "replay", 409, "")
	prepare(a, b, 409)
	pull(b, a, 200, sample)
	pull(b, a, 404, "")
	// Echo suppression is coupled to the actual accepted local peer pull,
	// not a synthetic flag or sender-provided source-app claim.
	offer(b, prepare(b, a, 200), sample, 200, "skipped")
	pull(a, b, 404, "")
	time.Sleep(550 * time.Millisecond)
	offer(a, prepare(a, b, 200), sample, 200, "skipped")
	pull(b, a, 404, "")
	ticket = prepare(a, b, 200)
	post(t, a, clipboardSourcePath, map[string]string{"action": "discard", "ticket": strings.Repeat("a", 64)}, 409)
	post(t, a, clipboardSourcePath, map[string]string{"action": "discard", "ticket": ticket}, 200)
	offer(a, ticket, "discarded source", 409, "")
	ticket = prepare(a, b, 200)
	denied := b.status
	denied.Permissions = &Permissions{Clipboard: false}
	post(t, a, "/v1/peers", denied, 200)
	offer(a, ticket, "permission removed", 409, "")
	pull(b, a, 404, "")
}

func TestExplicitClipboardSourceStrictRequest(t *testing.T) {
	for _, bad := range []string{
		`{"action":"prepare","peer":"desk","fingerprint":"` + strings.Repeat("a", 64) + `","source_app":"editor"}`,
		`{"action":"discard","ticket":"` + strings.Repeat("a", 64) + `","ticket":"` + strings.Repeat("b", 64) + `"}`,
		`{"action":"offer","ticket":"` + strings.Repeat("a", 64) + `","text":null}`,
		`{"action":"offer","ticket":"` + strings.Repeat("a", 64) + `","text":"abc","sensitive":false}`,
		`{"action":"offer","ticket":"` + strings.Repeat("a", 64) + `","text":"` + string([]byte{0xff}) + `"}`,
		`{"action":"offer","ticket":"` + strings.Repeat("a", 64) + `","text":"abc"} {}`,
	} {
		if _, ok := decodeClipboardSourceRequest(strings.NewReader(bad)); ok {
			t.Fatal("accepted invalid source request")
		}
	}
}
