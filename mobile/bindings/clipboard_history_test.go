package bindings

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAndroidClipboardHistoryExplicitOptInAndRemoval(t *testing.T) {
	left := Start(t.TempDir(), "127.0.0.1:0", "sender")
	defer left.Stop()
	right := Start(t.TempDir(), "127.0.0.1:0", "android")
	defer right.Stop()
	l, r := awaitStatus(t, left), awaitStatus(t, right)
	pair := func(s *Session, p map[string]string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": p["name"], "address": p["address"], "fingerprint": p["fingerprint"], "permissions": map[string]bool{"clipboard": true}})
		if _, e := s.Call("POST", "peers", string(body)); e != nil {
			t.Fatal(e)
		}
	}
	pair(left, r)
	pair(right, l)
	list := func() historyView {
		t.Helper()
		raw, e := right.ClipboardHistory()
		if e != nil {
			t.Fatal(e)
		}
		v, e := decodeHistoryView([]byte(raw))
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	offer := func(text string) {
		t.Helper()
		if _, e := left.OfferClipboardText("android", r["fingerprint"], "text", text); e != nil {
			t.Fatal(e)
		}
		p, e := right.PullClipboardPreview("sender", l["fingerprint"])
		if e != nil || p.Text() != text {
			t.Fatal("pull failed", e)
		}
	}
	if v := list(); *v.Enabled || len(v.Entries) != 0 {
		t.Fatal("history not disabled by default")
	}
	offer("never retained while history is off")
	if v := list(); *v.Enabled || len(v.Entries) != 0 {
		t.Fatal("disabled history recorded")
	}
	raw, e := right.ClipboardHistorySettings()
	var initial historySettings
	if e != nil || json.Unmarshal([]byte(raw), &initial) != nil || initial.Enabled || initial.Limit != 20 || initial.TTL != 86400 {
		t.Fatal("bad default history policy", e)
	}
	raw, e = right.SetClipboardHistorySettings(false, 20, 86400, true, 3, 3600)
	var actual historySettings
	if e != nil || json.Unmarshal([]byte(raw), &actual) != nil || actual != (historySettings{true, 3, 3600}) {
		t.Fatal("opt-in not confirmed", e)
	}
	if _, e = right.SetClipboardHistorySettings(false, 20, 86400, false, 20, 86400); e == nil {
		t.Fatal("stale settings review accepted")
	}
	text := strings.Repeat("a", 200) + "TAIL_NOT_IN_PREVIEW"
	offer(text)
	v := list()
	if !*v.Enabled || len(v.Entries) != 1 || v.Entries[0].Size != int64(len(text)) || strings.Contains(v.Entries[0].Preview, "TAIL_NOT_IN_PREVIEW") || len(v.Entries[0].Preview) != 160 {
		t.Fatal("unbounded or wrong preview")
	}
	row := v.Entries[0]
	if ok, e := right.RemoveClipboardHistory(row.ID, strings.Repeat("a", 64)); ok || e == nil {
		t.Fatal("wrong digest deleted row")
	}
	if ok, e := right.RemoveClipboardHistory("../path", row.Digest); ok || e == nil {
		t.Fatal("unconfined history delete")
	}
	if ok, e := right.RemoveClipboardHistory(row.ID, row.Digest); e != nil || !ok {
		t.Fatal("exact history delete failed", e)
	}
	if v = list(); len(v.Entries) != 0 {
		t.Fatal("record not removed")
	}
	if ok, e := right.RemoveClipboardHistory(row.ID, row.Digest); ok || e == nil {
		t.Fatal("stale deletion falsely confirmed")
	}
	offer("another saved item")
	if n, e := right.ClearClipboardHistory(); e != nil || n != 1 {
		t.Fatal("explicit clear failed", n, e)
	}
	if v = list(); !*v.Enabled || len(v.Entries) != 0 {
		t.Fatal("clear changed history policy or left records")
	}
	offer("another after clear")
	raw, e = right.SetClipboardHistorySettings(true, 3, 3600, false, 3, 3600)
	if e != nil || json.Unmarshal([]byte(raw), &actual) != nil || actual.Enabled {
		t.Fatal("disable not confirmed", e)
	}
	if v = list(); *v.Enabled || len(v.Entries) != 0 {
		t.Fatal("disabled history exposed saved records")
	}
}

func TestAndroidHistoryRejectsMalformedMetadata(t *testing.T) {
	yes, no := true, false
	row := historyEntry{ID: strings.Repeat("A", 26), Format: "text", Size: 3, Digest: strings.Repeat("a", 64), Peer: "peer", Received: time.Now(), Preview: "abc"}
	valid := historyView{Enabled: &yes, Entries: []historyEntry{row}}
	raw, _ := json.Marshal(valid)
	if _, e := decodeHistoryView(raw); e != nil {
		t.Fatal("valid view rejected", e)
	}
	for _, v := range []historyView{
		{Enabled: &no, Entries: []historyEntry{row}},
		{Enabled: &yes, Entries: []historyEntry{row, row}},
		{Enabled: &yes, Entries: nil},
	} {
		b, _ := json.Marshal(v)
		if _, e := decodeHistoryView(b); e == nil {
			t.Fatal("malformed view accepted")
		}
	}
	broken := row
	broken.Preview = strings.Repeat("a", 161)
	b, _ := json.Marshal(historyView{Enabled: &yes, Entries: []historyEntry{broken}})
	if _, e := decodeHistoryView(b); e == nil {
		t.Fatal("oversized excerpt accepted")
	}
	if _, e := decodeHistoryView([]byte(strings.Replace(string(raw), `"preview":"abc"`, `"preview":"abc","payload":"secret"`, 1))); e == nil {
		t.Fatal("unexpected payload accepted")
	}
	for _, r := range []string{`{}`, `{"deleted":-1}`, `{"deleted":1,"deleted":1}`, `{"deleted":201}`, `{"deleted":null}`, `{"deleted":1,"extra":true}`} {
		if _, ok := decodeHistoryDeleted([]byte(r)); ok {
			t.Fatal("malformed history deletion receipt accepted")
		}
	}
}
