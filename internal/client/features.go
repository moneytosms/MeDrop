package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	VisibilityEveryone = "everyone"
	VisibilityMine     = "mine"
	VisibilityOff      = "off"

	RemoteOff        = "off"
	RemoteConnecting = "connecting"
	RemoteReady      = "ready"
	RemoteBlocked    = "blocked"

	featureReplyLimit = 64 << 10
	homeReplyLimit    = 2 << 20
)

// ErrNotAvailable is returned or matched when the engine replies 501.
var ErrNotAvailable = errors.New("not available yet")

// ValidVisibility reports whether mode is one of everyone, mine, or off.
func ValidVisibility(mode string) bool {
	return mode == VisibilityEveryone || mode == VisibilityMine || mode == VisibilityOff
}

// ValidRemoteState reports whether state is a known remote connection state.
func ValidRemoteState(state string) bool {
	return state == RemoteOff || state == RemoteConnecting || state == RemoteReady || state == RemoteBlocked
}

// IsNotAvailable reports whether err represents a 501 "not available yet" reply.
func IsNotAvailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNotAvailable) {
		return true
	}
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Status == http.StatusNotImplemented
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "501 not implemented") || strings.Contains(lower, "not available yet")
}

// IsUnreachable reports whether the local engine could not be reached.
func IsUnreachable(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.HasPrefix(msg, "daemon address:") ||
		strings.HasPrefix(msg, "daemon token:") ||
		strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "dial tcp")
}

// RemoteState mirrors GET/POST /v1/remote.
type RemoteState struct {
	On    bool   `json:"on"`
	State string `json:"state"`
}

// SharedClipboardLast summarizes the most recent shared clipboard item.
type SharedClipboardLast struct {
	From string    `json:"from"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
}

// SharedClipboard mirrors GET/POST /v1/clipboard/shared.
type SharedClipboard struct {
	On   bool                 `json:"on"`
	Last *SharedClipboardLast `json:"last,omitempty"`
}

// GuestPage mirrors GET/POST /v1/guest.
type GuestPage struct {
	URL     string    `json:"url"`
	Expires time.Time `json:"expires"`
	Files   []string  `json:"files"`
	Visited bool      `json:"visited"`
}

// HomeNearby is a nearby device hint returned by GET /v1/home.
type HomeNearby struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Device  string `json:"device,omitempty"`
	OS      string `json:"os,omitempty"`
	App     string `json:"app,omitempty"`
	ID      string `json:"id,omitempty"`
}

func validateGuestURL(raw string) bool {
	if raw == "" || len(raw) > 2048 || strings.ContainsFunc(raw, unicode.IsControl) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func decodeGuestPage(raw json.RawMessage) (*GuestPage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var g GuestPage
	if err := json.Unmarshal(trimmed, &g); err != nil {
		return nil, errors.New("invalid phone link reply")
	}
	if !validateGuestURL(g.URL) {
		return nil, errors.New("invalid phone link address")
	}
	if len(g.Files) > 512 {
		return nil, errors.New("invalid phone link file list")
	}
	return &g, nil
}

func decodeVisibilityReply(raw json.RawMessage) (string, error) {
	var out struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || !ValidVisibility(out.Mode) {
		return "", errors.New("invalid visibility reply")
	}
	return out.Mode, nil
}

// GetVisibility reads who can send to this device.
func GetVisibility(ctx context.Context, state string) (string, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "visibility", nil, featureReplyLimit)
	if err != nil {
		return "", err
	}
	return decodeVisibilityReply(raw)
}

// SetVisibility changes who can send to this device.
func SetVisibility(ctx context.Context, state, mode string) (string, error) {
	if !ValidVisibility(mode) {
		return "", errors.New("choose everyone, mine, or off")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "visibility", map[string]string{"mode": mode}, featureReplyLimit)
	if err != nil {
		return "", err
	}
	return decodeVisibilityReply(raw)
}

func decodeRemoteReply(raw json.RawMessage) (RemoteState, error) {
	var out RemoteState
	if err := json.Unmarshal(raw, &out); err != nil || !ValidRemoteState(out.State) {
		return RemoteState{}, errors.New("invalid internet setting reply")
	}
	return out, nil
}

// GetRemote reads whether sending over the internet is enabled and its state.
func GetRemote(ctx context.Context, state string) (RemoteState, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "remote", nil, featureReplyLimit)
	if err != nil {
		return RemoteState{}, err
	}
	return decodeRemoteReply(raw)
}

// SetRemote toggles sending over the internet.
func SetRemote(ctx context.Context, state string, on bool) (RemoteState, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "remote", map[string]bool{"on": on}, featureReplyLimit)
	if err != nil {
		return RemoteState{}, err
	}
	return decodeRemoteReply(raw)
}

func decodeSharedClipboard(raw json.RawMessage, fallback *bool) (SharedClipboard, error) {
	var wire struct {
		On   *bool                `json:"on"`
		Last *SharedClipboardLast `json:"last,omitempty"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return SharedClipboard{}, errors.New("invalid shared clipboard reply")
	}
	if wire.On == nil {
		if fallback == nil {
			return SharedClipboard{}, errors.New("invalid shared clipboard reply")
		}
		return SharedClipboard{On: *fallback, Last: wire.Last}, nil
	}
	return SharedClipboard{On: *wire.On, Last: wire.Last}, nil
}

// GetSharedClipboard reads the shared clipboard switch and last item.
func GetSharedClipboard(ctx context.Context, state string) (SharedClipboard, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "clipboard/shared", nil, featureReplyLimit)
	if err != nil {
		return SharedClipboard{}, err
	}
	return decodeSharedClipboard(raw, nil)
}

// SetSharedClipboard toggles shared clipboard between own devices.
func SetSharedClipboard(ctx context.Context, state string, on bool) (SharedClipboard, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "clipboard/shared", map[string]bool{"on": on}, featureReplyLimit)
	if err != nil {
		return SharedClipboard{}, err
	}
	return decodeSharedClipboard(raw, &on)
}

// GetGuest returns the open phone link page, or nil if none is open.
func GetGuest(ctx context.Context, state string) (*GuestPage, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "guest", nil, featureReplyLimit)
	if err != nil {
		return nil, err
	}
	return decodeGuestPage(raw)
}

// OpenGuest opens a temporary page for a phone without MeDrop.
// Empty paths opens a receive-only page.
func OpenGuest(ctx context.Context, state string, paths []string) (*GuestPage, error) {
	if paths == nil {
		paths = []string{}
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "guest", map[string][]string{"paths": paths}, featureReplyLimit)
	if err != nil {
		return nil, err
	}
	g, err := decodeGuestPage(raw)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, errors.New("invalid phone link reply")
	}
	return g, nil
}

// CloseGuest closes the open phone link page.
func CloseGuest(ctx context.Context, state string) error {
	_, err := callWithReplyLimit(ctx, state, http.MethodDelete, "guest", nil, featureReplyLimit)
	return err
}

// SendLocalSend sends files or text to a nearby LocalSend device by its ID.
func SendLocalSend(ctx context.Context, state, id string, paths []string, text string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 256 || strings.ContainsFunc(id, unicode.IsControl) {
		return "", errors.New("invalid LocalSend device id")
	}
	if paths == nil {
		paths = []string{}
	}
	if len(paths) == 0 && text == "" {
		return "", errors.New("nothing to send")
	}
	if len(paths) > 0 && text != "" {
		return "", errors.New("send files or text, not both")
	}
	if len(paths) > 1000 { // what one LocalSend transfer may hold
		return "", errors.New("too many files selected")
	}
	payload := map[string]any{
		"id":    id,
		"paths": paths,
		"text":  text,
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "localsend/send", payload, featureReplyLimit)
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.ID) == "" || len(out.ID) > 256 || strings.ContainsFunc(out.ID, unicode.IsControl) {
		return "", errors.New("invalid LocalSend reply")
	}
	return out.ID, nil
}

// NearbyDevices fetches current nearby hints from GET /v1/home.
func NearbyDevices(ctx context.Context, state string) ([]HomeNearby, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "home", nil, homeReplyLimit)
	if err != nil {
		return nil, err
	}
	var view struct {
		Nearby []HomeNearby `json:"nearby"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return nil, errors.New("invalid home reply")
	}
	if len(view.Nearby) > 512 {
		return nil, errors.New("invalid nearby device list")
	}
	return view.Nearby, nil
}

// SharedCopy is the newest copy from another of the person's devices.
type SharedCopy struct {
	On      bool   `json:"on"`
	N       int64  `json:"n"`
	From    string `json:"from,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Text    string `json:"text,omitempty"`
	Picture []byte `json:"picture,omitempty"`
}

func sharedCopy(raw json.RawMessage, err error) (SharedCopy, error) {
	var c SharedCopy
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	return c, err
}

// TakeSharedClipboard asks the other devices and returns their newest copy.
func TakeSharedClipboard(ctx context.Context, state string) (SharedCopy, error) {
	return sharedCopy(callWithReplyLimit(ctx, state, http.MethodPost, "clipboard/shared/take", nil, sharedReplyLimit))
}

// NextSharedClipboard waits for a copy to arrive after the count already seen.
func NextSharedClipboard(ctx context.Context, state string, after int64) (SharedCopy, error) {
	// The engine holds this request open, so it needs longer than the usual wait.
	raw, _, _, err := callWithReplyHeadersTimeout(ctx, state, http.MethodGet, "clipboard/shared/next?after="+strconv.FormatInt(after, 10), nil, sharedReplyLimit, nil, 30*time.Second)
	return sharedCopy(raw, err)
}

// PutSharedClipboard sends text to the other devices' clipboards.
func PutSharedClipboard(ctx context.Context, state, text string) error {
	_, err := callWithReplyLimit(ctx, state, http.MethodPost, "clipboard/shared/copy", map[string]any{"kind": "text", "text": text}, featureReplyLimit)
	return err
}

const sharedReplyLimit = 12 << 20
