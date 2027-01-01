// Package paircard encodes user-visible pairing details; it never grants trust.
package paircard

import (
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxCard   = 1024
	MaxOthers = 6
)

type Card struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	Fingerprint string `json:"fingerprint"`
}

// Extra holds hints for finding the device. They are untrusted.
type Extra struct {
	Others []string // further addresses it listens on
	Wifi   string   // "name:password" of the direct link it keeps open for this card
}

var wifiLink = regexp.MustCompile(`^DIRECT-[0-9A-Za-z-]{2,25}:[0-9A-Za-z]{8,63}$`)

func checked(c Card) (Card, error) {
	if c.Name == "" || len(c.Name) > 100 || !utf8.ValidString(c.Name) || strings.TrimSpace(c.Name) != c.Name {
		return Card{}, errors.New("invalid peer name")
	}
	for _, ch := range c.Name {
		if unicode.IsControl(ch) || unicode.In(ch, unicode.Cf, unicode.Zl, unicode.Zp) {
			return Card{}, errors.New("invalid peer label")
		}
	}
	raw, e := hex.DecodeString(c.Fingerprint)
	if e != nil || len(raw) != 32 {
		return Card{}, errors.New("expected full 64-character certificate fingerprint")
	}
	c.Fingerprint = hex.EncodeToString(raw)
	host, port, e := net.SplitHostPort(c.Address)
	n, ne := strconv.Atoi(port)
	if e != nil || ne != nil || n < 1 || n > 65535 || host == "" || len(host) > 253 {
		return Card{}, errors.New("expected an explicit hostname or IP and port")
	}
	if ip, e := netip.ParseAddr(host); e == nil {
		if ip.IsUnspecified() || ip.IsMulticast() || ip.Zone() != "" {
			return Card{}, errors.New("select a reachable unicast address")
		}
		host = ip.String()
	} else {
		labels := strings.Split(strings.TrimSuffix(host, "."), ".")
		for _, l := range labels {
			if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
				return Card{}, errors.New("invalid DNS name")
			}
			for _, ch := range l {
				if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-') {
					return Card{}, errors.New("invalid DNS name")
				}
			}
		}
	}
	c.Address = net.JoinHostPort(host, strconv.Itoa(n))
	return c, nil
}

func Encode(c Card) (string, error) { return EncodeAll(c, Extra{}) }

// EncodeAll adds hints. Versions before 1.10 refuse a card that has any, so use
// it only where they are needed.
func EncodeAll(c Card, x Extra) (string, error) {
	c, e := checked(c)
	if e != nil {
		return "", e
	}
	q := url.Values{"v": {"1"}, "name": {c.Name}, "addr": {c.Address}, "sha256": {c.Fingerprint}}
	if len(x.Others) > 0 {
		q.Set("alt", strings.Join(x.Others, ","))
	}
	if x.Wifi != "" {
		q.Set("wifi", x.Wifi)
	}
	u := url.URL{Scheme: "deviceshare", Host: "pair", RawQuery: q.Encode()}
	if _, _, e := ParseAll(u.String()); e != nil {
		return "", e
	}
	return u.String(), nil
}

// Parse reads the identity and first address of a card.
func Parse(text string) (Card, error) {
	c, _, e := ParseAll(text)
	return c, e
}

// ParseAll also returns the hints.
func ParseAll(text string) (Card, Extra, error) {
	if len(text) > MaxCard {
		return Card{}, Extra{}, errors.New("pairing card too long")
	}
	u, e := url.Parse(strings.TrimSpace(text))
	if e != nil || u.Scheme != "deviceshare" || u.Host != "pair" || u.Path != "" || u.RawPath != "" || u.Opaque != "" || u.User != nil || u.Fragment != "" {
		return Card{}, Extra{}, errors.New("not a device pairing card")
	}
	vs, e := url.ParseQuery(u.RawQuery)
	want := 4
	for _, key := range []string{"alt", "wifi"} {
		if len(vs[key]) == 1 {
			want++
		}
	}
	if e != nil || len(vs) != want {
		return Card{}, Extra{}, errors.New("invalid card fields")
	}
	for _, key := range []string{"v", "name", "addr", "sha256"} {
		if len(vs[key]) != 1 {
			return Card{}, Extra{}, errors.New("missing or repeated card field")
		}
	}
	if vs.Get("v") != "1" {
		return Card{}, Extra{}, errors.New("unsupported card version")
	}
	c, e := checked(Card{vs.Get("name"), vs.Get("addr"), vs.Get("sha256")})
	if e != nil {
		return c, Extra{}, e
	}
	x := Extra{Wifi: vs.Get("wifi")}
	if vs.Has("wifi") && !wifiLink.MatchString(x.Wifi) {
		return Card{}, Extra{}, errors.New("invalid direct link")
	}
	if !vs.Has("alt") {
		return c, x, nil
	}
	if x.Others = strings.Split(vs.Get("alt"), ","); len(x.Others) > MaxOthers {
		return Card{}, Extra{}, errors.New("too many addresses")
	}
	for _, a := range x.Others {
		if ap, e := netip.ParseAddrPort(a); e != nil || ap.Port() == 0 || ap.Addr().Zone() != "" || ap.Addr().IsUnspecified() || ap.Addr().IsMulticast() {
			return Card{}, Extra{}, errors.New("invalid address")
		}
	}
	return c, x, nil
}

func PNG(c Card) ([]byte, error) { return PNGAll(c, Extra{}) }

// PNGAll draws the card with its hints.
func PNGAll(c Card, x Extra) ([]byte, error) {
	content, e := EncodeAll(c, x)
	if e != nil {
		return nil, e
	}
	return alignedQRPNG(content)
}
