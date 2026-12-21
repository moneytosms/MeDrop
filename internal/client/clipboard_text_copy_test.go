package client

import (
	"encoding/json"
	"strings"
	"testing"

	"deviceshare/internal/clipboard"
)

func TestDecodeClipboardTextForCopy(t *testing.T) {
	for _, sample := range []struct{ format, text string }{
		{"", "line one\nline two"}, {"text", "ordinary text"},
		{"html", "<b>source</b>"}, {"url", "https://example.test/save"},
	} {
		meta, err := clipboard.Describe(sample.format, sample.text)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(struct {
			Text string `json:"text"`
			clipboard.Metadata
		}{sample.text, meta})
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := decodeClipboardTextForCopy(wire); !ok || got != sample.text {
			t.Fatalf("format %q: exact literal text not accepted", sample.format)
		}
	}
	for _, wire := range []string{
		`null`, `{}`, `{"text":null}`, `{"text":"ok","text":"replacement"}`,
		`{"text":"ok","format":"text","size":2,"digest":"invalid"}`,
		`{"text":"ok","format":"","size":0,"digest":""}`,
		`{"text":"ok","png":"aW1hZ2U="}`, `{"text":"ok","file_ref":null}`,
		`{"Text":"ok"}`, `{"text":"ok"}{}`, `{"text":"has\u0000NUL"}`,
		`{"text":"` + strings.Repeat("x", clipboard.MaxTextBytes+1) + `"}`,
	} {
		if _, ok := decodeClipboardTextForCopy([]byte(wire)); ok {
			t.Fatalf("accepted malformed clipboard payload, len=%d", len(wire))
		}
	}
}
