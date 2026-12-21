package paircard

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

var meshClaimRange = netip.MustParsePrefix("100.64.0.0/10")

// RemoteOfferCard is an untrusted v3 pairing offer. Address in Identity is the
// durable transfer address; ClaimAddress is only for a separately authorized,
// temporary pairing listener. Encoding or parsing neither contacts the device
// nor grants trust. Never persist or log Code.
type RemoteOfferCard struct {
	Identity     Card
	ClaimAddress string
	Code         string
	ExpiresAt    time.Time
}

func normalizeClaimAddress(address, transferAddress string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", errors.New("expected an explicit private claim IP and port")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return "", errors.New("claim address must use a private IP literal without an interface zone")
	}
	ip = ip.Unmap()
	if !ip.IsPrivate() && !meshClaimRange.Contains(ip) {
		return "", errors.New("claim address must be an RFC 1918, IPv6 ULA or shared mesh IPv4 address")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", errors.New("invalid claim port")
	}
	_, transferPort, _ := net.SplitHostPort(transferAddress) // validated by checkedOffer
	if port == transferPort {
		return "", errors.New("claim port must differ from the transfer port")
	}
	return net.JoinHostPort(ip.String(), port), nil
}

func checkedRemoteOffer(c RemoteOfferCard) (RemoteOfferCard, error) {
	checked, err := checkedOffer(OfferCard{
		Identity: c.Identity, Code: c.Code, ExpiresAt: c.ExpiresAt,
	})
	if err != nil {
		return RemoteOfferCard{}, err
	}
	claim, err := normalizeClaimAddress(c.ClaimAddress, checked.Identity.Address)
	if err != nil {
		return RemoteOfferCard{}, err
	}
	return RemoteOfferCard{Identity: checked.Identity, ClaimAddress: claim, Code: checked.Code, ExpiresAt: checked.ExpiresAt}, nil
}

// EncodeRemoteOffer serializes v3 without changing v1 identity cards or v2
// local-only offers. Incompatible readers must reject the new version.
func EncodeRemoteOffer(c RemoteOfferCard) (string, error) {
	c, err := checkedRemoteOffer(c)
	if err != nil {
		return "", err
	}
	return encodeCheckedRemoteOffer(c)
}

func encodeCheckedRemoteOffer(c RemoteOfferCard) (string, error) {
	u := url.URL{Scheme: "deviceshare", Host: "pair", RawQuery: url.Values{
		"v": {"3"}, "name": {c.Identity.Name}, "addr": {c.Identity.Address},
		"sha256": {c.Identity.Fingerprint}, "code": {c.Code},
		"exp": {strconv.FormatInt(c.ExpiresAt.Unix(), 10)}, "claim_addr": {c.ClaimAddress},
	}.Encode()}
	wire := u.String()
	if len(wire) > MaxCard {
		return "", errors.New("remote pairing offer card too long")
	}
	return wire, nil
}

// ParseRemoteOffer validates an untrusted v3 card offline. The issuer alone
// enforces the displayed expiry and consumes the code; neither action grants
// trust. The caller must obtain explicit authorization to contact ClaimAddress.
func ParseRemoteOffer(text string) (RemoteOfferCard, error) {
	if len(text) > MaxCard {
		return RemoteOfferCard{}, errors.New("remote pairing offer card too long")
	}
	text = strings.TrimSpace(text)
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "deviceshare" || u.Host != "pair" || u.Path != "" ||
		u.RawPath != "" || u.Opaque != "" || u.User != nil || strings.Contains(text, "#") {
		return RemoteOfferCard{}, errors.New("not a remote pairing offer card")
	}
	keys := [...]string{"v", "name", "addr", "sha256", "code", "exp", "claim_addr"}
	fields, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(fields) != len(keys) || strings.Count(u.RawQuery, "&") != len(keys)-1 {
		return RemoteOfferCard{}, errors.New("invalid remote pairing offer fields")
	}
	for _, key := range keys {
		if len(fields[key]) != 1 {
			return RemoteOfferCard{}, errors.New("missing or repeated remote pairing offer field")
		}
	}
	if fields.Get("v") != "3" {
		return RemoteOfferCard{}, errors.New("unsupported remote pairing offer version")
	}
	rawExpiry := fields.Get("exp")
	expiry, err := strconv.ParseInt(rawExpiry, 10, 64)
	if err != nil || expiry <= 0 || expiry > maxOfferExpiry || strconv.FormatInt(expiry, 10) != rawExpiry {
		return RemoteOfferCard{}, errors.New("invalid remote pairing offer expiry")
	}
	c, err := checkedRemoteOffer(RemoteOfferCard{
		Identity:     Card{Name: fields.Get("name"), Address: fields.Get("addr"), Fingerprint: fields.Get("sha256")},
		ClaimAddress: fields.Get("claim_addr"),
		Code:         fields.Get("code"),
		ExpiresAt:    time.Unix(expiry, 0).UTC(),
	})
	if err != nil {
		return RemoteOfferCard{}, err
	}
	if _, err := encodeCheckedRemoteOffer(c); err != nil {
		return RemoteOfferCard{}, err
	}
	return c, nil
}

// RemoteOfferPNG encodes the same canonical private card as the text form.
// Callers must show it only for a live, explicitly authorized offer.
func RemoteOfferPNG(offer RemoteOfferCard) ([]byte, error) {
	card, err := EncodeRemoteOffer(offer)
	if err != nil {
		return nil, err
	}
	return qrcode.Encode(card, qrcode.Medium, 384)
}
