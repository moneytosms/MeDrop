package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func Call(ctx context.Context, state, method, route string, payload any) (json.RawMessage, error) {
	return callWithReplyLimit(ctx, state, method, route, payload, 8<<20)
}

func callWithReplyLimit(ctx context.Context, state, method, route string, payload any, limit int) (json.RawMessage, error) {
	result, _, _, err := callWithReplyHeaders(ctx, state, method, route, payload, limit, nil)
	return result, err
}

func callWithReplyHeaders(ctx context.Context, state, method, route string, payload any, limit int, headers http.Header) (json.RawMessage, http.Header, int, error) {
	return callWithReplyHeadersTimeout(ctx, state, method, route, payload, limit, headers, 15*time.Second)
}

// HTTPError keeps the HTTP status alongside the existing error message format.
type HTTPError struct {
	Status     int
	StatusText string
	Message    string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("daemon %s: %s", e.StatusText, e.Message)
}

func callWithReplyHeadersTimeout(ctx context.Context, state, method, route string, payload any, limit int, headers http.Header, timeout time.Duration) (json.RawMessage, http.Header, int, error) {
	addr, err := os.ReadFile(filepath.Join(state, "control.addr"))
	if err != nil {
		return nil, nil, 0, fmt.Errorf("daemon address: %w", err)
	}
	token, err := os.ReadFile(filepath.Join(state, "control.token"))
	if err != nil {
		return nil, nil, 0, fmt.Errorf("daemon token: %w", err)
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(string(addr)))
	if err != nil {
		return nil, nil, 0, err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, nil, 0, errors.New("refusing a non-loopback control address")
	}
	var b io.Reader
	if payload != nil {
		raw, e := json.Marshal(payload)
		if e != nil {
			return nil, nil, 0, e
		}
		b = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+strings.TrimSpace(string(addr))+"/v1/"+route, b)
	if err != nil {
		return nil, nil, 0, err
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	if b != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := http.Client{Timeout: timeout, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		return nil, nil, 0, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err != nil {
		return nil, nil, 0, err
	}
	if len(raw) > limit {
		return nil, nil, 0, errors.New("daemon reply over limit")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, nil, 0, &HTTPError{
			Status:     res.StatusCode,
			StatusText: res.Status,
			Message:    strings.TrimSpace(string(raw)),
		}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage("{}"), res.Header, res.StatusCode, nil
	}
	if !json.Valid(raw) {
		return nil, nil, 0, errors.New("invalid daemon response")
	}
	return raw, res.Header, res.StatusCode, nil
}
