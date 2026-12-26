package bindings

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"deviceshare/internal/clipboard"
)

// The clipboard shared between the person's own devices. Android lets an app
// read and write the clipboard only while it is open, so the app does both:
// it takes the newest copy when the person taps, and shares its own on open or
// on a tap. It must not share a clip Android marks as sensitive, and on open
// only one copied in the last two minutes, or an old one replaces newer ones.

const sharedClipboardReplyLimit = 12 << 20

func (s *Session) sharedClipboard(method, operation string, body any) (string, error) {
	payload := ""
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return "", err
		}
		payload = string(raw)
	}
	data, err := s.callResponse(s.ctx, method, "clipboard/shared"+operation, payload, sharedClipboardReplyLimit, 8*time.Second)
	return string(data), err
}

// SharedClipboard returns {"on","last":{"from","at","kind"}}.
func (s *Session) SharedClipboard() (string, error) {
	return s.sharedClipboard(http.MethodGet, "", nil)
}

// SetSharedClipboard turns sharing on or off and returns the same.
func (s *Session) SetSharedClipboard(on bool) (string, error) {
	return s.sharedClipboard(http.MethodPost, "", map[string]bool{"on": on})
}

// ShareClipboardText sends what was copied on this phone to the other devices.
func (s *Session) ShareClipboardText(text string) error {
	if len(text) > clipboard.SharedTextLimit {
		return errors.New("too large to share")
	}
	_, err := s.sharedClipboard(http.MethodPost, "/copy", map[string]any{"kind": "text", "text": text})
	return err
}

// ShareClipboardPicture does the same for a PNG picture.
func (s *Session) ShareClipboardPicture(png []byte) error {
	if len(png) > clipboard.SharedPictureLimit {
		return errors.New("too large to share")
	}
	_, err := s.sharedClipboard(http.MethodPost, "/copy", map[string]any{"kind": "picture", "picture": png})
	return err
}

// TakeSharedClipboard asks the other devices and returns the newest copy from
// one: {"on","n","from","kind","text","picture"}. kind is "text", "link" or
// "picture" (base64 PNG), and absent when there is nothing. It writes nothing
// to the phone's clipboard.
func (s *Session) TakeSharedClipboard() (string, error) {
	return s.sharedClipboard(http.MethodPost, "/take", nil)
}
