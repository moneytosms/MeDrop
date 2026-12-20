// Package paircard encodes user-visible pairing details; it never grants trust.
package paircard

import (
	"encoding/hex"
	"errors"
	"github.com/skip2/go-qrcode"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxCard = 1024

type Card struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	Fingerprint string `json:"fingerprint"`
}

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

func Encode(c Card) (string, error) {
	c, e := checked(c)
	if e != nil {
		return "", e
	}
	u := url.URL{Scheme: "deviceshare", Host: "pair", RawQuery: url.Values{
		"v": {"1"}, "name": {c.Name}, "addr": {c.Address}, "sha256": {c.Fingerprint},
	}.Encode()}
	return u.String(), nil
}

func Parse(text string) (Card, error) {
	if len(text) > MaxCard {
		return Card{}, errors.New("pairing card too long")
	}
	u, e := url.Parse(strings.TrimSpace(text))
	if e != nil || u.Scheme != "deviceshare" || u.Host != "pair" || u.Path != "" || u.RawPath != "" || u.Opaque != "" || u.User != nil || u.Fragment != "" {
		return Card{}, errors.New("not a device pairing card")
	}
	vs, e := url.ParseQuery(u.RawQuery)
	if e != nil || len(vs) != 4 {
		return Card{}, errors.New("invalid card fields")
	}
	for _, key := range []string{"v", "name", "addr", "sha256"} {
		if len(vs[key]) != 1 {
			return Card{}, errors.New("missing or repeated card field")
		}
	}
	if vs.Get("v") != "1" {
		return Card{}, errors.New("unsupported card version")
	}
	return checked(Card{vs.Get("name"), vs.Get("addr"), vs.Get("sha256")})
}

func PNG(c Card) ([]byte, error) {
	content, e := Encode(c)
	if e != nil {
		return nil, e
	}
	return qrcode.Encode(content, qrcode.Medium, 384)
}
