package bindings

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	pictureMaxBytes = 4 << 20
	profileTimeout  = 8 * time.Second
)

func (s *Session) callBytes(ctx context.Context, method, operation, contentType string, body []byte, limit int64, timeout time.Duration) (int, []byte, error) {
	select {
	case <-s.done:
		if s.err != nil {
			return 0, nil, s.err
		}
		return 0, nil, errors.New("session stopped")
	default:
	}
	if ctx == nil {
		ctx = s.ctx
	}
	addr, err := os.ReadFile(filepath.Join(s.state, "control.addr"))
	if err != nil {
		return 0, nil, err
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(string(addr)))
	if err != nil || host != "127.0.0.1" {
		return 0, nil, errors.New("invalid control address")
	}
	token, err := os.ReadFile(filepath.Join(s.state, "control.token"))
	if err != nil {
		return 0, nil, err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+strings.TrimSpace(string(addr))+"/v1/"+operation, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if int64(len(data)) > limit {
		return resp.StatusCode, nil, errors.New("response too large")
	}
	return resp.StatusCode, data, nil
}

func isHex64(pin string) bool {
	if len(pin) != 64 {
		return false
	}
	_, err := hex.DecodeString(pin)
	return err == nil
}

// SetSelfName changes this device's display name. An empty string resets it.
func (s *Session) SetSelfName(name string) error {
	payload, err := json.Marshal(struct {
		Name string `json:"name"`
	}{Name: name})
	if err != nil {
		return err
	}
	_, err = s.callResponse(s.ctx, http.MethodPost, "self/name", string(payload), homeReplyLimit, profileTimeout)
	return err
}

// PutSelfPicture uploads this device's picture bytes (JPEG/PNG). source must be "wallpaper" or "chosen".
func (s *Session) PutSelfPicture(data []byte, source string) error {
	if source != "wallpaper" && source != "chosen" {
		return errors.New("source must be wallpaper or chosen")
	}
	if len(data) == 0 || len(data) > pictureMaxBytes {
		return errors.New("invalid picture size")
	}
	op := "self/picture?source=" + url.QueryEscape(source)
	status, body, err := s.callBytes(s.ctx, http.MethodPut, op, "application/octet-stream", data, homeReplyLimit, profileTimeout)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("daemon status %d: %s", status, body)
	}
	return nil
}

// DeleteSelfPicture clears a user-chosen picture for this device.
func (s *Session) DeleteSelfPicture() error {
	status, body, err := s.callBytes(s.ctx, http.MethodDelete, "self/picture", "", nil, homeReplyLimit, profileTimeout)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("daemon status %d: %s", status, body)
	}
	return nil
}

// SetPictureSharing toggles whether this device sends its picture to devices marked as mine.
func (s *Session) SetPictureSharing(on bool) error {
	payload, err := json.Marshal(struct {
		On bool `json:"on"`
	}{On: on})
	if err != nil {
		return err
	}
	_, err = s.callResponse(s.ctx, http.MethodPost, "self/picture-sharing", string(payload), homeReplyLimit, profileTimeout)
	return err
}

// SetPeerLabel sets a local nickname for a paired device. An empty label resets it.
func (s *Session) SetPeerLabel(peer, pin, label string) error {
	if !isHex64(pin) || strings.TrimSpace(peer) == "" {
		return errors.New("invalid device identity")
	}
	payload, err := json.Marshal(struct {
		Peer        string `json:"peer"`
		Fingerprint string `json:"fingerprint"`
		Label       string `json:"label"`
	}{Peer: peer, Fingerprint: pin, Label: label})
	if err != nil {
		return err
	}
	_, err = s.callResponse(s.ctx, http.MethodPost, "peers/label", string(payload), homeReplyLimit, profileTimeout)
	return err
}

// PutPeerPicture uploads a user-chosen picture override for a paired device.
func (s *Session) PutPeerPicture(pin string, data []byte) error {
	if !isHex64(pin) {
		return errors.New("invalid device fingerprint")
	}
	if len(data) == 0 || len(data) > pictureMaxBytes {
		return errors.New("invalid picture size")
	}
	op := "peers/picture?fingerprint=" + url.QueryEscape(pin)
	status, body, err := s.callBytes(s.ctx, http.MethodPut, op, "application/octet-stream", data, homeReplyLimit, profileTimeout)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("daemon status %d: %s", status, body)
	}
	return nil
}

// DeletePeerPicture clears a user-chosen picture override for a paired device.
func (s *Session) DeletePeerPicture(pin string) error {
	if !isHex64(pin) {
		return errors.New("invalid device fingerprint")
	}
	op := "peers/picture?fingerprint=" + url.QueryEscape(pin)
	status, body, err := s.callBytes(s.ctx, http.MethodDelete, op, "", nil, homeReplyLimit, profileTimeout)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("daemon status %d: %s", status, body)
	}
	return nil
}

// GetPicture fetches the JPEG bytes for this device (empty pin) or a paired device.
// Returns nil without error when no picture is stored (404).
func (s *Session) GetPicture(pin string) ([]byte, error) {
	if pin != "" && !isHex64(pin) {
		return nil, errors.New("invalid device fingerprint")
	}
	op := "picture"
	if pin != "" {
		op = "picture?fingerprint=" + url.QueryEscape(pin)
	}
	status, body, err := s.callBytes(s.ctx, http.MethodGet, op, "", nil, pictureMaxBytes, profileTimeout)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, nil
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("daemon status %d: %s", status, body)
	}
	return body, nil
}

// ClearInbox hides every row in the received list. Files are never touched.
func (s *Session) ClearInbox() error {
	_, err := s.callResponse(s.ctx, http.MethodPost, "inbox/clear", "{}", homeReplyLimit, profileTimeout)
	return err
}
