package client

import (
	"context"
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

func SendStream(ctx context.Context, state, peer, name string, src io.Reader) (json.RawMessage, error) {
	return sendStream(ctx, state, "send-stream", url.Values{"peer": {peer}, "name": {name}}, src, -1)
}

// SendSnapshot queues an explicitly selected bounded file against an exact
// peer fingerprint. Older daemons must reject the distinct route rather than
// silently falling back to an unpinned stream.
func SendSnapshot(ctx context.Context, state, peer, name, pin, digest string, size int64, src io.Reader) (json.RawMessage, error) {
	if size < 0 {
		return nil, errors.New("invalid snapshot size")
	}
	return sendStream(ctx, state, "send-snapshot", url.Values{"peer": {peer}, "name": {name}, "fingerprint": {pin}, "sha256": {digest}}, src, size)
}

func sendStream(ctx context.Context, state, route string, v url.Values, src io.Reader, size int64) (json.RawMessage, error) {
	addr, e := os.ReadFile(filepath.Join(state, "control.addr"))
	if e != nil {
		return nil, e
	}
	endpoint := strings.TrimSpace(string(addr))
	host, _, e := net.SplitHostPort(endpoint)
	ip := net.ParseIP(host)
	if e != nil || ip == nil || !ip.IsLoopback() {
		return nil, errors.New("refusing non-loopback stream target")
	}
	token, e := os.ReadFile(filepath.Join(state, "control.token"))
	if e != nil {
		return nil, e
	}
	// Pipe readers can block. net/http may close the request body on cancellation;
	// do not close caller-owned stdin or any source supplied by a caller here.
	var body io.ReadCloser = io.NopCloser(src)
	if size == 0 {
		body = http.NoBody
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+endpoint+"/v1/"+route+"?"+v.Encode(), body)
	if e != nil {
		return nil, e
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	c := http.Client{Timeout: 16 * time.Minute, Transport: &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 30 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := c.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if e != nil {
		return nil, e
	}
	if res.StatusCode != http.StatusAccepted {
		return nil, fmt.Errorf("daemon %s: %s", res.Status, strings.TrimSpace(string(raw)))
	}
	if !json.Valid(raw) {
		return nil, errors.New("invalid stream queue response")
	}
	return raw, nil
}
