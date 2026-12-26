package browser

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

func Serve(ctx context.Context, path string, announce func(string)) error {
	return serve(ctx, path, "127.0.0.1:0", "", "", "", 0, nil, nil, nil, announceLinks(announce))
}

func ServeTLS(ctx context.Context, path, bindAddr, cert, key string, announce func(string)) error {
	return ServeTLSWithUploads(ctx, path, bindAddr, cert, key, "", announce)
}

func ServeTLSWithUploads(ctx context.Context, path, bindAddr, cert, key, uploadDir string, announce func(string)) error {
	return ServeTLSWithLinks(ctx, path, bindAddr, cert, key, uploadDir, 0, announceLinks(announce))
}

func announceLinks(announce func(string)) func(string, string) error {
	return func(download, upload string) error {
		announce(download)
		if upload != "" {
			announce(upload)
		}
		return nil
	}
}

// ServeTLSWithLinks announces the two capabilities before accepting requests.
// A setup error from publish aborts the share without keeping the listener open.
func ServeTLSWithLinks(ctx context.Context, path, bindAddr, cert, key, uploadDir string, limit uint64, publish func(download, upload string) error) error {
	if err := validateTLSOptions(bindAddr, cert, key); err != nil {
		return err
	}
	return serve(ctx, path, bindAddr, cert, key, uploadDir, limit, nil, nil, nil, publish)
}

func serve(ctx context.Context, path, bindAddr, cert, key, uploadDir string, limit uint64, preview *contentPreview, identity *TLSIdentity, uploadRoot *os.Root, publish func(download, upload string) error) error {
	var f *os.File
	var fi os.FileInfo
	var e error
	fileName := ""
	if path != "" || preview == nil {
		f, e = os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		fi, e = f.Stat()
		if e != nil {
			return e
		}
		if !fi.Mode().IsRegular() {
			return errors.New("browser sharing requires a regular file")
		}
		fileName = filepath.Base(path)
	}
	var b [24]byte
	if _, e = rand.Read(b[:]); e != nil {
		return e
	}
	token := "/" + hex.EncodeToString(b[:])
	scheme := "http"
	var configs *tls.Config
	if identity != nil {
		if identity.bind != bindAddr || !identity.validNow() {
			return errors.New("prepared private HTTPS identity unavailable")
		}
		scheme = "https"
		configs = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{identity.cert}}
	} else if cert != "" {
		pair, e := tls.LoadX509KeyPair(cert, key)
		if e != nil {
			return e
		}
		host, _, _ := net.SplitHostPort(bindAddr)
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil || leaf.VerifyHostname(host) != nil {
			return errors.New("TLS certificate must contain the listen IP in its subject alternative names")
		}
		scheme = "https"
		configs = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}
	}
	l, e := net.Listen("tcp", bindAddr)
	if e != nil {
		return e
	}
	defer l.Close()
	mux := http.NewServeMux()
	deadline, _ := ctx.Deadline()
	uploadRoute := ""
	if uploadRoot != nil || uploadDir != "" {
		dir := uploadRoot
		if dir == nil {
			var e error
			dir, e = os.OpenRoot(uploadDir)
			if e != nil {
				return e
			}
			defer dir.Close()
		}
		if configs == nil {
			return errors.New("uploads require HTTPS")
		}
		var uploadToken [24]byte
		if _, e = rand.Read(uploadToken[:]); e != nil {
			return e
		}
		uploadRoute = "/upload/" + hex.EncodeToString(uploadToken[:])
		stopUploads := registerUpload(mux, dir, uploadRoute, l.Addr().String(), deadline)
		defer stopUploads()
	}
	var remaining atomic.Uint64
	remaining.Store(limit)
	if preview != nil {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			ShareHeaders(w)
			http.Error(w, "Share unavailable. This link may be invalid or expired. Ask the sender for a new link.", http.StatusNotFound)
		})
	}
	mux.HandleFunc(token, func(w http.ResponseWriter, r *http.Request) {
		ShareHeaders(w)
		if r.Host != l.Addr().String() {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if preview != nil {
			if !time.Now().Before(preview.Expires) {
				http.Error(w, "Share expired. Ask the sender for a new link.", http.StatusGone)
				return
			}
			if r.URL.RawQuery != "download=1" || f == nil {
				data := pageData{Content: preview, Name: fileName, Limited: limit != 0, Remaining: remaining.Load()}
				if fi != nil {
					data.Size = fi.Size()
				}
				renderContentPage(w, r, data)
				return
			}
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fileName}))
		w.Header().Set("Content-Type", "application/octet-stream")
		if limit != 0 && r.URL.RawQuery != "download=1" {
			renderLimitedPage(w, r, filepath.Base(path), fi.Size(), remaining.Load(), deadline)
			return
		}
		if limit != 0 {
			serveLimited(w, r, f, fi.Size(), &remaining)
			return
		}
		if r.URL.RawQuery == "view=1" {
			w.Header().Del("Content-Disposition")
			if r.Method == http.MethodHead {
				pageHeaders(w)
			} else {
				renderPage(w, false, filepath.Base(path), fi.Size(), deadline)
			}
			return
		}
		http.ServeContent(w, r, filepath.Base(path), fi.ModTime(), io.NewSectionReader(f, 0, fi.Size()))
	})
	s := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10}
	defer s.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-done:
		}
	}()
	base := scheme + "://" + l.Addr().String()
	var upload string
	if uploadRoute != "" {
		upload = base + uploadRoute
	}
	if err := publish(base+token, upload); err != nil {
		return err
	}
	if configs != nil {
		l = tls.NewListener(l, configs)
	}
	e = s.Serve(l)
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}

// ShareHeaders sets what every temporary page answers with.
func ShareHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
}

func serveLimited(w http.ResponseWriter, r *http.Request, f *os.File, size int64, remaining *atomic.Uint64) {
	w.Header().Set("Accept-Ranges", "none")
	fail := func(code int, message string) {
		w.Header().Del("Content-Disposition")
		w.Header().Del("Content-Type")
		http.Error(w, message, code)
	}
	if remaining.Load() == 0 {
		fail(http.StatusGone, "This link has no download attempts left.")
		return
	}
	if r.Header.Get("Range") != "" {
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
		fail(http.StatusRequestedRangeNotSatisfiable, "This link only supports full downloads. Request the whole file.")
		return
	}
	for _, header := range []string{"If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "If-Range"} {
		if r.Header.Get(header) != "" {
			fail(http.StatusBadRequest, "This link only supports unconditional downloads.")
			return
		}
	}
	if strings.Contains(strings.ToLower(r.Header.Get("Sec-Purpose")+" "+r.Header.Get("Purpose")), "prefetch") {
		fail(http.StatusBadRequest, "Open the receive screen to download this file.")
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		return
	}
	if r.Context().Err() != nil {
		return
	}
	for {
		slot := remaining.Load()
		if slot == 0 {
			fail(http.StatusGone, "This link has no download attempts left.")
			return
		}
		if remaining.CompareAndSwap(slot, slot-1) {
			break
		}
	}
	// Consume before exposing any bytes. An interrupted response must not
	// replenish the allowance; bytes may already have reached the recipient.
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.NewSectionReader(f, 0, size))
}

const maxUpload = 64 << 20

func registerUpload(mux *http.ServeMux, dir *os.Root, route, host string, deadline time.Time) func() {
	var lifecycle sync.Mutex
	var inFlight sync.WaitGroup
	closing := false
	expired := func() bool { return !deadline.IsZero() && !time.Now().Before(deadline) }
	occupied := make(chan struct{}, 1)
	var finished atomic.Bool
	mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
		lifecycle.Lock()
		if closing {
			lifecycle.Unlock()
			renderUploadResult(w, deadline, http.StatusGone, "expired")
			return
		}
		inFlight.Add(1)
		lifecycle.Unlock()
		defer inFlight.Done()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		if r.Host != host {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		if expired() || r.Context().Err() != nil {
			renderUploadResult(w, deadline, http.StatusGone, "expired")
			return
		}
		switch r.Method {
		case "GET":
			if finished.Load() {
				renderUploadResult(w, deadline, http.StatusGone, "used")
				return
			}
			// no-referrer can serialize Origin as null for native browser POSTs.
			// Keep the same-origin exception only on the live form.
			w.Header().Set("Referrer-Policy", "same-origin")
			renderPage(w, true, "", 0, deadline)
		case "POST":
			if val := r.Header.Get("Origin"); val != "" {
				origin, e := url.Parse(val)
				if e != nil || origin.Scheme != "https" || origin.Host != host {
					http.Error(w, "wrong origin", http.StatusForbidden)
					return
				}
			}
			acceptsHTML := wantsUploadHTML(r)
			failUpload := func(status int, state, plain string) {
				if acceptsHTML {
					renderUploadResult(w, deadline, status, state)
					return
				}
				http.Error(w, plain, status)
			}
			select {
			case occupied <- struct{}{}:
				defer func() { <-occupied }()
			default:
				failUpload(http.StatusTooManyRequests, "busy", "upload busy")
				return
			}
			if finished.Load() {
				failUpload(http.StatusGone, "used", "upload already used")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(8<<10))
			defer r.Body.Close()
			reader, e := r.MultipartReader()
			if e != nil {
				failUpload(http.StatusBadRequest, "invalid", "invalid upload")
				return
			}
			part, e := reader.NextPart()
			if e != nil || part.FormName() != "file" || part.FileName() == "" {
				failUpload(http.StatusBadRequest, "invalid", "choose one file")
				return
			}
			name := strings.Map(func(x rune) rune {
				if x > 127 || unicode.IsControl(x) || strings.ContainsRune(`<>:"/\|?*`, x) {
					return '_'
				}
				return x
			}, part.FileName())
			name = strings.Trim(name, " .")
			if len(name) > 96 {
				name = name[:96]
			}
			if name == "" {
				name = "file"
			}
			var nonce [12]byte
			if _, e = rand.Read(nonce[:]); e != nil {
				failUpload(http.StatusInternalServerError, "storage", "cannot start upload")
				return
			}
			id := hex.EncodeToString(nonce[:])
			tmp := "upload-" + id + ".partial"
			dst := "upload-" + id + "-" + name
			f, e := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				failUpload(http.StatusInternalServerError, "storage", "cannot save upload")
				return
			}
			defer dir.Remove(tmp)
			count, copyErr := io.Copy(f, io.LimitReader(part, maxUpload+1))
			syncErr := f.Sync()
			closeErr := f.Close()
			if count > maxUpload || copyErr != nil {
				failUpload(http.StatusRequestEntityTooLarge, "too-large-or-interrupted", "upload too large or interrupted")
				return
			}
			if _, e = reader.NextPart(); e != io.EOF {
				failUpload(http.StatusBadRequest, "invalid", "choose one file")
				return
			}
			if expired() || r.Context().Err() != nil {
				failUpload(http.StatusGone, "expired", "upload share expired or stopped")
				return
			}
			if syncErr != nil || closeErr != nil || dir.Link(tmp, dst) != nil {
				failUpload(http.StatusInternalServerError, "storage", "cannot publish upload")
				return
			}
			finished.Store(true)
			if acceptsHTML {
				renderUploadResult(w, deadline, http.StatusCreated, "received")
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, "File received.\n")
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	return func() { lifecycle.Lock(); closing = true; lifecycle.Unlock(); inFlight.Wait() }
}
