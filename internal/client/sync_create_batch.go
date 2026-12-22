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
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const MaxReviewedCreateBatchItems = 8

type ReviewedCreateBatchItem struct {
	Name   string `json:"relative_path"`
	Size   int64  `json:"size_bytes"`
	Digest string `json:"sha256"`
}

type ReviewedCreateBatchRequest struct {
	Peer     string                    `json:"peer"`
	Pin      string                    `json:"target_fingerprint"`
	Grant    string                    `json:"grant"`
	Revision string                    `json:"grant_revision"`
	Items    []ReviewedCreateBatchItem `json:"items"`
}

type PreparedCreateBatch struct {
	state, token string
	selection    []ReviewedCreateBatchItem
	resultIDs    []string
	expires      time.Time
	used         atomic.Bool
}

func (p *PreparedCreateBatch) Expires() time.Time { return p.expires }
func (p *PreparedCreateBatch) ResultID(i int) string {
	if i < 0 || i >= len(p.resultIDs) {
		return ""
	}
	return p.resultIDs[i]
}

func ValidateReviewedCreateBatchSource(q SyncCreateReviewRequest, names []string) error {
	if len(names) < 2 || len(names) > MaxReviewedCreateBatchItems {
		return errors.New("reviewed create batch requires 2 to 8 files")
	}
	seen := map[string]bool{}
	for _, name := range names {
		q.Name = name
		if !q.valid() || !validSyncCreateBatchName(name) || seen[name] {
			return errors.New("select distinct root-level names, an exact peer fingerprint, an existing grant, and a local source directory")
		}
		seen[name] = true
	}
	return nil
}

func validSyncCreateBatchName(name string) bool {
	if !validSyncCreateReviewName(name) {
		return false
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " ."))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		return false
	}
	return len(base) != 4 || !(strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) ||
		base[3] < '0' || base[3] > '9'
}

// strictBatchObject rejects duplicate, missing, case-variant, and unknown keys
// before decoding the closed prepare and apply wire contracts.
func strictBatchObject(raw []byte, keys ...string) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil, false
	}
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed[k] = true
	}
	fields := make(map[string]json.RawMessage, len(keys))
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || !allowed[key] || fields[key] != nil {
			return nil, false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) {
			return nil, false
		}
		fields[key] = value
	}
	end, err := d.Token()
	return fields, err == nil && end == json.Delim('}') && d.Decode(new(any)) == io.EOF && len(fields) == len(keys)
}

func PrepareReviewedCreateBatch(ctx context.Context, state string, q ReviewedCreateBatchRequest) (*PreparedCreateBatch, error) {
	const failure = "could not prepare the reviewed batch; no files were sent"
	if !validSyncCreatePin(q.Pin) || !validSyncCreatePin(q.Revision) || q.Peer == "" ||
		!syncCreateGrantName.MatchString(q.Grant) || len(q.Items) < 2 || len(q.Items) > MaxReviewedCreateBatchItems {
		return nil, errors.New(failure)
	}
	q.Items = append([]ReviewedCreateBatchItem(nil), q.Items...)
	left := int64(MaxReviewedCreateBytes)
	seen := map[string]bool{}
	for _, item := range q.Items {
		if !validSyncCreateBatchName(item.Name) || !validSyncCreatePin(item.Digest) || seen[item.Name] ||
			item.Size < 0 || item.Size > left {
			return nil, errors.New(failure)
		}
		seen[item.Name] = true
		left -= item.Size
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, _, status, err := callWithReplyHeaders(ctx, state, http.MethodPost, "sync/prepare-create-batch", q, 8192, nil)
	if err != nil || status != http.StatusOK {
		return nil, errors.New(failure)
	}
	_, ok := strictBatchObject(raw, "peer", "target_fingerprint", "grant", "grant_revision", "items", "token", "expires_at", "result_ids")
	if !ok {
		return nil, errors.New(failure)
	}
	var reply struct {
		Peer      string            `json:"peer"`
		Pin       string            `json:"target_fingerprint"`
		Grant     string            `json:"grant"`
		Revision  string            `json:"grant_revision"`
		Items     []json.RawMessage `json:"items"`
		Token     string            `json:"token"`
		Expires   time.Time         `json:"expires_at"`
		ResultIDs []string          `json:"result_ids"`
	}
	now := time.Now()
	if json.Unmarshal(raw, &reply) != nil || reply.Peer != q.Peer || reply.Pin != q.Pin || reply.Grant != q.Grant ||
		reply.Revision != q.Revision || len(reply.Items) != len(q.Items) || len(reply.ResultIDs) != len(q.Items) ||
		!validSyncCreatePin(reply.Token) || !reply.Expires.After(now) || reply.Expires.After(now.Add(3*time.Minute)) {
		return nil, errors.New(failure)
	}
	seen = map[string]bool{}
	for i, rawItem := range reply.Items {
		var item ReviewedCreateBatchItem
		if _, ok := strictBatchObject(rawItem, "relative_path", "size_bytes", "sha256"); !ok ||
			json.Unmarshal(rawItem, &item) != nil || item != q.Items[i] ||
			!validSyncCreateResultID(reply.ResultIDs[i]) || seen[reply.ResultIDs[i]] {
			return nil, errors.New(failure)
		}
		seen[reply.ResultIDs[i]] = true
	}
	return &PreparedCreateBatch{state: state, token: reply.Token, selection: q.Items, resultIDs: reply.ResultIDs, expires: reply.Expires}, nil
}

// CreateBatchResult reports a positively confirmed prefix. If Uncertain is
// true the next item may already exist; all subsequent items were not attempted.
type CreateBatchResult struct {
	Confirmed int
	Uncertain bool
}

// Dismiss forgets an idle prepared review once and asks the local daemon to
// release the exact reservation best effort. No remote release is promised;
// older/unreachable peers expire normally. It never interrupts Apply.
func (p *PreparedCreateBatch) Dismiss(ctx context.Context) {
	if p == nil || !p.used.CompareAndSwap(false, true) || !time.Now().Before(p.expires) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	headers := make(http.Header)
	headers.Set("X-Sync-Create-Token", p.token)
	_, _, _, _ = callWithReplyHeaders(ctx, p.state, http.MethodDelete, "sync/prepare-create-batch", nil, 0, headers)
}

// Apply consumes a prepared review once. Snapshots must remain immutable until
// it returns. No failed or unconfirmed request is replayed or followed by any
// later item.
func (p *PreparedCreateBatch) Apply(ctx context.Context, snapshots [][]byte) (CreateBatchResult, error) {
	var result CreateBatchResult
	if !p.used.CompareAndSwap(false, true) {
		return result, errors.New("this reviewed batch has already been used")
	}
	if len(snapshots) != len(p.selection) {
		return result, errors.New("reviewed snapshot count changed")
	}
	for i, snapshot := range snapshots {
		q := p.selection[i]
		if int64(len(snapshot)) != q.Size {
			return result, errors.New("reviewed snapshot size changed")
		}
		sum := sha256.Sum256(snapshot)
		if hex.EncodeToString(sum[:]) != q.Digest {
			return result, errors.New("reviewed snapshot contents changed")
		}
	}
	addr, err := os.ReadFile(filepath.Join(p.state, "control.addr"))
	if err != nil {
		return result, errors.New("local daemon unavailable")
	}
	endpoint := strings.TrimSpace(string(addr))
	host, _, err := net.SplitHostPort(endpoint)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return result, errors.New("local daemon unavailable")
	}
	credential, err := os.ReadFile(filepath.Join(p.state, "control.token"))
	if err != nil {
		return result, errors.New("local daemon unavailable")
	}
	ctx, cancel := context.WithDeadline(ctx, p.expires)
	defer cancel()
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	c := &http.Client{Timeout: 40 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i, snapshot := range snapshots {
		if ctx.Err() != nil {
			return result, errors.New("review expired or canceled before the next file")
		}
		attempted, confirmed := p.applyItem(ctx, c, endpoint, strings.TrimSpace(string(credential)), i, snapshot)
		if !confirmed {
			result.Uncertain = attempted
			if attempted {
				return result, errors.New("recipient creation was not confirmed; check the result before trying again")
			}
			return result, errors.New("review expired or canceled before the next file")
		}
		result.Confirmed++
	}
	return result, nil
}

func (p *PreparedCreateBatch) applyItem(ctx context.Context, c *http.Client, endpoint, credential string, i int, snapshot []byte) (bool, bool) {
	var body io.ReadCloser = http.NoBody
	if len(snapshot) > 0 {
		reader := &reviewedCreateBody{reader: bytes.NewReader(snapshot)}
		defer reader.Close()
		body = reader
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://"+endpoint+"/v1/sync/apply-create-batch", body)
	if err != nil || ctx.Err() != nil {
		return false, false
	}
	req.ContentLength = int64(len(snapshot))
	req.Header.Set("Authorization", "Bearer "+credential)
	req.Header.Set("X-Sync-Create-Token", p.token)
	req.Header.Set("X-Sync-Create-Index", strconv.Itoa(i))
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := c.Do(req)
	if err != nil {
		return true, false
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1025))
	fields, ok := strictBatchObject(raw, "created")
	return true, err == nil && len(raw) <= 1024 && res.StatusCode == http.StatusCreated && ok && bytes.Equal(fields["created"], []byte("true"))
}
