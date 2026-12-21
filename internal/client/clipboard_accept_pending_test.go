package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"deviceshare/internal/clipboard"
)

func checkedClipboardReply(t *testing.T, format, text string) string {
	t.Helper()
	meta, err := clipboard.Describe(format, text)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(struct {
		State string `json:"state"`
		Text  string `json:"text"`
		clipboard.Metadata
	}{"accepted", text, meta})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestAcceptClipboardPendingStrictLiteral(t *testing.T) {
	for _, fixture := range []struct{ format, text string }{
		{"text", "Hello\n\x1b[31m"}, {"html", "<script>not active</script>"}, {"url", "https://example.test"},
	} {
		wire := checkedClipboardReply(t, fixture.format, fixture.text)
		if got, ok := decodeClipboardTextReply([]byte(wire), true); !ok || got != fixture.text {
			t.Fatal("verified literal text not accepted")
		}
		if _, ok := decodeClipboardTextForCopy([]byte(wire)); ok {
			t.Fatal("legacy decoder accepted checked envelope")
		}
	}
	valid := checkedClipboardReply(t, "text", "hello")
	for _, wire := range []string{
		`{"state":"unknown"}`, `{"state":"accepted","text":"hello"}`,
		`{"state":"accepted","text":"hello","format":null,"size":5,"digest":"bad"}`,
		strings.Replace(valid, `"format":"text"`, `"format":""`, 1),
		strings.Replace(valid, `"size":5`, `"size":4`, 1),
		strings.Replace(valid, `"text":"hello"`, `"text":"world"`, 1),
		strings.Replace(valid, `"text":"hello"`, `"text":"he\u0000lo"`, 1),
		strings.Replace(valid, `"format":"text"`, `"format":"png"`, 1),
		strings.Replace(valid, `"digest":"`, `"digest":"X`, 1),
		strings.Replace(valid, `"state":"accepted"`, `"state":"accepted","state":"accepted"`, 1),
		strings.Replace(valid, `"state":"accepted"`, `"State":"accepted"`, 1),
		strings.Replace(valid, `"state":"accepted"`, `"state":"unknown"`, 1),
		strings.Replace(valid, `"state":"accepted"`, `"state":"accepted","generation":"`+fixturePendingGen+`"`, 1),
		valid + "{}", valid + strings.Repeat(" ", clipboardTextReplyLimit),
	} {
		if got, ok := decodeClipboardTextReply([]byte(wire), true); ok || got != "" {
			t.Fatal("malformed accept rendered text")
		}
	}
}

func TestAcceptClipboardPendingPinnedSingleSharedAttempt(t *testing.T) {
	for _, mode := range []string{"accept first", "decline first", "concurrent"} {
		t.Run(mode, func(t *testing.T) {
			const text = "<b>literal</b>"
			acceptWire := checkedClipboardReply(t, "html", text)
			var attempts atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture-auth" || r.Method != http.MethodPost {
					t.Error("wrong method or authentication")
				}
				var request map[string]string
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["peer"] != fixturePendingPeer ||
					request["target_fingerprint"] != fixturePendingPin {
					t.Error("offer request not pinned")
				}
				switch r.URL.Path {
				case "/v1/clipboard/pending":
					if len(request) != 2 {
						t.Error("pending not metadata-only")
					}
					_, _ = fmt.Fprintf(w, `{"state":"pending","generation":%q}`, fixturePendingGen)
				case "/v1/clipboard/accept-pending", "/v1/clipboard/decline-pending":
					attempts.Add(1)
					if len(request) != 3 || request["generation"] != fixturePendingGen {
						t.Error("action not bound to checked offer generation")
					}
					if r.URL.Path == "/v1/clipboard/accept-pending" {
						_, _ = io.WriteString(w, acceptWire)
					} else {
						_, _ = io.WriteString(w, `{"state":"declined"}`)
					}
				default:
					t.Error("unexpected fallback")
				}
			}))
			defer s.Close()
			handle := CheckClipboardPendingPinned(t.Context(), clipboardPendingFixtureState(t, s), fixturePendingPeer, fixturePendingPin)
			if handle == nil || attempts.Load() != 0 {
				t.Fatal("no offer handle or unexpected action")
			}
			copied := *handle
			var accepted, declined atomic.Int32
			accept := func() {
				if got, ok := copied.AcceptText(t.Context()); ok {
					accepted.Add(1)
					if got != text {
						t.Error("incorrect literal")
					}
				} else if got != "" {
					t.Error("unconfirmed accept returned text")
				}
			}
			decline := func() {
				if handle.Decline(t.Context()) {
					declined.Add(1)
				}
			}
			switch mode {
			case "accept first":
				accept()
				decline()
				if accepted.Load() != 1 || declined.Load() != 0 {
					t.Fatal("decline followed accepted generation")
				}
			case "decline first":
				decline()
				accept()
				if declined.Load() != 1 || accepted.Load() != 0 {
					t.Fatal("accept followed declined generation")
				}
			default:
				var wg sync.WaitGroup
				for range 16 {
					wg.Go(accept)
					wg.Go(decline)
				}
				wg.Wait()
			}
			if attempts.Load() != 1 || accepted.Load()+declined.Load() != 1 {
				t.Fatal("not exactly one shared attempt and confirmation")
			}
		})
	}
}

func TestAcceptClipboardPendingStaysUnconfirmed(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{404, fixturePendingGen},
		{201, checkedClipboardReply(t, "text", "hello")},
		{200, `{"state":"unknown"}`},
		{200, `{"state":"accepted","text":"injected","generation":"` + fixturePendingGen + `"}`},
		{200, checkedClipboardReply(t, "text", "hello") + strings.Repeat(" ", clipboardTextReplyLimit)},
	} {
		var attempts atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/clipboard/accept-pending" {
				t.Error("unexpected fallback from invalid accept")
			}
			attempts.Add(1)
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		o := &PendingClipboardOffer{attempt: &pendingClipboardAttempt{state: clipboardPendingFixtureState(t, s), peer: fixturePendingPeer, pin: fixturePendingPin, generation: fixturePendingGen}}
		for range 2 {
			if got, ok := o.AcceptText(t.Context()); ok || got != "" {
				t.Error("invalid response leaked content or confirmed accept")
			}
		}
		if attempts.Load() != 1 || o.Decline(t.Context()) {
			t.Error("malformed result could be retried with same handle")
		}
		s.Close()
	}
}
