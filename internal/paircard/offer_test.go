package paircard

import (
	"bytes"
	"image/png"
	"net/url"
	"strings"
	"testing"
	"time"
)

func testOfferCard() OfferCard {
	return OfferCard{
		Identity:  Card{"Office • laptop", "[fd00::1234]:41999", strings.Repeat("ab", 32)},
		Code:      "2345A-BCDEF",
		ExpiresAt: time.Unix(2_000_000_000, 0).UTC(),
	}
}

func TestOfferCardRoundTripAndVersionIsolation(t *testing.T) {
	test := testOfferCard()
	wire, err := EncodeOffer(test)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseOffer("\n" + wire + "\n")
	if err != nil || got != test {
		t.Fatalf("v2 round trip failed: %v", err)
	}
	if _, err := Parse(wire); err == nil {
		t.Fatal("v1 parser accepted a temporary offer as an identity card")
	}
	v1, err := Encode(test.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Parse(v1); err != nil || got != test.Identity {
		t.Fatalf("v1 round trip failed: %v", err)
	}
	if _, err := ParseOffer(v1); err == nil {
		t.Fatal("v2 parser accepted a v1 card")
	}
	image, err := OfferPNG(test)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(image))
	if err != nil || decoded.Bounds().Dx() > qrMaxSize || decoded.Bounds().Dy() != decoded.Bounds().Dx() {
		t.Fatalf("invalid offer PNG: %v", err)
	}
}

func TestOfferCardRejectsInvalidFieldsWithoutEcho(t *testing.T) {
	test := testOfferCard()
	wire, err := EncodeOffer(test)
	if err != nil {
		t.Fatal(err)
	}
	patch := func(k, value string) string {
		u, _ := url.Parse(wire)
		fields := u.Query()
		fields.Set(k, value)
		u.RawQuery = fields.Encode()
		return u.String()
	}
	for name, value := range map[string]string{
		"scheme":         strings.Replace(wire, "deviceshare:", "https:", 1),
		"user":           strings.Replace(wire, "//pair", "//user@pair", 1),
		"empty fragment": wire + "#", "duplicate": wire + "&code=2345A-BCDEF",
		"unknown": wire + "&extra=1", "bad escape": wire + "%xx",
		"missing": strings.Replace(wire, "&code="+test.Code, "", 1),
		"version": patch("v", "3"), "oversized": strings.Repeat(" ", MaxCard) + wire,
		"zero expiry": patch("exp", "0"), "leading zero": patch("exp", "02000000000"),
		"overflow": patch("exp", "999999999999999999999999999"),
		"code":     patch("code", "2345A-BCD0F"), "truncated code": patch("code", "2345A-BCDE"),
		"wildcard": patch("addr", "0.0.0.0:99"), "mapped wildcard": patch("addr", "[::ffff:0.0.0.0]:99"),
		"mapped multicast": patch("addr", "[::ffff:224.0.0.1]:99"), "broadcast": patch("addr", "255.255.255.255:99"),
		"port": patch("addr", "example.test:0"), "fingerprint": patch("sha256", "ab"),
		"label": patch("name", "reversed\u202e"),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ParseOffer(value)
			if err == nil || got != (OfferCard{}) {
				t.Fatal("malformed offer returned data")
			}
			if strings.Contains(err.Error(), test.Code) {
				t.Fatal("validation error leaked the code")
			}
		})
	}
	test.Code = "bad code"
	if _, err := EncodeOffer(test); err == nil {
		t.Fatal("encoded an invalid code")
	}
}

func FuzzParseOffer(f *testing.F) {
	offer := testOfferCard()
	wire, _ := EncodeOffer(offer)
	v1, _ := Encode(offer.Identity)
	for _, s := range []string{wire, v1, wire + "&v=2", "", "deviceshare://pair?%00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		parsed, err := ParseOffer(raw)
		if err != nil {
			return
		}
		if _, err := Parse(raw); err == nil {
			t.Fatal("v1 and v2 accepted the same input")
		}
		canonical, err := EncodeOffer(parsed)
		if err != nil || len(canonical) > MaxCard {
			t.Fatal("accepted offer cannot be canonically encoded")
		}
		if again, err := ParseOffer(canonical); err != nil || again != parsed {
			t.Fatal("canonical encode changed validated fields")
		}
	})
}
