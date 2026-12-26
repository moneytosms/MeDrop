package guest

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strconv"
)

// Every message is nonce(12) | AES-128-GCM(length(4) | JSON head | bytes).
// The extra data names the direction, and for a reply the request it answers,
// so nothing can be turned around or played back as something else.
const (
	keySize     = 16
	nonceSize   = 12
	requestAAD  = "medrop guest 1 request"
	replyAADFor = "medrop guest 1 reply "
)

func replyAAD(client string, seq uint64) string {
	return replyAADFor + client + " " + strconv.FormatUint(seq, 10)
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != keySize {
		return nil, errors.New("invalid key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func seal(aead cipher.AEAD, aad string, head any, body []byte) ([]byte, error) {
	raw, err := json.Marshal(head)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, 4, 4+len(raw)+len(body))
	binary.BigEndian.PutUint32(plain, uint32(len(raw)))
	plain = append(append(plain, raw...), body...)
	nonce := make([]byte, nonceSize, nonceSize+len(plain)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, []byte(aad)), nil
}

func open(aead cipher.AEAD, aad string, message []byte, head any) ([]byte, error) {
	if len(message) < nonceSize+aead.Overhead()+4 {
		return nil, errors.New("short message")
	}
	plain, err := aead.Open(nil, message[:nonceSize], message[nonceSize:], []byte(aad))
	if err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(plain)
	if uint64(n) > uint64(len(plain)-4) {
		return nil, errors.New("invalid message")
	}
	if err := json.Unmarshal(plain[4:4+n], head); err != nil {
		return nil, err
	}
	return plain[4+n:], nil
}

var fragment = base64.RawURLEncoding

// Client speaks to an open page the way the browser does. Tests use it.
type Client struct {
	aead cipher.AEAD
	id   string
	seq  uint64
}

// NewClient takes the part of the link after "#". id names one browser.
func NewClient(code, id string) (*Client, error) {
	key, err := fragment.DecodeString(code)
	if err != nil {
		return nil, err
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return &Client{aead: aead, id: id}, nil
}

// Seal builds the next request body.
func (c *Client) Seal(q Request, body []byte) ([]byte, error) {
	c.seq++
	q.Client, q.Seq = c.id, c.seq
	return seal(c.aead, requestAAD, q, body)
}

// Open reads the reply to the last request.
func (c *Client) Open(message []byte) (Reply, []byte, error) {
	var r Reply
	body, err := open(c.aead, replyAAD(c.id, c.seq), message, &r)
	return r, body, err
}
