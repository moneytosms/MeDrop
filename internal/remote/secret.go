package remote

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// Secret belongs to one pair of devices. Everything a server gets to see is
// derived from it, so it never leaves the two devices.
type Secret [32]byte

const (
	plainSize = 1200 // every message is padded to this
	nonceSize = 12
	wireSize  = nonceSize + plainSize + 16

	// How far two clocks may be apart. Messages are remembered for longer than
	// they are accepted, so one cannot be used twice.
	maxSkew = 15 * time.Minute

	maxCandidates = 12
)

// message is what two paired devices tell each other to connect.
type message struct {
	Kind    string   `json:"k"` // offer, answer or hello
	At      int64    `json:"t"` // milliseconds
	Session string   `json:"s,omitempty"`
	Ufrag   string   `json:"u,omitempty"`
	Pwd     string   `json:"p,omitempty"`
	Addrs   []string `json:"a,omitempty"` // h or s, then an address and port
}

// derive gives each purpose, direction and day a key of its own.
func derive(s Secret, purpose, from, to string, day int64) []byte {
	key, err := hkdf.Key(sha256.New, s[:], nil, "device-share remote 1\x00"+purpose+"\x00"+from+"\x00"+to+"\x00"+strconv.FormatInt(day, 10), 32)
	if err != nil {
		panic(err) // only for an impossible key length
	}
	return key
}

func dayOf(t time.Time) int64 { return t.Unix() / 86400 }

// topicFor is the label servers sort messages by: random to anyone else, and
// different every day and in each direction.
func topicFor(s Secret, from, to string, day int64) string {
	return hex.EncodeToString(derive(s, "topic", from, to, day))
}

func sealer(s Secret, from, to string, day int64) cipher.AEAD {
	block, err := aes.NewCipher(derive(s, "seal", from, to, day))
	if err != nil {
		panic(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return aead
}

// seal returns a message as text of one fixed length.
func seal(s Secret, from, to string, day int64, m message) (string, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	if len(raw) > plainSize-2 {
		return "", errors.New("introduction too long")
	}
	plain := make([]byte, plainSize)
	binary.BigEndian.PutUint16(plain, uint16(len(raw)))
	copy(plain[2:], raw)
	out := make([]byte, nonceSize, wireSize)
	_, _ = rand.Read(out) // never returns an error
	return base64.StdEncoding.EncodeToString(sealer(s, from, to, day).Seal(out, out, plain, nil)), nil
}

var errMessage = errors.New("not a message for this device")

// open accepts only what seal made for the same pair, direction and day.
func open(s Secret, from, to string, day int64, text string) (m message, nonce [nonceSize]byte, err error) {
	if len(text) != base64.StdEncoding.EncodedLen(wireSize) {
		return m, nonce, errMessage
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(text)
	if err != nil || len(raw) != wireSize {
		return m, nonce, errMessage
	}
	nonce = [nonceSize]byte(raw[:nonceSize])
	plain, err := sealer(s, from, to, day).Open(nil, nonce[:], raw[nonceSize:], nil)
	if err != nil {
		return m, nonce, errMessage
	}
	n := int(binary.BigEndian.Uint16(plain))
	if n > plainSize-2 || json.Unmarshal(plain[2:2+n], &m) != nil {
		return m, nonce, errMessage
	}
	if len(m.Session) > 64 || len(m.Ufrag) > 256 || len(m.Pwd) > 256 || len(m.Addrs) > maxCandidates {
		return m, nonce, errMessage
	}
	return m, nonce, nil
}
