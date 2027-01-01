package paircard

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
)

func TestRoundTripAndPNG(t *testing.T) {
	c := Card{"Office • laptop", "[fd00::1234]:41999", strings.Repeat("ab", 32)}
	wire, e := Encode(c)
	if e != nil {
		t.Fatal(e)
	}
	got, e := Parse(wire)
	if e != nil || got != c {
		t.Fatalf("decoded = %#v, %v", got, e)
	}
	p, e := PNG(c)
	if e != nil {
		t.Fatal(e)
	}
	i, e := png.Decode(bytes.NewReader(p))
	if e != nil || i.Bounds().Dx() > qrMaxSize {
		t.Fatalf("PNG: %v", e)
	}
}
func TestCardWithMoreAddresses(t *testing.T) {
	c := Card{"Phone", "192.168.1.5:47101", strings.Repeat("ab", 32)}
	wire, err := EncodeAll(c, Extra{Others: []string{"100.64.0.9:47101"}, Wifi: "DIRECT-ab-MeDrop:abcdefgh12345678"})
	if err != nil {
		t.Fatal(err)
	}
	got, x, err := ParseAll(wire)
	if err != nil || got != c || len(x.Others) != 1 || x.Others[0] != "100.64.0.9:47101" || x.Wifi != "DIRECT-ab-MeDrop:abcdefgh12345678" {
		t.Fatalf("%v %v %v", got, x, err)
	}
	for _, bad := range []string{"host:1", "0.0.0.0:1", "1.2.3.4:0", ""} {
		if _, err := EncodeAll(c, Extra{Others: []string{bad}}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"Home:password1", "DIRECT-ab:short", "DIRECT-ab;T:nopass:abcdefgh"} {
		if _, err := EncodeAll(c, Extra{Wifi: bad}); err == nil {
			t.Errorf("accepted link %q", bad)
		}
	}
	if _, err := EncodeAll(c, Extra{Others: make([]string, MaxOthers+1)}); err == nil {
		t.Error("accepted too many")
	}
}

func TestUnsafeCardsFail(t *testing.T) {
	c := Card{"Local peer", "192.168.1.20:49100", strings.Repeat("ab", 32)}
	good, _ := Encode(c)
	for _, text := range []string{strings.Replace(good, "deviceshare", "https", 1), good + "&name=other", good + "#other", strings.Replace(good, "v=1", "v=2", 1), strings.Repeat("x", MaxCard+1)} {
		if _, e := Parse(text); e == nil {
			t.Fatal("accepted malformed input")
		}
	}
	c.Address = "0.0.0.0:99"
	if _, e := Encode(c); e == nil {
		t.Fatal("accepted wildcard")
	}
	c.Address = "host:443"
	c.Name = "name\u202E"
	if _, e := Encode(c); e == nil {
		t.Fatal("accepted bidi controls")
	}
}
