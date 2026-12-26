package localsend

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/netip"
	"strings"
	"time"
)

const (
	// DefaultPort is the default LocalSend TCP and UDP port.
	DefaultPort = 53317
	// DefaultMulticastAddr is the default LocalSend IPv4 multicast group.
	DefaultMulticastAddr = "224.0.0.167"
	// ProtocolVersion is the LocalSend HTTP/multicast protocol version we speak.
	ProtocolVersion = "2.1"

	PathInfo          = "/api/localsend/v2/info"
	PathRegister      = "/api/localsend/v2/register"
	PathPrepareUpload = "/api/localsend/v2/prepare-upload"
	PathUpload        = "/api/localsend/v2/upload"
	PathCancel        = "/api/localsend/v2/cancel"

	MaxAliasBytes        = 63
	MaxModelBytes        = 63
	MaxFileNameBytes     = 240
	MaxRelativeBytes     = 1024
	MaxPathDepth         = 24
	MaxSessions          = 8
	MaxFilesPerSession   = 1000
	MaxFileBytes         = int64(16) << 30 // 16 GiB per file
	MaxTotalSessionBytes = int64(32) << 30 // 32 GiB per session
	MaxTextBytes         = 1 << 20         // 1 MiB text message
	MaxInfoJSONBytes     = 16 << 10
	MaxPrepareJSONBytes  = 1 << 20
	MaxMulticastBytes    = 8192
	MaxDiscoveredDevices = 64
	MaxDevicesPerAddr    = 4
	MaxConnsPerListener  = 64
	MaxPreviewBytes      = 4096
	MaxFileTypeBytes     = 128
	MaxFileIDBytes       = 128
	MaxSessionIDBytes    = 128
	MaxTokenBytes        = 128

	DefaultIdleTimeout     = 60 * time.Second
	DefaultJSONReadTimeout = 10 * time.Second
	DefaultApprovalTimeout = 2 * time.Minute
	DefaultSessionTTL      = 30 * time.Minute
	DefaultDeviceTTL       = 3 * time.Minute
	DefaultPortRetry       = 30 * time.Second
	quietAfter             = 15 * time.Second
	DefaultSafetyReserve   = int64(16) << 20 // 16 MiB free-space headroom
)

// Errors returned by client/server helpers. Plain user-facing messages are kept
// short and free of protocol jargon.
var (
	ErrPINRequired        = errors.New("This device asks for a PIN")
	ErrDeclined           = errors.New("Declined")
	ErrIdentityChanged    = errors.New("Device identity changed")
	ErrPlainHTTP          = errors.New("This device is not using encryption")
	ErrBusy               = errors.New("This device is busy")
	ErrTooManyRequests    = errors.New("Too many requests. Try again in a moment.")
	ErrNoAnswer           = errors.New("No answer")
	ErrInsufficientSpace  = errors.New("Not enough storage space")
	ErrInvalidPayload     = errors.New("Invalid request")
	ErrSizeMismatch       = errors.New("File size did not match")
	ErrChecksumMismatch   = errors.New("File check did not match")
	ErrCancelled          = errors.New("Cancelled")
	ErrUnsupportedVersion = errors.New("Unsupported protocol version")
)

// DeviceInfo describes a LocalSend device in /info, /register, and multicast packets.
type DeviceInfo struct {
	Alias       string `json:"alias"`
	Version     string `json:"version"`
	DeviceModel string `json:"deviceModel,omitempty"`
	DeviceType  string `json:"deviceType,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Port        int    `json:"port,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	Download    bool   `json:"download"`
	MeDrop      bool   `json:"medrop,omitempty"` // MeDrop devices find each other themselves; LocalSend ignores this
}

// Announcement is the multicast UDP message shape.
type Announcement struct {
	Alias       string `json:"alias"`
	Version     string `json:"version"`
	DeviceModel string `json:"deviceModel,omitempty"`
	DeviceType  string `json:"deviceType,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Download    bool   `json:"download"`
	Announce    bool   `json:"announce"`
	MeDrop      bool   `json:"medrop,omitempty"`
}

// FileMetadata is an optional metadata object inside FileMeta.
type FileMetadata struct {
	Modified string `json:"modified,omitempty"`
	Accessed string `json:"accessed,omitempty"`
}

// FileMeta describes one file in /prepare-upload.
type FileMeta struct {
	ID       string        `json:"id"`
	FileName string        `json:"fileName"`
	Size     int64         `json:"size"`
	FileType string        `json:"fileType"`
	SHA256   string        `json:"sha256,omitempty"`
	Preview  string        `json:"preview,omitempty"`
	Metadata *FileMetadata `json:"metadata,omitempty"`
}

// PrepareUploadRequest is the POST /api/localsend/v2/prepare-upload body.
type PrepareUploadRequest struct {
	Info  DeviceInfo          `json:"info"`
	Files map[string]FileMeta `json:"files"`
}

// PrepareUploadResponse is the 200 OK body from /prepare-upload.
type PrepareUploadResponse struct {
	SessionID string            `json:"sessionId"`
	Files     map[string]string `json:"files"`
}

// Network describes an allowed local network interface and address.
type Network struct {
	Interface string
	Addr      netip.Addr
	Prefix    netip.Prefix
}

// Device is a discovered LocalSend device candidate.
type Device struct {
	ID          string
	Alias       string
	Address     string // host:port (IPv6-safe via net.JoinHostPort)
	Addr        netip.Addr
	Port        int
	Protocol    string // "https" (plain "http" is rejected)
	DeviceType  string // mapped: phone, tablet, computer
	OS          string // mapped optional OS hint
	DeviceModel string
	Fingerprint string // normalized lowercase SHA-256 hex of leaf DER cert
	LastSeen    time.Time
}

// IncomingFile is a validated file entry from an incoming /prepare-upload request.
type IncomingFile struct {
	Index       int
	ID          string
	RawName     string
	Name        string // sanitized basename (<= 240 bytes, safeName-compatible)
	Relative    string // sanitized slash-separated relative path (empty if flat file)
	Size        int64
	FileType    string
	SHA256      string // normalized lowercase 64-hex or empty
	Kind        string // "file" or "text"
	Preview     string
	HasPreview  bool
	AnnouncedAt time.Time
}

// IncomingRequest is presented to the host for explicit user approval.
type IncomingRequest struct {
	SessionID   string
	SenderAlias string
	SenderAddr  netip.Addr
	Fingerprint string // claimed or TLS client cert fingerprint (untrusted)
	Files       []IncomingFile
	TotalBytes  int64
	Kind        string // "file" or "text"
	Expires     time.Time
}

// StoredFileResult is returned by the host Store callback after safe publication.
type StoredFileResult struct {
	StoredName string
	StoredPath string
}

// Hooks connects the protocol server to MeDrop's approval and inbox machinery.
type Hooks struct {
	// CanAnnounce reports whether Receiving is on and visibility is "everyone".
	CanAnnounce func() bool
	// SelfInfo returns our current advertised DeviceInfo.
	SelfInfo func() DeviceInfo
	// CheckSpace verifies at least needed bytes are available at the destination.
	CheckSpace func(needed int64) error
	// RequestApproval blocks until the user accepts, declines, ctx cancels, or timeout.
	RequestApproval func(ctx context.Context, req IncomingRequest) (accepted bool, err error)
	// StoreFile reads exact bytes from r (already capped to file.Size), verifies SHA-256
	// if file.SHA256 != "", stores safely with no overwrite, removes partials on error,
	// and records the receipt with senderAlias.
	StoreFile func(ctx context.Context, session IncomingRequest, file IncomingFile, r *LimitedHashReader) (StoredFileResult, error)
	// OnSessionCancelled is called when a sender cancels or a session is torn down.
	OnSessionCancelled func(sessionID string)
	// OnDevicesChanged is called when a discovered device appears or expires.
	OnDevicesChanged func()
}

// CertFingerprint returns the uppercase SHA-256 hex digest of a DER certificate,
// matching the LocalSend convention.
func CertFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// NormalizeFingerprint validates and lowercases a 64-hex-char SHA-256 digest.
func NormalizeFingerprint(fp string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(fp))
	if len(s) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", false
	}
	return s, true
}

// validPeerCert ensures a single syntactically valid, unexpired X.509 cert.
func validPeerCert(raw [][]byte) (*x509.Certificate, error) {
	if len(raw) != 1 {
		return nil, errors.New("exactly one certificate required")
	}
	c, err := x509.ParseCertificate(raw[0])
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if now.Before(c.NotBefore) || now.After(c.NotAfter) {
		return nil, errors.New("certificate expired or not yet valid")
	}
	return c, nil
}

// deviceIDFor produces a stable, collision-resistant opaque ID for a discovered endpoint.
func deviceIDFor(addr netip.Addr, port int, fp string) string {
	h := sha256.New()
	h.Write([]byte(addr.Unmap().String()))
	h.Write([]byte{0})
	h.Write([]byte(strings.ToLower(fp)))
	h.Write([]byte{0})
	h.Write([]byte{byte(port >> 8), byte(port)})
	sum := h.Sum(nil)
	return "ls_" + hex.EncodeToString(sum[:8])
}

// isSupportedVersion accepts LocalSend v2.x protocol versions (2.0, 2.1, 2.2, etc.).
func isSupportedVersion(v string) bool {
	if v == "" {
		return true // older announcements may omit version
	}
	major, _, _ := strings.Cut(strings.TrimSpace(v), ".")
	return major == "2"
}
