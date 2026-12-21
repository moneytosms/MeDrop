package paircard

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func exampleRemoteOffer(claim string) RemoteOfferCard {
	return RemoteOfferCard{
		Identity:     Card{Name: "My laptop", Address: "peer.local:4321", Fingerprint: strings.Repeat("ab", 32)},
		ClaimAddress: claim,
		Code:         "23456-ABCDE",
		ExpiresAt:    time.Unix(1900000000, 0).UTC(),
	}
}

func TestRemoteOfferRoundTripAndVersionSeparation(t *testing.T) {
	for _, address := range []string{"10.11.12.13:6543", "100.70.3.4:3456", "[fd12:3456::f00d]:5432"} {
		input := exampleRemoteOffer(address)
		wire, err := EncodeRemoteOffer(input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseRemoteOffer(wire)
		if err != nil || got != input {
			t.Fatalf("got %#v, error %v", got, err)
		}
		if got.Identity.Address == got.ClaimAddress {
			t.Fatal("temporary claim address replaced the durable transfer address")
		}
		if _, err := Parse(wire); err == nil {
			t.Fatal("v1 reader accepted v3")
		}
		if _, err := ParseOffer(wire); err == nil {
			t.Fatal("v2 reader accepted v3")
		}
		v1, err := Encode(input.Identity)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseRemoteOffer(v1); err == nil {
			t.Fatal("v3 reader accepted v1")
		}
		v2, err := EncodeOffer(OfferCard{Identity: input.Identity, Code: input.Code, ExpiresAt: input.ExpiresAt})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseRemoteOffer(v2); err == nil {
			t.Fatal("v3 reader accepted v2")
		}
	}
}

func TestRemoteOfferRejectsNonPrivateOrAmbiguousClaimAddress(t *testing.T) {
	base := exampleRemoteOffer("10.11.12.13:6543")
	wire, err := EncodeRemoteOffer(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{
		"", "localhost:6543", "peer.local:6543", "8.8.8.8:6543", "100.128.0.1:6543",
		"127.0.0.1:6543", "[::1]:6543", "[::ffff:127.0.0.1]:6543", "0.0.0.0:6543",
		"[::]:6543", "224.0.0.1:6543", "169.254.1.2:6543", "[fe80::1%eth0]:6543",
		"10.11.12.13", "10.11.12.13:0", "10.11.12.13:65536", "10.11.12.13:+6543", "10.11.12.13:06543",
		"10.11.12.13:4321",
	} {
		t.Run(address, func(t *testing.T) {
			input := base
			input.ClaimAddress = address
			if _, err := EncodeRemoteOffer(input); err == nil {
				t.Fatal("encoder accepted claim address")
			}
			invalid := editRemoteOffer(t, wire, func(q url.Values) { q.Set("claim_addr", address) })
			if _, err := ParseRemoteOffer(invalid); err == nil {
				t.Fatal("parser accepted claim address")
			}
		})
	}
}

func editRemoteOffer(t *testing.T, wire string, mutate func(url.Values)) string {
	t.Helper()
	u, err := url.Parse(wire)
	if err != nil {
		t.Fatal(err)
	}
	fields := u.Query()
	mutate(fields)
	u.RawQuery = fields.Encode()
	return u.String()
}

func TestRemoteOfferRejectsMalformedFields(t *testing.T) {
	wire, err := EncodeRemoteOffer(exampleRemoteOffer("10.11.12.13:6543"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(url.Values)
	}{
		{"missing claim address", func(q url.Values) { q.Del("claim_addr") }},
		{"duplicate claim address", func(q url.Values) { q.Add("claim_addr", "10.11.12.20:1234") }},
		{"unknown field", func(q url.Values) { q.Set("redirect", "example.invalid") }},
		{"incorrect version", func(q url.Values) { q.Set("v", "2") }},
		{"noncanonical expiry", func(q url.Values) { q.Set("exp", "+1900000000") }},
		{"negative expiry", func(q url.Values) { q.Set("exp", "-1") }},
		{"out-of-range expiry", func(q url.Values) { q.Set("exp", "253402300800") }},
		{"short code", func(q url.Values) { q.Set("code", "234") }},
		{"short pin", func(q url.Values) { q.Set("sha256", "abcd") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseRemoteOffer(editRemoteOffer(t, wire, tc.edit)); err == nil {
				t.Fatal("accepted malformed remote card")
			}
		})
	}
	for _, bad := range []string{wire + "#", wire + "&", wire + strings.Repeat("x", MaxCard), strings.Replace(wire, "pair?", "pair/claim?", 1), strings.Replace(wire, "pair?", "user@pair?", 1)} {
		if _, err := ParseRemoteOffer(bad); err == nil {
			t.Fatal("accepted malformed remote card")
		}
	}
}

func FuzzParseRemoteOffer(f *testing.F) {
	wire, err := EncodeRemoteOffer(exampleRemoteOffer("10.11.12.13:6543"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(wire)
	f.Add(wire + "&claim_addr=example.invalid")
	f.Add("https://example.invalid/")
	f.Fuzz(func(t *testing.T, wire string) {
		card, err := ParseRemoteOffer(wire)
		if err != nil {
			return
		}
		canonical, err := EncodeRemoteOffer(card)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseRemoteOffer(canonical)
		if err != nil || got != card {
			t.Fatalf("canonical round-trip failed: %v", err)
		}
	})
}
