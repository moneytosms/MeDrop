package localsend

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SendState matches MeDrop's home.sending state names.
type SendState string

const (
	StateWaiting   SendState = "waiting"
	StateAsking    SendState = "asking"
	StateSending   SendState = "sending"
	StateDone      SendState = "done"
	StateDeclined  SendState = "declined"
	StateFailed    SendState = "failed"
	StateCancelled SendState = "cancelled"
)

// SendProgress reports live outbound send status.
type SendProgress struct {
	State   SendState
	Files   int
	Bytes   int64
	Sent    int64
	Name    string
	Kind    string
	Skipped int
	Error   string
}

// SendRequest describes files/folders or text to send to a LocalSend device.
type SendRequest struct {
	Paths []string
	Text  string
}

type preparedSendFile struct {
	id       string
	fileName string // flattened relative path with "/" for folders
	path     string // disk path; empty when text
	textData []byte
	size     int64
	fileType string
	sha256   string
	preview  string
}

// Client sends files/text and performs pinned HTTPS discovery calls to LocalSend peers.
type Client struct {
	cert            tls.Certificate
	probeCertOnce   sync.Once
	probeCert       tls.Certificate
	selfInfo        func() DeviceInfo
	dialTimeout     time.Duration
	prepareTimeout  time.Duration
	uploadTimeout   time.Duration
	maxStreams      int
	allowLoopback   bool
	hashMaxFileSize int64
}

// ClientConfig configures a Client.
type ClientConfig struct {
	Cert           tls.Certificate
	SelfInfo       func() DeviceInfo
	DialTimeout    time.Duration
	PrepareTimeout time.Duration
	UploadTimeout  time.Duration
	MaxStreams     int
	AllowLoopback  bool
}

// NewClient constructs a strict pinned HTTPS LocalSend client.
func NewClient(cfg ClientConfig) *Client {
	dt := cfg.DialTimeout
	if dt <= 0 {
		dt = 4 * time.Second
	}
	pt := cfg.PrepareTimeout
	if pt <= 0 {
		pt = 3 * time.Minute
	}
	ut := cfg.UploadTimeout
	if ut <= 0 {
		ut = DefaultIdleTimeout
	}
	ms := cfg.MaxStreams
	if ms <= 0 {
		ms = 3
	}
	return &Client{
		cert:            cfg.Cert,
		selfInfo:        cfg.SelfInfo,
		dialTimeout:     dt,
		prepareTimeout:  pt,
		uploadTimeout:   ut,
		maxStreams:      ms,
		allowLoopback:   cfg.AllowLoopback,
		hashMaxFileSize: 512 << 20, // pre-hash up to 512 MiB per file
	}
}

func (c *Client) clientCertGetter() func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	if len(c.cert.Certificate) > 0 && c.cert.PrivateKey != nil {
		cert := c.cert
		return func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &cert, nil
		}
	}
	cert := c.ephemeralProbeCert()
	if len(cert.Certificate) > 0 {
		return func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &cert, nil
		}
	}
	return nil
}

func (c *Client) ephemeralProbeCert() tls.Certificate {
	c.probeCertOnce.Do(func() {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return
		}
		serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if err != nil {
			return
		}
		tmpl := &x509.Certificate{
			SerialNumber: serial,
			Subject:      pkix.Name{CommonName: "Device"},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			return
		}
		c.probeCert = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	})
	return c.probeCert
}

// activityConn updates lastActive on every Read/Write so upload timeouts depend
// on inactivity rather than total transfer duration.
type activityConn struct {
	net.Conn
	lastActive *atomic.Int64
}

func (c activityConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.lastActive.Store(time.Now().UnixNano())
	}
	return n, err
}

func (c activityConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.lastActive.Store(time.Now().UnixNano())
	}
	return n, err
}

func (c *Client) pinnedHTTPClient(expectedFP string, timeout time.Duration) (*http.Client, *http.Transport, error) {
	return c.pinnedHTTPClientWithActivity(expectedFP, timeout, nil)
}

func (c *Client) pinnedHTTPClientWithActivity(expectedFP string, headerTimeout time.Duration, lastActive *atomic.Int64) (*http.Client, *http.Transport, error) {
	want, ok := NormalizeFingerprint(expectedFP)
	if !ok {
		return nil, nil, ErrIdentityChanged
	}
	tlsCfg := &tls.Config{
		MinVersion:           tls.VersionTLS12,
		GetClientCertificate: c.clientCertGetter(),
		InsecureSkipVerify:   true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if _, err := validPeerCert(raw); err != nil {
				return ErrIdentityChanged
			}
			got, _ := NormalizeFingerprint(CertFingerprint(raw[0]))
			if got != want {
				return ErrIdentityChanged
			}
			return nil
		},
	}
	baseDial := (&net.Dialer{Timeout: c.dialTimeout, KeepAlive: 15 * time.Second}).DialContext
	dial := baseDial
	if lastActive != nil {
		dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := baseDial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			lastActive.Store(time.Now().UnixNano())
			return activityConn{Conn: conn, lastActive: lastActive}, nil
		}
	}
	tr := &http.Transport{
		TLSClientConfig:       tlsCfg,
		DialContext:           dial,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
		MaxIdleConnsPerHost:   c.maxStreams,
		IdleConnTimeout:       15 * time.Second,
		DisableCompression:    true,
	}
	clientTimeout := headerTimeout
	if lastActive != nil {
		// Upload total duration is unbounded; inactivity is enforced per transfer.
		clientTimeout = 0
	}
	hc := &http.Client{
		Transport: tr,
		Timeout:   clientTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return hc, tr, nil
}

func verifyResponseCert(resp *http.Response, expectedFP string) error {
	want, ok := NormalizeFingerprint(expectedFP)
	if !ok || resp.TLS == nil || len(resp.TLS.PeerCertificates) != 1 {
		return ErrIdentityChanged
	}
	got, _ := NormalizeFingerprint(CertFingerprint(resp.TLS.PeerCertificates[0].Raw))
	if got != want {
		return ErrIdentityChanged
	}
	return nil
}

func peerEndpointURL(address, path string, query url.Values) string {
	u := &url.URL{
		Scheme: "https",
		Host:   address,
		Path:   path,
	}
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return u.String()
}

// FetchInfo fetches GET /api/localsend/v2/info from an HTTPS peer.
// If expectedFP is non-empty, it pins strictly to that certificate fingerprint.
// Otherwise it returns the peer's TLS certificate fingerprint as an untrusted hint.
func (c *Client) FetchInfo(ctx context.Context, addr netip.Addr, port int, expectedFP string) (Device, error) {
	if !IsAllowedPeerAddr(addr, c.allowLoopback) || port <= 0 || port > 65535 {
		return Device{}, ErrInvalidPayload
	}
	var seenFP atomic.Value
	want := ""
	if expectedFP != "" {
		norm, ok := NormalizeFingerprint(expectedFP)
		if !ok {
			return Device{}, ErrIdentityChanged
		}
		want = norm
	}
	var getClientCert func(*tls.CertificateRequestInfo) (*tls.Certificate, error)
	if cert := c.ephemeralProbeCert(); len(cert.Certificate) > 0 {
		getClientCert = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &cert, nil
		}
	}
	tlsCfg := &tls.Config{
		MinVersion:           tls.VersionTLS12,
		GetClientCertificate: getClientCert,
		InsecureSkipVerify:   true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if _, err := validPeerCert(raw); err != nil {
				return ErrIdentityChanged
			}
			got, _ := NormalizeFingerprint(CertFingerprint(raw[0]))
			if want != "" && got != want {
				return ErrIdentityChanged
			}
			seenFP.Store(got)
			return nil
		},
	}
	tr := &http.Transport{
		TLSClientConfig:       tlsCfg,
		DialContext:           (&net.Dialer{Timeout: 800 * time.Millisecond}).DialContext,
		TLSHandshakeTimeout:   1500 * time.Millisecond,
		ResponseHeaderTimeout: 1500 * time.Millisecond,
		DisableCompression:    true,
	}
	defer tr.CloseIdleConnections()
	hc := &http.Client{
		Transport:     tr,
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	hostPort := FormatHostPort(addr, port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerEndpointURL(hostPort, PathInfo, nil), nil)
	if err != nil {
		return Device{}, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Device{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Device{}, errors.New("not a LocalSend device")
	}
	var info DeviceInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, MaxInfoJSONBytes)).Decode(&info); err != nil {
		return Device{}, err
	}
	if info.MeDrop {
		return Device{}, errors.New("not a LocalSend device")
	}
	fp, _ := seenFP.Load().(string)
	if fp == "" {
		return Device{}, ErrIdentityChanged
	}
	model := SanitizeModel(info.DeviceModel)
	return Device{
		ID:          deviceIDFor(addr, port, fp),
		Alias:       SanitizeAlias(info.Alias),
		Address:     hostPort,
		Addr:        addr.Unmap(),
		Port:        port,
		Protocol:    "https",
		DeviceType:  MapDeviceType(info.DeviceType, model),
		OS:          MapOS(model),
		DeviceModel: model,
		Fingerprint: fp,
		LastSeen:    time.Now(),
	}, nil
}

// Register posts our DeviceInfo to a discovered HTTPS peer's /register endpoint,
// verifying the certificate matches expectedFP.
func (c *Client) Register(ctx context.Context, dev Device, self DeviceInfo) error {
	if !strings.EqualFold(dev.Protocol, "https") {
		return ErrPlainHTTP
	}
	hc, tr, err := c.pinnedHTTPClient(dev.Fingerprint, 3*time.Second)
	if err != nil {
		return err
	}
	defer tr.CloseIdleConnections()
	self.Version = ProtocolVersion
	self.Protocol = "https"
	self.Download = false
	body, err := json.Marshal(self)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerEndpointURL(dev.Address, PathRegister, nil), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := verifyResponseCert(resp, dev.Fingerprint); err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxInfoJSONBytes))
	return nil
}

// Send executes prepare-upload, upload, and cancel-on-abort against dev.
// Certificate fingerprint is strictly verified on every TLS handshake and response.
func (c *Client) Send(ctx context.Context, dev Device, req SendRequest, onProgress func(SendProgress)) error {
	prog := SendProgress{State: StateWaiting, Kind: "file"}
	report := func() {
		if onProgress != nil {
			onProgress(prog)
		}
	}
	fail := func(state SendState, err error) error {
		prog.State = state
		if err != nil {
			prog.Error = err.Error()
		}
		report()
		return err
	}
	if !strings.EqualFold(dev.Protocol, "https") {
		return fail(StateFailed, ErrPlainHTTP)
	}
	if _, ok := NormalizeFingerprint(dev.Fingerprint); !ok {
		return fail(StateFailed, ErrIdentityChanged)
	}
	if !IsAllowedPeerAddr(dev.Addr, c.allowLoopback) {
		return fail(StateFailed, ErrInvalidPayload)
	}
	files, skipped, kind, err := c.collectSendFiles(req)
	if err != nil {
		return fail(StateFailed, err)
	}
	prog.Kind = kind
	prog.Files = len(files)
	prog.Skipped = skipped
	if len(files) > 0 {
		prog.Name = filepath.Base(files[0].fileName)
		if kind == "text" {
			prog.Name = files[0].preview
			if len(prog.Name) > 80 {
				prog.Name = truncateUTF8(prog.Name, 80)
			}
		}
	}
	for _, f := range files {
		prog.Bytes += f.size
	}
	report()

	if ctx.Err() != nil {
		return fail(StateCancelled, ErrCancelled)
	}

	self := DeviceInfo{Alias: "MeDrop", Version: ProtocolVersion, Protocol: "https", Port: DefaultPort}
	if c.selfInfo != nil {
		self = c.selfInfo()
	}
	self.Version = ProtocolVersion
	self.Protocol = "https"
	self.Download = false

	prepFiles := make(map[string]FileMeta, len(files))
	byID := make(map[string]preparedSendFile, len(files))
	for _, f := range files {
		prepFiles[f.id] = FileMeta{
			ID:       f.id,
			FileName: f.fileName,
			Size:     f.size,
			FileType: f.fileType,
			SHA256:   f.sha256,
			Preview:  f.preview,
		}
		byID[f.id] = f
	}
	prepBody, err := json.Marshal(PrepareUploadRequest{Info: self, Files: prepFiles})
	if err != nil {
		return fail(StateFailed, err)
	}

	prepHC, prepTr, err := c.pinnedHTTPClient(dev.Fingerprint, c.prepareTimeout)
	if err != nil {
		return fail(StateFailed, err)
	}
	defer prepTr.CloseIdleConnections()

	prog.State = StateAsking
	report()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, peerEndpointURL(dev.Address, PathPrepareUpload, nil), bytes.NewReader(prepBody))
	if err != nil {
		return fail(StateFailed, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := prepHC.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return fail(StateCancelled, ErrCancelled)
		}
		if errors.Is(err, ErrIdentityChanged) {
			return fail(StateFailed, ErrIdentityChanged)
		}
		if isTimeoutError(err) {
			return fail(StateFailed, ErrNoAnswer)
		}
		return fail(StateFailed, friendlyNetError(err))
	}
	defer resp.Body.Close()
	if err := verifyResponseCert(resp, dev.Fingerprint); err != nil {
		return fail(StateFailed, ErrIdentityChanged)
	}
	switch resp.StatusCode {
	case http.StatusNoContent:
		prog.State = StateDone
		prog.Sent = prog.Bytes
		report()
		return nil
	case http.StatusUnauthorized:
		return fail(StateFailed, ErrPINRequired)
	case http.StatusForbidden:
		return fail(StateDeclined, ErrDeclined)
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return fail(StateFailed, ErrNoAnswer)
	case http.StatusConflict:
		return fail(StateFailed, ErrBusy)
	case http.StatusTooManyRequests:
		return fail(StateFailed, ErrTooManyRequests)
	case http.StatusOK:
	default:
		return fail(StateFailed, errors.New("could not start send"))
	}

	var prepResp PrepareUploadResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, MaxPrepareJSONBytes)).Decode(&prepResp); err != nil {
		return fail(StateFailed, errors.New("invalid reply from device"))
	}
	if !IsValidOpaqueID(prepResp.SessionID, MaxSessionIDBytes) {
		return fail(StateFailed, errors.New("invalid reply from device"))
	}
	if len(prepResp.Files) == 0 {
		return fail(StateDeclined, ErrDeclined)
	}

	type uploadTask struct {
		file  preparedSendFile
		token string
	}
	tasks := make([]uploadTask, 0, len(prepResp.Files))
	var acceptedBytes int64
	for fid, tok := range prepResp.Files {
		f, ok := byID[fid]
		if !ok || !IsValidOpaqueID(tok, MaxTokenBytes) {
			continue
		}
		tasks = append(tasks, uploadTask{file: f, token: tok})
		acceptedBytes += f.size
	}
	if len(tasks) == 0 {
		return fail(StateDeclined, ErrDeclined)
	}

	prog.State = StateSending
	prog.Bytes = acceptedBytes
	prog.Files = len(tasks)
	report()

	// No total-time cap on uploads; each upload tracks its own inactivity deadline.
	var dummyActivity atomic.Int64
	dummyActivity.Store(time.Now().UnixNano())
	upHC, upTr, err := c.pinnedHTTPClientWithActivity(dev.Fingerprint, c.uploadTimeout, &dummyActivity)
	if err != nil {
		return fail(StateFailed, err)
	}
	defer upTr.CloseIdleConnections()

	cancelSession := func() {
		cctx, done := context.WithTimeout(context.Background(), 2*time.Second)
		defer done()
		cHC, cTr, cerr := c.pinnedHTTPClient(dev.Fingerprint, 2*time.Second)
		if cerr != nil {
			return
		}
		defer cTr.CloseIdleConnections()
		q := url.Values{"sessionId": {prepResp.SessionID}}
		creq, cerr := http.NewRequestWithContext(cctx, http.MethodPost, peerEndpointURL(dev.Address, PathCancel, q), nil)
		if cerr != nil {
			return
		}
		cresp, cerr := cHC.Do(creq)
		if cerr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(cresp.Body, 4096))
			cresp.Body.Close()
		}
	}

	uploadCtx, stopUploads := context.WithCancelCause(ctx)
	defer stopUploads(nil)

	var sent atomic.Int64
	var progMu sync.Mutex
	addSent := func(n int64) {
		cur := sent.Add(n)
		progMu.Lock()
		prog.Sent = cur
		report()
		progMu.Unlock()
	}

	var firstErr error
	var errMu sync.Mutex
	recordErr := func(e error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = e
			stopUploads(e)
		}
		errMu.Unlock()
	}

	sem := make(chan struct{}, c.maxStreams)
	var wg sync.WaitGroup
	for _, task := range tasks {
		if uploadCtx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(t uploadTask) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-uploadCtx.Done():
				return
			}
			if e := c.uploadOne(uploadCtx, upHC, dev, prepResp.SessionID, t.file, t.token, addSent); e != nil {
				recordErr(e)
			}
		}(task)
	}
	wg.Wait()

	if firstErr != nil || ctx.Err() != nil {
		cancelSession()
		if ctx.Err() != nil {
			return fail(StateCancelled, ErrCancelled)
		}
		if errors.Is(firstErr, ErrIdentityChanged) {
			return fail(StateFailed, ErrIdentityChanged)
		}
		return fail(StateFailed, friendlyNetError(firstErr))
	}
	prog.State = StateDone
	prog.Sent = prog.Bytes
	report()
	return nil
}

type progressReader struct {
	r      io.Reader
	onRead func(int64)
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	if n > 0 && p.onRead != nil {
		p.onRead(int64(n))
	}
	return n, err
}

func (c *Client) uploadOne(ctx context.Context, hc *http.Client, dev Device, sessionID string, f preparedSendFile, token string, onBytes func(int64)) error {
	var src io.Reader
	if f.path != "" {
		file, err := os.Open(f.path)
		if err != nil {
			return errors.New("could not read file")
		}
		defer file.Close()
		src = io.LimitReader(file, f.size)
	} else {
		src = bytes.NewReader(f.textData)
	}
	return c.uploadOneReader(ctx, hc, dev, sessionID, f, token, src, onBytes)
}

func (c *Client) uploadOneReader(ctx context.Context, hc *http.Client, dev Device, sessionID string, f preparedSendFile, token string, src io.Reader, onBytes func(int64)) error {
	var lastActive atomic.Int64
	lastActive.Store(time.Now().UnixNano())
	touch := func(n int64) {
		lastActive.Store(time.Now().UnixNano())
		if onBytes != nil {
			onBytes(n)
		}
	}
	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()
	var timedOut atomic.Bool
	if c.uploadTimeout > 0 {
		done := make(chan struct{})
		defer close(done)
		interval := c.uploadTimeout / 4
		if interval < 10*time.Millisecond {
			interval = 10 * time.Millisecond
		}
		if interval > time.Second {
			interval = time.Second
		}
		go func() {
			tk := time.NewTicker(interval)
			defer tk.Stop()
			for {
				select {
				case <-done:
					return
				case <-reqCtx.Done():
					return
				case now := <-tk.C:
					if now.UnixNano()-lastActive.Load() >= c.uploadTimeout.Nanoseconds() {
						timedOut.Store(true)
						cancelReq()
						return
					}
				}
			}
		}()
	}

	body := &progressReader{r: src, onRead: touch}
	q := url.Values{
		"sessionId": {sessionID},
		"fileId":    {f.id},
		"token":     {token},
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, peerEndpointURL(dev.Address, PathUpload, q), body)
	if err != nil {
		return err
	}
	req.ContentLength = f.size
	if f.fileType != "" {
		req.Header.Set("Content-Type", f.fileType)
	}
	resp, err := hc.Do(req)
	if err != nil {
		if timedOut.Load() {
			return ErrNoAnswer
		}
		if errors.Is(err, ErrIdentityChanged) {
			return ErrIdentityChanged
		}
		return err
	}
	defer resp.Body.Close()
	if err := verifyResponseCert(resp, dev.Fingerprint); err != nil {
		return ErrIdentityChanged
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusForbidden:
		return ErrDeclined
	case http.StatusUnprocessableEntity:
		return ErrChecksumMismatch
	case http.StatusConflict:
		return ErrBusy
	default:
		return errors.New("send failed")
	}
}

func (c *Client) collectSendFiles(req SendRequest) ([]preparedSendFile, int, string, error) {
	if req.Text != "" && len(req.Paths) == 0 {
		if len(req.Text) > MaxTextBytes {
			return nil, 0, "text", errors.New("text is too large")
		}
		data := []byte(req.Text)
		sum := sha256.Sum256(data)
		preview := req.Text
		if len(preview) > MaxPreviewBytes {
			preview = truncateUTF8(preview, MaxPreviewBytes)
		}
		return []preparedSendFile{{
			id:       randomHex(16),
			fileName: "message.txt",
			textData: data,
			size:     int64(len(data)),
			fileType: "text/plain",
			sha256:   hex.EncodeToString(sum[:]),
			preview:  preview,
		}}, 0, "text", nil
	}
	if len(req.Paths) == 0 || len(req.Paths) > MaxFilesPerSession {
		return nil, 0, "file", errors.New("choose files to send")
	}
	var out []preparedSendFile
	var totalBytes int64
	skipped := 0
	for _, rawPath := range req.Paths {
		abs, err := filepath.Abs(rawPath)
		if err != nil {
			return nil, 0, "file", errors.New("invalid file path")
		}
		rootInfo, err := os.Lstat(abs)
		if err != nil {
			return nil, 0, "file", errors.New("file not found")
		}
		if !rootInfo.IsDir() && !rootInfo.Mode().IsRegular() {
			return nil, 0, "file", errors.New("only regular files and folders can be sent")
		}
		err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if p != abs && strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() {
				if p != abs {
					skipped++
					return nil
				}
				return errors.New("only regular files and folders can be sent")
			}
			if len(out) >= MaxFilesPerSession {
				return errors.New("too many files")
			}
			size := info.Size()
			if size > MaxFileBytes || totalBytes > MaxTotalSessionBytes-size {
				return errors.New("files are too large to send together")
			}
			totalBytes += size
			var fileName string
			if rootInfo.IsDir() {
				rel, err := filepath.Rel(abs, p)
				if err != nil {
					return err
				}
				// Flatten folders the way LocalSend does: rootFolder/sub/file.ext using "/".
				joined := filepath.ToSlash(filepath.Join(filepath.Base(abs), rel))
				parts := strings.Split(joined, "/")
				for i := range parts {
					parts[i] = SanitizeSegment(parts[i])
				}
				fileName = strings.Join(parts, "/")
			} else {
				fileName = SanitizeSegment(filepath.Base(p))
			}
			digest := ""
			if size <= c.hashMaxFileSize {
				if sum, err := hashFileSHA256(p); err == nil {
					digest = sum
				}
			}
			out = append(out, preparedSendFile{
				id:       randomHex(16),
				fileName: fileName,
				path:     p,
				size:     size,
				fileType: detectFileType(fileName),
				sha256:   digest,
			})
			return nil
		})
		if err != nil {
			return nil, 0, "file", err
		}
	}
	if len(out) == 0 {
		return nil, 0, "file", errors.New("no files found")
	}
	return out, skipped, "file", nil
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func detectFileType(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if ext != "" {
		if m := mime.TypeByExtension(ext); m != "" {
			if base, _, ok := strings.Cut(m, ";"); ok {
				return strings.TrimSpace(base)
			}
			return m
		}
	}
	return "application/octet-stream"
}

func friendlyNetError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, ErrPINRequired),
		errors.Is(err, ErrDeclined),
		errors.Is(err, ErrIdentityChanged),
		errors.Is(err, ErrPlainHTTP),
		errors.Is(err, ErrBusy),
		errors.Is(err, ErrTooManyRequests),
		errors.Is(err, ErrNoAnswer),
		errors.Is(err, ErrCancelled),
		errors.Is(err, ErrChecksumMismatch),
		errors.Is(err, ErrSizeMismatch):
		return err
	}
	if strings.Contains(err.Error(), ErrIdentityChanged.Error()) {
		return ErrIdentityChanged
	}
	if isTimeoutError(err) {
		return ErrNoAnswer
	}
	return errors.New("could not reach device")
}
