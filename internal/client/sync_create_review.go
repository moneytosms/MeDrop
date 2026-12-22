package client

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var syncCreateGrantName = regexp.MustCompile(newSyncCreateGrantPattern)

const newSyncCreateGrantPattern = "^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$"

// Name is the destination basename. SourceName optionally selects a different
// local basename; it is never exposed to the remote recipient.
type SyncCreateReviewRequest struct {
	Peer       string `json:"peer"`
	Pin        string `json:"target_fingerprint"`
	Grant      string `json:"grant"`
	Source     string `json:"source"`
	Name       string `json:"relative_path"`
	SourceName string `json:"source_name,omitempty"`
}

type SyncCreateReview struct {
	Peer                  string    `json:"peer"`
	Pin                   string    `json:"target_fingerprint"`
	Grant                 string    `json:"grant"`
	Revision              string    `json:"grant_revision"`
	Name                  string    `json:"relative_path"`
	SourceName            string    `json:"source_name,omitempty"`
	Size                  *int64    `json:"size_bytes"`
	Destination           string    `json:"destination_state"`
	SourceContentVerified *bool     `json:"source_content_verified"`
	Observed              time.Time `json:"observed_at"`
}

func validSyncCreatePin(s string) bool {
	if len(s) != 64 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (q SyncCreateReviewRequest) valid() bool {
	return q.Peer != "" && len(q.Peer) <= 100 && utf8.ValidString(q.Peer) &&
		!strings.ContainsFunc(q.Peer, unicode.IsControl) && validSyncCreatePin(q.Pin) &&
		syncCreateGrantName.MatchString(q.Grant) && filepath.IsAbs(q.Source) &&
		filepath.Clean(q.Source) == q.Source && len(q.Source) <= 4096 && !strings.ContainsRune(q.Source, 0) &&
		validSyncCreateReviewName(q.Name) && (q.SourceName == "" ||
		(validSyncCreateReviewName(q.SourceName) && q.SourceName != q.Name))
}

func validSyncCreateReviewName(name string) bool {
	return name != "" && len(name) <= 240 && utf8.ValidString(name) && !strings.HasPrefix(name, ".") &&
		!strings.ContainsAny(name, "/\\:\x00<>\"|?*") && strings.TrimRight(name, " .") == name &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// ReviewSyncCreate checks metadata only; it does not write or authorize an upload.
func ReviewSyncCreate(ctx context.Context, state string, q SyncCreateReviewRequest) (SyncCreateReview, error) {
	const failure = "could not verify destination absence under that grant; no file was sent"
	if !q.valid() {
		return SyncCreateReview{}, errors.New("choose an exact recipient fingerprint, grant, local source directory, and valid root-level source and destination names")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "sync/review-create", q, 4096)
	var out SyncCreateReview
	if err != nil || json.Unmarshal(raw, &out) != nil || out.Peer != q.Peer || out.Pin != q.Pin ||
		out.Grant != q.Grant || out.Name != q.Name || out.SourceName != q.SourceName || !validSyncCreatePin(out.Revision) ||
		out.Size == nil || *out.Size < 0 || *out.Size > 32<<30 || out.Destination != "absent" ||
		out.SourceContentVerified == nil || *out.SourceContentVerified || out.Observed.IsZero() {
		return SyncCreateReview{}, errors.New(failure)
	}
	return out, nil
}
