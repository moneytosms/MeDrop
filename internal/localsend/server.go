package localsend

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"net/http"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// LimitedHashReader reads strictly up to expected bytes, enforces per-read idle
// deadlines, refreshes session activity, and computes SHA-256 as bytes stream through.
type LimitedHashReader struct {
	src         io.Reader
	rc          *http.ResponseController
	idleTimeout time.Duration
	onActivity  func()
	lastAct     time.Time
	expected    int64
	wantHash    string
	hasher      hash.Hash
	readBytes   int64
	done        bool
	overflow    bool
}

func newLimitedHashReader(src io.Reader, rc *http.ResponseController, idleTimeout time.Duration, expected int64, wantHash string, onActivity func()) *LimitedHashReader {
	var h hash.Hash
	if wantHash != "" {
		h = sha256.New()
	}
	return &LimitedHashReader{
		src:         src,
		rc:          rc,
		idleTimeout: idleTimeout,
		onActivity:  onActivity,
		lastAct:     time.Now(),
		expected:    expected,
		wantHash:    wantHash,
		hasher:      h,
	}
}

func (r *LimitedHashReader) refreshDeadline() {
	now := time.Now()
	if r.rc != nil && r.idleTimeout > 0 {
		_ = r.rc.SetReadDeadline(now.Add(r.idleTimeout))
	}
	if r.onActivity != nil && now.Sub(r.lastAct) >= 50*time.Millisecond {
		r.lastAct = now
		r.onActivity()
	}
}

func (r *LimitedHashReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.refreshDeadline()
	remaining := r.expected - r.readBytes
	if remaining <= 0 {
		// Probe one extra byte to detect senders lying about size.
		var probe [1]byte
		n, err := r.src.Read(probe[:])
		if n > 0 {
			r.overflow = true
			r.done = true
			return 0, ErrSizeMismatch
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		r.done = true
		return 0, io.EOF
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := r.src.Read(p)
	if n > 0 {
		r.readBytes += int64(n)
		if r.hasher != nil {
			r.hasher.Write(p[:n])
		}
	}
	if r.readBytes == r.expected && errors.Is(err, io.EOF) {
		r.done = true
	}
	return n, err
}

// Verify drains a single probe byte (if needed) to detect oversized streams,
// then checks exact byte count and optional SHA-256 digest.
func (r *LimitedHashReader) Verify() error {
	if r.overflow {
		return ErrSizeMismatch
	}
	if r.readBytes < r.expected {
		return ErrSizeMismatch
	}
	if !r.done {
		r.refreshDeadline()
		var probe [1]byte
		n, err := r.src.Read(probe[:])
		if n > 0 {
			r.overflow = true
			r.done = true
			return ErrSizeMismatch
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		r.done = true
	}
	if r.readBytes != r.expected {
		return ErrSizeMismatch
	}
	if r.hasher != nil && r.wantHash != "" {
		got := hex.EncodeToString(r.hasher.Sum(nil))
		if subtle.ConstantTimeCompare([]byte(got), []byte(r.wantHash)) != 1 {
			return ErrChecksumMismatch
		}
	}
	return nil
}

// ReadBytes returns the number of payload bytes read so far.
func (r *LimitedHashReader) ReadBytes() int64 {
	return r.readBytes
}

type uploadFileState struct {
	meta      IncomingFile
	token     string
	uploading bool
	done      bool
	cancel    context.CancelFunc
}

type uploadSession struct {
	req          IncomingRequest
	clientCertFP string
	createdAt    time.Time
	expiresAt    time.Time
	activeCount  int
	cancelled    bool
	files        map[string]*uploadFileState
}

// Server serves the LocalSend v2.1 HTTPS API.
type Server struct {
	hooks           Hooks
	onRegister      func(Device)
	allowLoopback   bool
	idleTimeout     time.Duration
	jsonReadTimeout time.Duration
	approvalTimeout time.Duration
	sessionTTL      time.Duration

	infoRL    *ipRateLimiter
	regRL     *ipRateLimiter
	prepareRL *ipRateLimiter
	uploadRL  *ipRateLimiter // counts only refused/invalid uploads

	mu           sync.Mutex
	pendingByIP  map[netip.Addr]struct{}
	sessions     map[string]*uploadSession
	sessionCount int // active + pending approvals
}

// ServerConfig configures a Server.
type ServerConfig struct {
	Hooks           Hooks
	OnRegister      func(Device)
	AllowLoopback   bool
	IdleTimeout     time.Duration
	JSONReadTimeout time.Duration
	ApprovalTimeout time.Duration
	SessionTTL      time.Duration
	// Optional rate-limit overrides (defaults used when <= 0).
	InfoRateLimit    int
	PrepareRateLimit int
}

// NewServer constructs a LocalSend v2.1 HTTPS handler.
func NewServer(cfg ServerConfig) *Server {
	idle := cfg.IdleTimeout
	if idle <= 0 {
		idle = DefaultIdleTimeout
	}
	jsonTimeout := cfg.JSONReadTimeout
	if jsonTimeout <= 0 {
		jsonTimeout = DefaultJSONReadTimeout
	}
	approval := cfg.ApprovalTimeout
	if approval <= 0 {
		approval = DefaultApprovalTimeout
	}
	ttl := cfg.SessionTTL
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	infoLim := cfg.InfoRateLimit
	if infoLim <= 0 {
		infoLim = 30
	}
	prepLim := cfg.PrepareRateLimit
	if prepLim <= 0 {
		prepLim = 10
	}
	return &Server{
		hooks:           cfg.Hooks,
		onRegister:      cfg.OnRegister,
		allowLoopback:   cfg.AllowLoopback,
		idleTimeout:     idle,
		jsonReadTimeout: jsonTimeout,
		approvalTimeout: approval,
		sessionTTL:      ttl,
		infoRL:          newIPRateLimiter(infoLim, time.Minute),
		regRL:           newIPRateLimiter(infoLim, time.Minute),
		prepareRL:       newIPRateLimiter(prepLim, time.Minute),
		uploadRL:        newIPRateLimiter(60, time.Minute),
		pendingByIP:     make(map[netip.Addr]struct{}),
		sessions:        make(map[string]*uploadSession),
	}
}

// TLSConfig builds a TLS 1.2+ config suitable for LocalSend iOS/Android/desktop clients.
// Client certificates are requested optionally (never required, since standard LocalSend
// clients do not present client certs).
func TLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		MinVersion:             tls.VersionTLS12,
		Certificates:           []tls.Certificate{cert},
		ClientAuth:             tls.RequestClientCert,
		SessionTicketsDisabled: true,
	}
}

func (s *Server) canAnnounce() bool {
	return s.hooks.CanAnnounce != nil && s.hooks.CanAnnounce()
}

func (s *Server) selfInfo() DeviceInfo {
	if s.hooks.SelfInfo != nil {
		return s.hooks.SelfInfo()
	}
	return DeviceInfo{Alias: "Device", Version: ProtocolVersion, Protocol: "https", Port: DefaultPort}
}

// ServeHTTP dispatches LocalSend v2.1 routes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		http.Error(w, ErrPlainHTTP.Error(), http.StatusUpgradeRequired)
		return
	}
	if !s.canAnnounce() {
		http.Error(w, "not accepting requests", http.StatusForbidden)
		return
	}
	ip, ok := ParseRemoteIP(r.RemoteAddr)
	if !ok || !IsAllowedPeerAddr(ip, s.allowLoopback) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case PathInfo:
		s.handleInfo(w, r, ip)
	case PathRegister:
		s.handleRegister(w, r, ip)
	case PathPrepareUpload:
		s.handlePrepareUpload(w, r, ip)
	case PathUpload:
		s.handleUpload(w, r, ip)
	case PathCancel:
		s.handleCancel(w, r, ip)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.infoRL.allow(ip, time.Now()) {
		http.Error(w, ErrTooManyRequests.Error(), http.StatusTooManyRequests)
		return
	}
	info := s.selfInfo()
	info.Version = ProtocolVersion
	info.Download = false
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.regRL.allow(ip, time.Now()) {
		http.Error(w, ErrTooManyRequests.Error(), http.StatusTooManyRequests)
		return
	}
	var body DeviceInfo
	if err := decodeJSONLimited(w, r, MaxInfoJSONBytes, s.jsonReadTimeout, &body); err != nil {
		if isTimeoutError(err) {
			http.Error(w, ErrNoAnswer.Error(), http.StatusRequestTimeout)
			return
		}
		http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
		return
	}
	if body.Protocol == "" {
		body.Protocol = "https"
	}
	if !body.MeDrop && strings.EqualFold(body.Protocol, "https") && isSupportedVersion(body.Version) {
		self := s.selfInfo()
		selfFP, _ := NormalizeFingerprint(self.Fingerprint)
		peerFP, fpOK := NormalizeFingerprint(body.Fingerprint)
		if fpOK && peerFP != selfFP {
			port := body.Port
			if port <= 0 || port > 65535 {
				port = DefaultPort
			}
			model := SanitizeModel(body.DeviceModel)
			dev := Device{
				ID:          deviceIDFor(ip, port, peerFP),
				Alias:       SanitizeAlias(body.Alias),
				Address:     FormatHostPort(ip, port),
				Addr:        ip,
				Port:        port,
				Protocol:    "https",
				DeviceType:  MapDeviceType(body.DeviceType, model),
				OS:          MapOS(model),
				DeviceModel: model,
				Fingerprint: peerFP,
				LastSeen:    time.Now(),
			}
			if s.onRegister != nil {
				s.onRegister(dev)
			}
		}
	}
	info := s.selfInfo()
	info.Version = ProtocolVersion
	info.Download = false
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handlePrepareUpload(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now()
	if !s.prepareRL.allow(ip, now) {
		http.Error(w, ErrTooManyRequests.Error(), http.StatusTooManyRequests)
		return
	}
	var req PrepareUploadRequest
	if err := decodeJSONLimited(w, r, MaxPrepareJSONBytes, s.jsonReadTimeout, &req); err != nil {
		if isTimeoutError(err) {
			http.Error(w, ErrNoAnswer.Error(), http.StatusRequestTimeout)
			return
		}
		http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
		return
	}
	if !isSupportedVersion(req.Info.Version) {
		http.Error(w, ErrUnsupportedVersion.Error(), http.StatusBadRequest)
		return
	}
	if req.Info.Protocol != "" && !strings.EqualFold(req.Info.Protocol, "https") {
		http.Error(w, ErrPlainHTTP.Error(), http.StatusBadRequest)
		return
	}
	if len(req.Files) == 0 || len(req.Files) > MaxFilesPerSession {
		http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
		return
	}
	files := make([]IncomingFile, 0, len(req.Files))
	taken := make(map[string]struct{}, len(req.Files))
	var totalBytes int64
	for key, meta := range req.Files {
		fileID := meta.ID
		if fileID == "" {
			fileID = key
		}
		if key != "" && meta.ID != "" && key != meta.ID {
			http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
			return
		}
		if !IsValidOpaqueID(fileID, MaxFileIDBytes) {
			http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
			return
		}
		if meta.Size < 0 || meta.Size > MaxFileBytes {
			http.Error(w, ErrInvalidPayload.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		if totalBytes > MaxTotalSessionBytes-meta.Size {
			http.Error(w, ErrInvalidPayload.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		totalBytes += meta.Size
		name, rel, ok := ParseIncomingFileName(meta.FileName)
		if !ok {
			http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
			return
		}
		name, rel = DeduplicatePath(taken, name, rel)
		if len(rel) > MaxRelativeBytes {
			http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
			return
		}
		sha := ""
		if meta.SHA256 != "" {
			norm, valid := NormalizeFingerprint(meta.SHA256)
			if !valid {
				http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
				return
			}
			sha = norm
		}
		preview := meta.Preview
		hasPreview := preview != ""
		if len(preview) > MaxPreviewBytes {
			preview = truncateUTF8(preview, MaxPreviewBytes)
		}
		ft := SanitizeFileType(meta.FileType)
		kind := "file"
		if len(req.Files) == 1 && isTextFileType(ft) && hasPreview && meta.Size <= MaxTextBytes {
			kind = "text"
		}
		files = append(files, IncomingFile{
			ID:          fileID,
			RawName:     meta.FileName,
			Name:        name,
			Relative:    rel,
			Size:        meta.Size,
			FileType:    ft,
			SHA256:      sha,
			Kind:        kind,
			Preview:     preview,
			HasPreview:  hasPreview,
			AnnouncedAt: now,
		})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Relative != files[j].Relative {
			return files[i].Relative < files[j].Relative
		}
		if files[i].Name != files[j].Name {
			return files[i].Name < files[j].Name
		}
		return files[i].ID < files[j].ID
	})
	for i := range files {
		files[i].Index = i
	}
	if s.hooks.CheckSpace != nil {
		if err := s.hooks.CheckSpace(totalBytes); err != nil {
			http.Error(w, ErrInsufficientSpace.Error(), http.StatusInsufficientStorage)
			return
		}
	}
	// Never trust a claimed JSON fingerprint as device identity. Keep any mTLS
	// client certificate strictly internal to uploadSession for upload pinning.
	clientCertFP := ""
	if r.TLS != nil && len(r.TLS.PeerCertificates) == 1 {
		if _, err := validPeerCert([][]byte{r.TLS.PeerCertificates[0].Raw}); err == nil {
			clientCertFP = strings.ToLower(CertFingerprint(r.TLS.PeerCertificates[0].Raw))
		}
	}
	sessionID := randomHex(32)
	kind := "file"
	if len(files) == 1 && files[0].Kind == "text" {
		kind = "text"
	}
	incoming := IncomingRequest{
		SessionID:   sessionID,
		SenderAlias: SanitizeAlias(req.Info.Alias),
		SenderAddr:  ip,
		Fingerprint: "",
		Files:       files,
		TotalBytes:  totalBytes,
		Kind:        kind,
		Expires:     now.Add(s.approvalTimeout),
	}

	s.mu.Lock()
	s.sweepLocked(now)
	if _, open := s.pendingByIP[ip]; open {
		s.mu.Unlock()
		http.Error(w, ErrBusy.Error(), http.StatusConflict)
		return
	}
	if s.sessionCount >= MaxSessions {
		s.mu.Unlock()
		http.Error(w, ErrTooManyRequests.Error(), http.StatusTooManyRequests)
		return
	}
	s.pendingByIP[ip] = struct{}{}
	s.sessionCount++
	s.mu.Unlock()

	releasePending := func() {
		s.mu.Lock()
		delete(s.pendingByIP, ip)
		s.sessionCount--
		s.mu.Unlock()
	}

	if s.hooks.RequestApproval == nil {
		releasePending()
		http.Error(w, ErrDeclined.Error(), http.StatusForbidden)
		return
	}
	waitCtx, cancel := context.WithTimeout(r.Context(), s.approvalTimeout)
	defer cancel()
	accepted, err := s.hooks.RequestApproval(waitCtx, incoming)
	if err != nil || !accepted {
		releasePending()
		if errors.Is(err, ErrBusy) {
			http.Error(w, ErrBusy.Error(), http.StatusConflict)
			return
		}
		if errors.Is(err, ErrTooManyRequests) {
			http.Error(w, ErrTooManyRequests.Error(), http.StatusTooManyRequests)
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			http.Error(w, ErrNoAnswer.Error(), http.StatusRequestTimeout)
			return
		}
		if errors.Is(err, context.Canceled) {
			http.Error(w, ErrCancelled.Error(), http.StatusRequestTimeout)
			return
		}
		http.Error(w, ErrDeclined.Error(), http.StatusForbidden)
		return
	}
	if !s.canAnnounce() {
		releasePending()
		http.Error(w, ErrDeclined.Error(), http.StatusForbidden)
		return
	}

	respFiles := make(map[string]string, len(files))
	sessFiles := make(map[string]*uploadFileState, len(files))
	for _, f := range files {
		tok := randomHex(32)
		respFiles[f.ID] = tok
		sessFiles[f.ID] = &uploadFileState{meta: f, token: tok}
	}
	sess := &uploadSession{
		req:          incoming,
		clientCertFP: clientCertFP,
		createdAt:    time.Now(),
		expiresAt:    time.Now().Add(s.sessionTTL),
		files:        sessFiles,
	}
	s.mu.Lock()
	delete(s.pendingByIP, ip)
	// Keep sessionCount allocated for the accepted session.
	s.sessions[sessionID] = sess
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, PrepareUploadResponse{
		SessionID: sessionID,
		Files:     respFiles,
	})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now()
	reject := func(msg string, code int) {
		if !s.uploadRL.allow(ip, now) {
			http.Error(w, ErrTooManyRequests.Error(), http.StatusTooManyRequests)
			return
		}
		http.Error(w, msg, code)
	}
	q := r.URL.Query()
	sessionID := q.Get("sessionId")
	fileID := q.Get("fileId")
	token := q.Get("token")
	if !IsValidOpaqueID(sessionID, MaxSessionIDBytes) || !IsValidOpaqueID(fileID, MaxFileIDBytes) || !IsValidOpaqueID(token, MaxTokenBytes) {
		reject(ErrInvalidPayload.Error(), http.StatusBadRequest)
		return
	}
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		raws := make([][]byte, len(r.TLS.PeerCertificates))
		for i, c := range r.TLS.PeerCertificates {
			raws[i] = c.Raw
		}
		if _, err := validPeerCert(raws); err != nil {
			reject(ErrIdentityChanged.Error(), http.StatusForbidden)
			return
		}
	}

	s.mu.Lock()
	s.sweepLocked(now)
	sess, ok := s.sessions[sessionID]
	if !ok || sess.cancelled || sess.req.SenderAddr != ip {
		s.mu.Unlock()
		reject("invalid session", http.StatusForbidden)
		return
	}
	if sess.clientCertFP != "" {
		if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 ||
			strings.ToLower(CertFingerprint(r.TLS.PeerCertificates[0].Raw)) != sess.clientCertFP {
			s.mu.Unlock()
			reject(ErrIdentityChanged.Error(), http.StatusForbidden)
			return
		}
	}
	fs, ok := sess.files[fileID]
	if !ok || !ConstantTimeTokenEqual(fs.token, token) {
		s.mu.Unlock()
		reject("invalid token", http.StatusForbidden)
		return
	}
	// Valid session, IP, certificate (if pinned), and file token: extend idle TTL
	// and never throttle legitimate multi-file folder transfers.
	sess.expiresAt = now.Add(s.sessionTTL)
	if fs.done {
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		return
	}
	if fs.uploading {
		s.mu.Unlock()
		http.Error(w, ErrBusy.Error(), http.StatusConflict)
		return
	}
	if r.ContentLength > fs.meta.Size {
		s.mu.Unlock()
		http.Error(w, ErrSizeMismatch.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	uploadCtx, cancel := context.WithCancel(r.Context())
	fs.uploading = true
	fs.cancel = cancel
	sess.activeCount++
	reqSnap := sess.req
	fileMeta := fs.meta
	s.mu.Unlock()

	defer cancel()
	finish := func(succeeded bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		fs.uploading = false
		fs.cancel = nil
		sess.activeCount--
		sess.expiresAt = time.Now().Add(s.sessionTTL)
		if succeeded {
			fs.done = true
			allDone := true
			for _, f := range sess.files {
				if !f.done {
					allDone = false
					break
				}
			}
			// Only decrement sessionCount if this exact session is still registered.
			if allDone {
				if cur, still := s.sessions[sessionID]; still && cur == sess {
					delete(s.sessions, sessionID)
					s.sessionCount--
				}
			}
		}
	}

	if s.hooks.CheckSpace != nil {
		if err := s.hooks.CheckSpace(fileMeta.Size); err != nil {
			finish(false)
			http.Error(w, ErrInsufficientSpace.Error(), http.StatusInsufficientStorage)
			return
		}
	}
	if s.hooks.StoreFile == nil {
		finish(false)
		http.Error(w, "storage unavailable", http.StatusInternalServerError)
		return
	}
	touch := func() {
		s.mu.Lock()
		if cur, still := s.sessions[sessionID]; still && cur == sess && !cur.cancelled {
			cur.expiresAt = time.Now().Add(s.sessionTTL)
		}
		s.mu.Unlock()
	}
	rc := http.NewResponseController(w)
	lr := newLimitedHashReader(r.Body, rc, s.idleTimeout, fileMeta.Size, fileMeta.SHA256, touch)
	_, err := s.hooks.StoreFile(uploadCtx, reqSnap, fileMeta, lr)
	if err == nil {
		err = lr.Verify()
	}
	if err != nil {
		finish(false)
		switch {
		case errors.Is(err, ErrChecksumMismatch):
			http.Error(w, ErrChecksumMismatch.Error(), http.StatusUnprocessableEntity)
		case errors.Is(err, ErrSizeMismatch):
			if lr.overflow {
				http.Error(w, ErrSizeMismatch.Error(), http.StatusRequestEntityTooLarge)
			} else {
				http.Error(w, ErrSizeMismatch.Error(), http.StatusUnprocessableEntity)
			}
		case errors.Is(err, ErrInsufficientSpace):
			http.Error(w, ErrInsufficientSpace.Error(), http.StatusInsufficientStorage)
		case errors.Is(err, context.Canceled), uploadCtx.Err() != nil:
			http.Error(w, ErrCancelled.Error(), http.StatusRequestTimeout)
		case isTimeoutError(err):
			http.Error(w, ErrNoAnswer.Error(), http.StatusRequestTimeout)
		default:
			http.Error(w, "could not save file", http.StatusInternalServerError)
		}
		return
	}
	finish(true)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sessionID := r.URL.Query().Get("sessionId")
	if !IsValidOpaqueID(sessionID, MaxSessionIDBytes) {
		http.Error(w, ErrInvalidPayload.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	sess, ok := s.sessions[sessionID]
	if !ok || sess.req.SenderAddr != ip {
		s.mu.Unlock()
		http.Error(w, "invalid session", http.StatusForbidden)
		return
	}
	sess.cancelled = true
	var cancels []context.CancelFunc
	for _, f := range sess.files {
		if f.cancel != nil {
			cancels = append(cancels, f.cancel)
		}
	}
	delete(s.sessions, sessionID)
	s.sessionCount--
	s.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	if s.hooks.OnSessionCancelled != nil {
		s.hooks.OnSessionCancelled(sessionID)
	}
	w.WriteHeader(http.StatusOK)
}

// CancelAll aborts all active sessions (e.g. when Receiving is turned off or daemon stops).
func (s *Server) CancelAll() {
	s.mu.Lock()
	var cancels []context.CancelFunc
	var ids []string
	for id, sess := range s.sessions {
		sess.cancelled = true
		ids = append(ids, id)
		for _, f := range sess.files {
			if f.cancel != nil {
				cancels = append(cancels, f.cancel)
			}
		}
	}
	s.sessionCount -= len(s.sessions)
	s.sessions = make(map[string]*uploadSession)
	s.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	if s.hooks.OnSessionCancelled != nil {
		for _, id := range ids {
			s.hooks.OnSessionCancelled(id)
		}
	}
}

func (s *Server) sweepLocked(now time.Time) {
	for id, sess := range s.sessions {
		if sess.activeCount == 0 && !now.Before(sess.expiresAt) {
			sess.cancelled = true
			for _, f := range sess.files {
				if f.cancel != nil {
					f.cancel()
				}
			}
			delete(s.sessions, id)
			s.sessionCount--
			if s.hooks.OnSessionCancelled != nil {
				go s.hooks.OnSessionCancelled(id)
			}
		}
	}
}

func decodeJSONLimited(w http.ResponseWriter, r *http.Request, limit int64, timeout time.Duration, dst any) error {
	if timeout > 0 {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(timeout))
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func isTimeoutError(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	type timeouter interface{ Timeout() bool }
	var te timeouter
	return errors.As(err, &te) && te.Timeout()
}
