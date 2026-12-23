package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestWriteVersion(t *testing.T) {
	var out bytes.Buffer
	if err := writeVersion(&out, false); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), releaseVersion+"\n"; got != want {
		t.Fatalf("text version = %q; want %q", got, want)
	}
	out.Reset()
	if err := writeVersion(&out, true); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["version"] != releaseVersion {
		t.Fatalf("JSON version = %#v; want %q", got, releaseVersion)
	}
}
