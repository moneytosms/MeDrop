package client

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func TestSourceInboxStrictStatus(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	on := true
	pin := strings.Repeat("a", 64)
	generation := strings.Repeat("b", 64)
	meta, e := clipboard.Describe("text", "fixture")
	if e != nil {
		t.Fatal(e)
	}
	full := SourceInboxStatus{Enabled: &on, Peer: "paired", Fingerprint: pin, Format: "text", Runtime: "volatile_application_inbox", Current: &SourceInboxItem{Generation: generation, Received: now, Expires: now.Add(time.Minute), Metadata: meta}}
	good, e := json.Marshal(full)
	if e != nil {
		t.Fatal(e)
	}
	var got SourceInboxStatus
	if !decodeSourceInboxStrict(good, &got) || !got.valid() || got.Current == nil || got.Current.Generation != generation || got.Current.Metadata != meta {
		t.Fatal("valid exact status rejected")
	}
	off := `{"enabled":false,"runtime":"volatile_application_inbox"}`
	offStatus := SourceInboxStatus{}
	if !decodeSourceInboxStrict([]byte(off), &offStatus) || !offStatus.valid() {
		t.Fatal("valid disabled status rejected")
	}
	nested := string(good)
	cases := map[string][]byte{
		"exact duplicate":   []byte(`{"enabled":true,"enabled":false,"runtime":"volatile_application_inbox"}`),
		"case alias":        []byte(`{"enabled":true,"Enabled":false,"runtime":"volatile_application_inbox"}`),
		"escaped key alias": []byte(`{"enabled":true,"\u0045nabled":false,"runtime":"volatile_application_inbox"}`),
		"nested duplicate":  []byte(strings.Replace(nested, `"digest":"`+meta.Digest+`"`, `"digest":"`+meta.Digest+`","digest":"`+meta.Digest+`"`, 1)),
		"nested case alias": []byte(strings.Replace(nested, `"generation":"`+generation+`"`, `"generation":"`+generation+`","Generation":"`+generation+`"`, 1)),
		"unknown field":     []byte(`{"enabled":false,"runtime":"volatile_application_inbox","unknown":true}`),
		"trailing object":   []byte(off + `{}`),
		"trailing value":    []byte(off + `1`),
		"array":             []byte(`{"enabled":false,"runtime":"volatile_application_inbox","current":[]}`),
		"invalid UTF-8":     append([]byte(off[:len(off)-1]), 0xff, '}'),
		"oversize":          make([]byte, clipboard.MaxTextBytes*6+1025),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			var rejected SourceInboxStatus
			if decodeSourceInboxStrict(raw, &rejected) {
				t.Fatal("ambiguous or malformed status accepted")
			}
		})
	}
}

func TestSourceInboxStrictReadFoldAliases(t *testing.T) {
	// encoding/json's Unicode simple fold treats the long s as S in struct
	// field matching. The read receipt must not accept two spellings of State.
	var read struct {
		State string `json:"state"`
		Text  string `json:"text"`
	}
	if !decodeSourceInboxStrict([]byte(`{"state":"received","text":"literal"}`), &read) || read.State != "received" || read.Text != "literal" {
		t.Fatal("valid literal read rejected")
	}
	for _, raw := range []string{
		`{"state":"received","State":"unknown","text":"literal"}`,
		`{"state":"unknown","ſtate":"received","text":"literal"}`,
		`{"state":"received","text":"original","TEXT":"replacement"}`,
	} {
		var rejected struct {
			State string `json:"state"`
			Text  string `json:"text"`
		}
		if decodeSourceInboxStrict([]byte(raw), &rejected) {
			t.Fatal("case-ambiguous read accepted")
		}
	}
}
