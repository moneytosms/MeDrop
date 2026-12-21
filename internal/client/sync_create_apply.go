package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const MaxReviewedCreateBytes = 16 << 20

type ReviewedCreateRequest struct {
	Peer     string `json:"peer"`
	Pin      string `json:"target_fingerprint"`
	Grant    string `json:"grant"`
	Revision string `json:"grant_revision"`
	Name     string `json:"relative_path"`
	Size     int64  `json:"size_bytes"`
	Digest   string `json:"sha256"`
}

// PreparedCreate is a volatile, single-attempt handle for an exact review.
type PreparedCreate struct {
	state     string
	token     string
	resultID  string
	selection ReviewedCreateRequest
	expires   time.Time
	used      atomic.Bool
}

func (p *PreparedCreate) Expires() time.Time { return p.expires }

// ResultID returns a read-only historical lookup locator, or an empty string
// if either daemon does not offer lookup. It cannot authorize an upload.
func (p *PreparedCreate) ResultID() string { return p.resultID }

func PrepareReviewedCreate(ctx context.Context, state string, q ReviewedCreateRequest) (*PreparedCreate, error) {
	const failure = "could not prepare this reviewed create; no file was sent"
	if !validSyncCreatePin(q.Pin) || !validSyncCreatePin(q.Revision) || !validSyncCreatePin(q.Digest) ||
		q.Peer == "" || !syncCreateGrantName.MatchString(q.Grant) || q.Name == "" || q.Size < 0 || q.Size > MaxReviewedCreateBytes {
		return nil, errors.New("invalid reviewed create selection")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, headers, _, err := callWithReplyHeaders(ctx, state, http.MethodPost, "sync/prepare-create", q, 4096,
		http.Header{"X-Sync-Create-Result": {"1"}})
	var result struct {
		Peer     string    `json:"peer"`
		Pin      string    `json:"target_fingerprint"`
		Grant    string    `json:"grant"`
		Revision string    `json:"grant_revision"`
		Name     string    `json:"relative_path"`
		Size     *int64    `json:"size_bytes"`
		Digest   string    `json:"sha256"`
		Token    string    `json:"token"`
		Expires  time.Time `json:"expires_at"`
	}
	now := time.Now()
	if err != nil || !decodeReviewedCreateReply(raw, &result) || result.Peer != q.Peer || result.Pin != q.Pin ||
		result.Grant != q.Grant || result.Revision != q.Revision || result.Name != q.Name || result.Size == nil ||
		*result.Size != q.Size || result.Digest != q.Digest || !validSyncCreatePin(result.Token) ||
		!result.Expires.After(now) || result.Expires.After(now.Add(3*time.Minute)) {
		return nil, errors.New(failure)
	}
	var resultID string
	if values := headers.Values("X-Sync-Create-Result-ID"); len(values) != 0 {
		if len(values) != 1 || !validSyncCreateResultID(values[0]) {
			return nil, errors.New(failure)
		}
		resultID = values[0]
	}
	return &PreparedCreate{state: state, token: result.Token, resultID: resultID, selection: q, expires: result.Expires}, nil
}

func decodeReviewedCreateReply(raw []byte, dst any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil && d.Decode(new(any)) == io.EOF
}

// Apply attempts the exact prepared create once. The caller must not mutate
// snapshot; this method checks its exact digest before submitting any bytes.
func (p *PreparedCreate) Apply(ctx context.Context, snapshot []byte) error {
	const unknown = "could not confirm whether the file was created; check the destination before trying again"
	if ctx.Err() != nil || !time.Now().Before(p.expires) {
		return errors.New("review expired or canceled; no file was sent")
	}
	if int64(len(snapshot)) != p.selection.Size || len(snapshot) > MaxReviewedCreateBytes {
		return errors.New("reviewed byte count changed; no file was sent")
	}
	sum := sha256.Sum256(snapshot)
	if hex.EncodeToString(sum[:]) != p.selection.Digest {
		return errors.New("reviewed bytes changed; no file was sent")
	}
	addr, err := os.ReadFile(filepath.Join(p.state, "control.addr"))
	if err != nil {
		return errors.New("local daemon unavailable; no file was sent")
	}
	endpoint := strings.TrimSpace(string(addr))
	host, _, err := net.SplitHostPort(endpoint)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return errors.New("local daemon unavailable; no file was sent")
	}
	credential, err := os.ReadFile(filepath.Join(p.state, "control.token"))
	if err != nil {
		return errors.New("local daemon unavailable; no file was sent")
	}
	applyCtx, cancel := context.WithDeadline(ctx, p.expires)
	defer cancel()
	var body io.ReadCloser = http.NoBody
	if len(snapshot) > 0 {
		reader := &reviewedCreateBody{reader: bytes.NewReader(snapshot)}
		defer reader.Close()
		body = reader
	}
	req, err := http.NewRequestWithContext(applyCtx, http.MethodPut, "http://"+endpoint+"/v1/sync/apply-create", body)
	if err != nil || applyCtx.Err() != nil {
		return errors.New("review expired or canceled; no file was sent")
	}
	req.ContentLength = int64(len(snapshot))
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(credential)))
	req.Header.Set("X-Sync-Create-Token", p.token)
	req.Header.Set("Content-Type", "application/octet-stream")
	if !p.used.CompareAndSwap(false, true) {
		return errors.New("this review has already been used; check the destination")
	}
	c := &http.Client{Timeout: 40 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		return errors.New(unknown)
	}
	defer res.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	var receipt struct {
		Created bool `json:"created"`
	}
	if res.StatusCode != http.StatusCreated || err != nil || len(payload) > 4096 ||
		!decodeReviewedCreateReply(payload, &receipt) || !receipt.Created {
		return errors.New(unknown)
	}
	return nil
}

// http.Transport can close a body asynchronously after RoundTrip returns.
// Stop its reads before returning ownership of the buffer to the caller.
type reviewedCreateBody struct {
	mu     sync.Mutex
	reader *bytes.Reader
}

func (b *reviewedCreateBody) Read(out []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reader == nil {
		return 0, io.ErrClosedPipe
	}
	return b.reader.Read(out)
}

func (b *reviewedCreateBody) Close() error {
	b.mu.Lock()
	b.reader = nil
	b.mu.Unlock()
	return nil
}
