// Package peerinfo defines the deliberately narrow, self-reported native
// protocol metadata. It cannot confer trust, permissions or reachability.
package peerinfo

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"time"
)

const MaxAdvertisementBytes = 2048

type Advertisement struct {
	Protocol string   `json:"protocol"`
	OS       string   `json:"os"`
	Type     string   `json:"device_type"`
	Features []string `json:"capabilities"`
}

type Observation struct {
	Peer         string        `json:"peer"`
	Fingerprint  string        `json:"fingerprint"`
	ObservedAt   time.Time     `json:"observed_at"`
	SelfReported bool          `json:"self_reported"`
	Info         Advertisement `json:"info"`
}

// Only these named protocol capabilities can cross this metadata boundary.
// Do not include app versions, names, local paths, configured providers or
// permissions. An older protocol schema is deliberately unsupported.
var features = []string{
	"native-file-v1", "native-text-v1", "clipboard-text-v1",
	"clipboard-png-v1", "clipboard-file-ref-v1", "native-sync-v1",
	"incoming-review-v1", "reachability-v1", "device-info-v1",
}

func Local() Advertisement {
	os := runtime.GOOS
	if !validOS(os) {
		os = "other"
	}
	return Advertisement{Protocol: "v1", OS: os, Type: "generic", Features: append([]string(nil), features...)}
}

func validOS(os string) bool {
	switch os {
	case "linux", "darwin", "windows", "android", "ios", "freebsd", "openbsd", "netbsd", "dragonfly", "other":
		return true
	default:
		return false
	}
}
func validType(t string) bool {
	switch t {
	case "generic", "desktop", "laptop", "phone", "tablet", "server", "nas", "virtual-machine", "container", "headless":
		return true
	default:
		return false
	}
}

func (a Advertisement) Valid() bool {
	if a.Protocol != "v1" || !validOS(a.OS) || !validType(a.Type) || len(a.Features) == 0 || len(a.Features) > len(features) {
		return false
	}
	seen := map[string]bool{}
	for _, f := range a.Features {
		if seen[f] {
			return false
		}
		seen[f] = true
		known := false
		for _, allowed := range features {
			if f == allowed {
				known = true
				break
			}
		}
		if !known {
			return false
		}
	}
	return seen["device-info-v1"]
}

// Decode requires exactly one bounded object with unique known field names.
// No arbitrary remote strings can be reflected to diagnostics.
func Decode(raw []byte) (Advertisement, error) {
	var a Advertisement
	invalid := errors.New("invalid peer device info")
	if len(raw) > MaxAdvertisementBytes {
		return a, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return a, invalid
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		k, ok := tok.(string)
		if err != nil || !ok || seen[k] {
			return Advertisement{}, invalid
		}
		seen[k] = true
		var dst any
		switch k {
		case "protocol":
			dst = &a.Protocol
		case "os":
			dst = &a.OS
		case "device_type":
			dst = &a.Type
		case "capabilities":
			dst = &a.Features
		default:
			return Advertisement{}, invalid
		}
		if dec.Decode(dst) != nil {
			return Advertisement{}, invalid
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') || dec.Decode(new(any)) != io.EOF || len(seen) != 4 || !a.Valid() {
		return Advertisement{}, invalid
	}
	return a, nil
}
