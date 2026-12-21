package paircard

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
)

// OfferCodeAlphabet is the unambiguous alphabet used for the ten symbols in a
// one-time pairing code. This package validates form; it does not issue codes.
const OfferCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

const maxOfferExpiry = 253402300799 // 9999-12-31 23:59:59 UTC

// OfferCard is an untrusted v2 QR payload. A code is short-lived private data;
// do not log or persist it. Expiry is a presentation hint. Only the issuer may
// redeem the code and enforce expiry, and neither operation grants trust.
type OfferCard struct {
	Identity  Card
	Code      string
	ExpiresAt time.Time
}

func validOfferCode(code string) bool {
	if len(code) != 11 || code[5] != '-' {
		return false
	}
	for i := range len(code) {
		if i != 5 && !strings.ContainsRune(OfferCodeAlphabet, rune(code[i])) {
			return false
		}
	}
	return true
}

func checkedOffer(c OfferCard) (OfferCard, error) {
	identity, err := checked(c.Identity)
	if err != nil {
		return OfferCard{}, err
	}
	host, _, _ := net.SplitHostPort(identity.Address) // validated by checked
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.IsUnspecified() || ip.IsMulticast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			return OfferCard{}, errors.New("select a reachable unicast address")
		}
	}
	if !validOfferCode(c.Code) {
		return OfferCard{}, errors.New("invalid pairing offer code format")
	}
	seconds := c.ExpiresAt.Unix()
	if seconds <= 0 || seconds > maxOfferExpiry {
		return OfferCard{}, errors.New("invalid pairing offer expiry")
	}
	return OfferCard{Identity: identity, Code: c.Code, ExpiresAt: time.Unix(seconds, 0).UTC()}, nil
}

// EncodeOffer encodes v2 separately from the durable v1 identity-only card.
// Expiry is represented in whole UTC Unix seconds, rounded down.
func EncodeOffer(c OfferCard) (string, error) {
	c, err := checkedOffer(c)
	if err != nil {
		return "", err
	}
	return encodeCheckedOffer(c)
}

func encodeCheckedOffer(c OfferCard) (string, error) {
	u := url.URL{Scheme: "deviceshare", Host: "pair", RawQuery: url.Values{
		"v": {"2"}, "name": {c.Identity.Name}, "addr": {c.Identity.Address},
		"sha256": {c.Identity.Fingerprint}, "code": {c.Code}, "exp": {strconv.FormatInt(c.ExpiresAt.Unix(), 10)},
	}.Encode()}
	wire := u.String()
	if len(wire) > MaxCard {
		return "", errors.New("pairing offer card too long")
	}
	return wire, nil
}

// ParseOffer validates untrusted v2 cards without opening a connection or
// returning a trust decision. Parse continues to accept only v1.
func ParseOffer(text string) (OfferCard, error) {
	if len(text) > MaxCard {
		return OfferCard{}, errors.New("pairing offer card too long")
	}
	text = strings.TrimSpace(text)
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "deviceshare" || u.Host != "pair" || u.Path != "" ||
		u.RawPath != "" || u.Opaque != "" || u.User != nil || strings.Contains(text, "#") {
		return OfferCard{}, errors.New("not a device pairing offer card")
	}
	fields, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(fields) != 6 {
		return OfferCard{}, errors.New("invalid pairing offer fields")
	}
	for _, key := range []string{"v", "name", "addr", "sha256", "code", "exp"} {
		if len(fields[key]) != 1 {
			return OfferCard{}, errors.New("missing or repeated pairing offer field")
		}
	}
	if fields.Get("v") != "2" {
		return OfferCard{}, errors.New("unsupported pairing offer version")
	}
	rawExpiry := fields.Get("exp")
	expiry, err := strconv.ParseInt(rawExpiry, 10, 64)
	if err != nil || expiry <= 0 || expiry > maxOfferExpiry || strconv.FormatInt(expiry, 10) != rawExpiry {
		return OfferCard{}, errors.New("invalid pairing offer expiry")
	}
	c := OfferCard{
		Identity:  Card{fields.Get("name"), fields.Get("addr"), fields.Get("sha256")},
		Code:      fields.Get("code"),
		ExpiresAt: time.Unix(expiry, 0).UTC(),
	}
	c, err = checkedOffer(c)
	if err != nil {
		return OfferCard{}, err
	}
	// Reject inputs that cannot be safely regenerated in canonical form.
	if _, err := encodeCheckedOffer(c); err != nil {
		return OfferCard{}, err
	}
	return c, nil
}

// OfferPNG renders a v2 pairing offer locally using the existing QR encoder.
func OfferPNG(c OfferCard) ([]byte, error) {
	content, err := EncodeOffer(c)
	if err != nil {
		return nil, err
	}
	return qrcode.Encode(content, qrcode.Medium, 384)
}
