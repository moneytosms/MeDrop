package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"deviceshare/internal/routepolicy"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	satomic "sync/atomic"
	"time"
	"unicode"

	"deviceshare/internal/clipboard"
	"deviceshare/internal/discovery"
)

type Permissions struct {
	Files     bool `json:"files"`
	Text      bool `json:"text"`
	Clipboard bool `json:"clipboard"`
}

func (p Peer) allows(kind string) bool {
	if p.Permissions == nil {
		return true
	}
	switch kind {
	case "file":
		return p.Permissions.Files
	case "text", "url":
		return p.Permissions.Text
	case "clipboard":
		return p.Permissions.Clipboard
	}
	return false
}

type Peer struct {
	Name          string       `json:"name"`
	Address       string       `json:"address"`
	Fingerprint   string       `json:"fingerprint"`
	Endpoints     []string     `json:"endpoints,omitempty"`
	Permissions   *Permissions `json:"permissions,omitempty"`
	Device        string       `json:"device,omitempty"` // phone, tablet or computer, for its picture only
	Label         string       `json:"label,omitempty"`
	Kind          string       `json:"kind,omitempty"` // what its owner said it is
	RemoteName    string       `json:"remote_name,omitempty"`
	OS            string       `json:"os,omitempty"`
	RemotePicture string       `json:"remote_picture,omitempty"`
	CustomPicture string       `json:"custom_picture,omitempty"`
}
type Job struct {
	// Volatile classification of the last attempt; not persisted or accepted
	// from callers. A restart waits for ordinary backoff and reclassifies.
	networkRetryEligible bool
	awaitingSince        time.Time // first time the receiver asked its user
	sendAttempt          string    // volatile per-dispatch ID used to scope authenticated cancel
	sums                 *sumCache
	Spooled              bool         `json:"spooled,omitempty"`
	TargetFingerprint    string       `json:"target_fingerprint"`
	ID                   string       `json:"id"`
	Peer                 string       `json:"peer"`
	Paths                []string     `json:"paths"`
	Text                 string       `json:"text"`
	Kind                 string       `json:"kind"`
	Status               string       `json:"status"`
	Error                string       `json:"error,omitempty"`
	Attempts             int          `json:"attempts"`
	Next                 time.Time    `json:"next"`
	Created              time.Time    `json:"created,omitzero"`
	Expires              *time.Time   `json:"expires,omitempty"`
	Files                []File       `json:"files,omitempty"`
	Results              []FileResult `json:"results,omitempty"`
	Skipped              int          `json:"skipped,omitempty"` // symlinks and other non-regular files left out of folders
}
type File struct {
	ExpectedSHA256 string `json:"expected_sha256,omitempty"` // Immutable snapshot commitment, not the source mtime.
	Relative       string `json:"relative,omitempty"`
	Path           string `json:"path"`
	Name           string `json:"name"`
	Size           int64  `json:"size"`
	Digest         string `json:"digest"`
	Outcome        string `json:"outcome,omitempty"`
	StoredAs       string `json:"stored_as,omitempty"`
}
type FileResult struct {
	Name     string `json:"name"`
	Outcome  string `json:"outcome"`
	StoredAs string `json:"stored_as,omitempty"`
}
type Item struct {
	Dismissed   bool      `json:"dismissed,omitempty"` // Preserve completed-transfer receipts after hiding the inbox row.
	TransferKey string    `json:"transfer_key"`
	Digest      string    `json:"digest"`
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	Kind        string    `json:"kind"`
	Size        int64     `json:"size"`
	Sender      string    `json:"sender"`
	Received    time.Time `json:"received"`
	HiddenAt    int64     `json:"hidden_at,omitempty"` // Unix seconds.
}
type db struct {
	Watches      map[string]SyncWatch
	Grants       map[string]SyncGrant
	Peers        map[string]Peer
	BlockedPeers map[string]BlockedPeer `json:"BlockedPeers,omitempty"`
	PeerBook     peerBook
	Queue        []Job
	Inbox        []Item
	Config       DaemonConfig `json:"Config,omitempty"`
}
type daemon struct {
	flush                   flushGroup // shared disk flushes for arriving files
	defaultLabel            string     // startup device name, immutable after Run starts
	label                   string     // this device's name as others see it; guarded by mu
	fixedAddress            string     // set unless auto chooses the addresses
	auto                    *autoListener
	nearby                  nearbyPairing
	live                    liveState
	runCtx                  context.Context
	background              sync.WaitGroup
	routePolicy             routepolicy.Policy
	remote                  remoteState
	guest                   guestState
	localSend               localSendState
	update                  updateState
	reachabilityMu          sync.Mutex
	reachabilityGeneration  uint64
	reachability            map[string]reachabilityCacheEntry
	scopedDiscovery         *discovery.ScopedDiscovery
	tailscaleInventory      tailscaleInventoryCache
	tailscaleShareGrants    map[string]tailscaleShareGrant
	pairingOffers           pairingOffers
	remotePairing           remotePairingControl
	shared                  sharedClipboard
	clipboardOffer          *clipboardOffer
	clipboardFileRequest    *clipboardFileRequest
	clipboardAutoGeneration uint64
	clipboardReviewRevision string
	clipboardSourceTicket   clipboardSourceTicket
	clipboardSourceGate     clipboard.AutoGate
	clipboardSourceReceive  clipboardSourceReceive
	stdinMu                 sync.Mutex
	outgoingSyncMu          sync.Mutex
	syncCreateLocalMu       sync.Mutex
	syncCreateLocal         map[string]localSyncCreateTicket
	syncCreateLocalBusy     int
	localCreateBatches      localCreateBatches
	syncReviewMu            sync.Mutex
	syncCreates             syncCreateRecords
	syncCreateBatches       syncCreateBatches
	watchID                 string
	watchCancel             context.CancelFunc
	syncMu                  sync.Mutex
	syncAsks                syncAskState
	mu                      sync.Mutex
	storeMu                 sync.Mutex
	store                   *sqliteStore
	receiptStoreReady       bool         // protected by mu; true only after a successful full snapshot save
	receipts                receiptIndex // protected by mu; immutable receipt identity/path positions
	dir                     string
	data                    db
	cert                    tls.Certificate
	inbound                 chan struct{}
	root                    *os.Root
	active                  map[string]struct{}
	lanes                   map[string]*laneJoin // by staged file, while its lanes may join
	bundles                 satomic.Int32        // being received
	queueChanged            chan struct{}        // Broadcast generation; guarded by mu.
	jobCancels              map[string]context.CancelFunc
	activeSends             map[string]activeSend
	cancelledAttempts       map[cancelKey]time.Time
	publishedAttempts       map[cancelKey]publishedAttempt
	outbound                map[string]*transferProgress // Local progress by exact active job ID.

	incomingApprovalGeneration uint64
	incomingPolicyRevision     string
	incomingApprovals          map[string]incomingNotice
	incomingGrants             map[string]*incomingGrant // by sender and transfer
}

func fingerprint(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func random() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func atomic(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	c := f.Close()
	if e == nil {
		e = c
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func (d *daemon) save() error {
	// Any failed snapshot may leave other in-memory changes pending. A receipt
	// must not bypass their persistence until a full snapshot succeeds again.
	d.receiptStoreReady = false
	d.storeMu.Lock()
	if d.store == nil {
		st, err := openStore(d.dir)
		if err != nil {
			d.storeMu.Unlock()
			return err
		}
		// Prime the diff cache from any existing state so this save does not
		// leave unrelated rows behind.
		if _, err := st.load(); err != nil {
			st.Close()
			d.storeMu.Unlock()
			return err
		}
		d.store = st
	}
	st := d.store
	d.storeMu.Unlock()
	err := st.save(d.data)
	d.receiptStoreReady = err == nil
	return err
}
func (d *daemon) peerByFingerprint(fp string) (Peer, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range d.data.Peers {
		if p.Fingerprint == fp {
			return p, true
		}
	}
	return Peer{}, false
}
func validCert(raw [][]byte) error {
	if len(raw) != 1 {
		return errors.New("exactly one certificate required")
	}
	c, e := x509.ParseCertificate(raw[0])
	if e != nil {
		return e
	}
	now := time.Now()
	if now.Before(c.NotBefore) || now.After(c.NotAfter) {
		return errors.New("certificate expired or not yet valid")
	}
	return nil
}
func Run(ctx context.Context, dir, listen, name string) error {
	return RunWithDiscovery(ctx, dir, listen, name, "")
}

// RunWithDiscovery enables a bounded explicit scoped LAN adapter for this
// daemon invocation only. Existing API callers use Run, which never advertises.
func RunWithDiscovery(ctx context.Context, dir, listen, name, discoveryInterface string) error {
	return RunWithNetworkPolicy(ctx, dir, listen, name, discoveryInterface, routepolicy.Policy{})
}

// RunWithNetworkPolicy enforces the selected native outbound CIDRs for the
// entire daemon lifetime. No mutable policy or cached connection can bypass it.
func RunWithNetworkPolicy(ctx context.Context, dir, listen, name, discoveryInterface string, policy routepolicy.Policy) error {
	if discoveryInterface != "" {
		if err := discovery.ValidateScopedDiscovery(listen, discoveryInterface); err != nil {
			return err
		}
	}
	if dir == "" || name == "" {
		return errors.New("state and name required")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	if info, e := os.Lstat(dir); e != nil || !info.IsDir() {
		return errors.New("state must be a real directory")
	} else if e = os.Chmod(dir, 0700); e != nil {
		return e
	}
	unlock, e := lockState(filepath.Join(dir, "running.lock"))
	if e != nil {
		return fmt.Errorf("state locked: %w", e)
	}
	defer unlock()
	d := &daemon{routePolicy: policy, dir: dir, inbound: make(chan struct{}, inboundSlots), active: make(map[string]struct{}), jobCancels: make(map[string]context.CancelFunc), outbound: make(map[string]*transferProgress)}
	store, e := openStore(dir)
	if e != nil {
		return e
	}
	d.store = store
	defer store.Close()
	if d.data, e = store.load(); e != nil {
		return e
	}
	normalizeLoadedDB(&d.data)
	if err := store.pruneClipboardHistory(ctx, d.data.Config.Clipboard, time.Now()); err != nil {
		return errors.New("could not prepare clipboard history")
	}
	for i := range d.data.Queue {
		if d.data.Queue[i].Status == "sending" {
			d.data.Queue[i].Status = "queued"
		}
	}
	d.cert, e = identity(dir)
	if e != nil {
		return e
	}
	for _, p := range []string{"inbox", ".partial"} {
		if e = os.MkdirAll(filepath.Join(dir, p), 0700); e != nil {
			return e
		}
	}
	d.root, e = os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer d.root.Close()
	if e = d.sweepStreamSpool(); e != nil {
		return e
	}
	d.sweepBundles()
	d.sweepUpdates()
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	d.defaultLabel = discovery.DisplayLabel(name)
	d.label = d.defaultLabel
	if d.data.Config.SelfName != "" {
		d.label = d.data.Config.SelfName
	}
	var pl net.Listener
	if listen != ListenAuto {
		host, _, splitErr := net.SplitHostPort(listen)
		ip := net.ParseIP(strings.SplitN(host, "%", 2)[0])
		if splitErr != nil || host == "" || (ip != nil && ip.IsUnspecified()) {
			return errors.New("peer listener requires an explicit bind address; wildcard prohibited")
		}
		if pl, e = net.Listen("tcp", listen); e != nil {
			return e
		}
		defer pl.Close()
		d.fixedAddress = pl.Addr().String()
	}
	cl, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer cl.Close()
	token := random()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d.remotePairing.ctx = ctx
	d.runCtx = ctx
	if discoveryInterface != "" {
		d.scopedDiscovery, e = discovery.StartScopedDiscovery(ctx, name, pl.Addr().String(), discoveryInterface)
		if e != nil {
			return e
		}
		defer d.scopedDiscovery.Stop()
	}
	servePeer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The one gate for every peer request. Trust is read again here, so a
		// removed device loses access on connections it already has open.
		if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
			http.NotFound(w, r)
			return
		}
		pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
		d.mu.Lock()
		_, blocked := d.data.BlockedPeers[pin]
		d.mu.Unlock()
		if blocked {
			http.Error(w, "not paired", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, pairPathPrefix) {
			d.receivePairing(w, r, pin)
			return
		}
		if _, ok := d.peerByFingerprint(pin); !ok {
			http.Error(w, "not paired", http.StatusForbidden)
			return
		}
		pw := &peerStatusWriter{ResponseWriter: w}
		defer func() {
			if pw.ok {
				d.notePairedPeerReady(pin, r.RemoteAddr)
			}
		}()
		w = pw
		if r.URL.Path == peerProfilePath {
			d.receiveProfile(w, r, pin)
			return
		}
		if r.URL.Path == peerCancelPath {
			d.receiveCancel(w, r, pin)
			return
		}
		if r.URL.Path == peerProfilePicturePath {
			d.receiveProfilePicture(w, r, pin)
			return
		}
		if r.URL.Path == peerRemotePath {
			d.receiveRemoteSecret(w, r, pin)
			return
		}
		if r.URL.Path == peerTailscaleHintsPath {
			d.receiveTailscaleHints(w, r)
			return
		}
		if r.URL.Path == peerDeviceInfoPath {
			d.receiveDeviceInfo(w, r)
			return
		}
		if r.URL.Path == peerReachabilityPath {
			d.receiveReachability(w, r)
			return
		}
		if r.URL.Path == peerSharedClipboardPath {
			d.receiveSharedClipboard(w, r, pin)
			return
		}
		if r.URL.Path == peerClipboardFileRequestPath {
			d.receiveClipboardFileRequest(w, r)
			return
		}
		if r.URL.Path == peerClipboardSourceNoticePath {
			d.receiveClipboardSourceNotice(w, r)
			return
		}
		if r.URL.Path == peerClipboardSourceAcceptPath {
			d.receiveClipboardSourceAccept(w, r)
			return
		}
		if r.URL.Path == peerPendingRichInspect || r.URL.Path == peerPendingRichAccept {
			d.receivePendingRich(w, r)
			return
		}
		if r.URL.Path == peerClipboardPendingPath || r.URL.Path == peerClipboardDeclinePath || r.URL.Path == peerClipboardAcceptPendingPath {
			d.receiveClipboardPending(w, r)
			return
		}
		if r.URL.Path == "/peer/v1/clipboard/pull" {
			d.receiveClipboard(w, r)
			return
		}
		if r.URL.Path == peerSyncPrepareBatchPath || r.URL.Path == peerSyncApplyBatchPath {
			d.receiveSyncCreateBatch(w, r)
			return
		}
		if r.URL.Path == peerSyncCreateResultPath {
			d.receiveSyncCreateResult(w, r)
			return
		}
		if r.URL.Path == peerSyncPrepareCreatePath || r.URL.Path == peerSyncApplyCreatePath {
			d.receiveGuardedSyncCreate(w, r)
			return
		}
		if r.URL.Path == peerSyncCreateReviewPath {
			d.receiveSyncCreateReview(w, r)
			return
		}
		if r.URL.Path == peerSyncAskPath {
			d.receiveSyncAsk(w, r, pin)
			return
		}
		if r.URL.Path == "/peer/v1/sync" {
			d.receiveSync(w, r)
			return
		}
		d.receive(w, r)
	})
	newPeerServer := func() *http.Server {
		return &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, Handler: servePeer, ErrorLog: log.New(io.Discard, "", 0),
			ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192, TLSConfig: d.peerTLS()}
	}
	peer := newPeerServer()
	if pl == nil {
		d.auto = &autoListener{open: map[string]*openListener{}, label: d.selfLabel(), serve: newPeerServer}
	}
	control := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 8192, IdleTimeout: 15 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != cl.Addr().String() || r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "forbidden", 403)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/v1/stop" {
			emit(w, map[string]bool{"ok": true})
			cancel()
			return
		}
		d.control(w, r, Peer{Name: d.selfLabel(), Address: d.selfAddress(), Fingerprint: d.ownPin()})
	})}
	for k, v := range map[string]string{"control.token": token, "control.addr": cl.Addr().String()} {
		p := filepath.Join(dir, k)
		if e = atomic(p, []byte(v)); e != nil {
			return e
		}
		defer os.Remove(p)
	}
	done := make(chan error, 2)
	autoDone := make(chan struct{})
	if pl != nil {
		close(autoDone)
		go func() { done <- peer.ServeTLS(pl, "", "") }()
	} else {
		go func() { defer close(autoDone); d.auto.run(ctx, d) }()
	}
	go func() { done <- control.Serve(cl) }()
	d.loadRemote()
	d.background.Go(func() { d.remoteLoop(ctx, newPeerServer) })
	jobs := make(chan struct{})
	watchDone := make(chan struct{})
	networkRetryDone := make(chan struct{})
	go func() { defer close(networkRetryDone); d.networkRetryLoop(ctx) }()
	sharedTailscaleDone := make(chan struct{})
	go func() { defer close(sharedTailscaleDone); d.refreshSharedTailscale(ctx) }()
	historyDone := make(chan struct{})
	go func() { defer close(historyDone); d.sweepClipboardHistory(ctx) }()
	createResultsDone := make(chan struct{})
	go func() { defer close(createResultsDone); store.sweepSyncCreateResults(ctx) }()
	go func() { defer close(watchDone); d.watchLoop(ctx) }()
	d.background.Go(func() { d.runLocalSend(ctx) })
	go func() { defer close(jobs); d.work(ctx) }()
	select {
	case <-ctx.Done():
	case e = <-done:
		cancel()
	}
	shutdown, s := context.WithTimeout(context.Background(), 3*time.Second)
	defer s()
	_ = control.Shutdown(shutdown)
	_ = peer.Shutdown(shutdown)
	_ = peer.Close()
	d.syncCreates.close()
	d.syncCreateBatches.close()
	<-jobs
	<-watchDone
	<-networkRetryDone
	<-sharedTailscaleDone
	<-historyDone
	<-createResultsDone
	<-autoDone
	d.background.Wait()
	d.mu.Lock()
	d.clearClipboardOffer()
	d.resetClipboardSourceReceiveLocked()
	d.mu.Unlock()
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}
func emit(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	a := json.NewDecoder(r.Body)
	a.DisallowUnknownFields()
	if e := a.Decode(v); e != nil || a.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid payload", 400)
		return false
	}
	return true
}
func safeName(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 240 || strings.ContainsAny(s, "/\\:\x00") || strings.TrimRight(s, " .") != s {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || strings.ContainsRune("<>\"|?*", c) {
			return false
		}
	}
	b := strings.ToUpper(strings.TrimRight(strings.SplitN(s, ".", 2)[0], " ."))
	for _, reserved := range []string{"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³"} {
		if b == reserved {
			return false
		}
	}
	if b == "CON" || b == "PRN" || b == "AUX" || b == "NUL" || len(b) == 4 && (strings.HasPrefix(b, "COM") || strings.HasPrefix(b, "LPT")) && b[3] >= '0' && b[3] <= '9' {
		return false
	}
	return true
}
func peerURL(address, path string) string {
	return (&url.URL{Scheme: "https", Host: address, Path: path}).String()
}

func validEndpoint(ep string) bool {
	if len(ep) > 320 || strings.ContainsAny(ep, " /\\@?#\r\n\t") {
		return false
	}
	host, port, e := net.SplitHostPort(ep)
	pp, pe := strconv.Atoi(port)
	return e == nil && pe == nil && host != "" && pp > 0 && pp <= 65535
}
func safeRelative(s string) bool {
	if len(s) > 1024 {
		return false
	}
	parts := strings.Split(s, "/")
	if len(parts) > 24 {
		return false
	}
	for _, p := range parts {
		if !safeName(p) {
			return false
		}
	}
	return true
}
func (d *daemon) control(w http.ResponseWriter, r *http.Request, self Peer) {
	if r.URL.Path == localTailscaleGrantsPath {
		d.controlTailscaleGrants(w, r)
		return
	}
	if r.URL.Path == localTailscaleFromPeerPath {
		d.controlTailscaleFromPeer(w, r)
		return
	}
	if r.URL.Path == localDeviceInfoPath {
		d.controlDeviceInfo(w, r)
		return
	}
	if r.URL.Path == localReachabilityPath {
		d.controlReachability(w, r)
		return
	}
	switch r.URL.Path {
	case "/v1/home":
		d.controlHome(w, r)
		return
	case "/v1/listening":
		d.controlListening(w, r)
		return
	case "/v1/visibility":
		d.controlVisibility(w, r)
		return
	case "/v1/remote":
		d.controlRemote(w, r)
		return
	case "/v1/guest":
		d.controlGuest(w, r)
		return
	case "/v1/localsend/send":
		d.controlLocalSend(w, r)
		return
	case "/v1/self/kind":
		d.controlSelfKind(w, r)
		return
	case "/v1/self/name":
		d.controlSelfName(w, r)
		return
	case "/v1/self/picture":
		d.controlSelfPicture(w, r)
		return
	case "/v1/self/picture-sharing":
		d.controlSelfPictureSharing(w, r)
		return
	case "/v1/peers/label":
		d.controlPeerLabel(w, r)
		return
	case "/v1/peers/picture":
		d.controlPeerPicture(w, r)
		return
	case "/v1/picture":
		d.controlPicture(w, r)
		return
	case "/v1/pair/nearby/start", "/v1/pair/nearby/confirm", "/v1/pair/nearby/cancel", "/v1/pair/nearby/card":
		d.controlNearbyPairing(w, r)
		return
	case "/v1/pair/remote/start", "/v1/pair/remote/redeem", "/v1/pair/remote/status", "/v1/pair/remote/cancel":
		d.controlRemotePairing(w, r, self)
		return
	case "/v1/pair/offers", "/v1/pair/claim", "/v1/pair/offers/cancel":
		d.controlPairingOffers(w, r, self)
		return
	}
	if r.URL.Path == localPendingRichInspect || r.URL.Path == localPendingRichAccept {
		d.controlPendingRich(w, r)
		return
	}
	if r.URL.Path == localClipboardAcceptPendingPath {
		d.controlAcceptClipboardPending(w, r)
		return
	}
	if r.URL.Path == localClipboardPendingPath || r.URL.Path == localClipboardDeclinePendingPath {
		d.controlClipboardPending(w, r)
		return
	}
	if r.URL.Path == sharedClipboardPath || strings.HasPrefix(r.URL.Path, sharedClipboardPath+"/") {
		d.controlSharedClipboard(w, r)
		return
	}
	if r.URL.Path == clipboardSourceReceivePath {
		d.controlClipboardSourceReceive(w, r)
		return
	}
	if r.URL.Path == clipboardAutoReviewedPath {
		d.controlClipboardAutoReviewed(w, r)
		return
	}
	if r.URL.Path == clipboardSourcePath {
		d.controlClipboardSource(w, r)
		return
	}
	if r.URL.Path == clipboardAutoPath {
		d.controlClipboardAuto(w, r)
		return
	}
	if r.URL.Path == clipboardFileRequestApprovePath {
		d.approveClipboardFileRequest(w, r)
		return
	}
	if r.URL.Path == clipboardFileRequestsPath {
		d.controlClipboardFileRequests(w, r)
		return
	}
	if r.URL.Path == clipboardHistoryPath || strings.HasPrefix(r.URL.Path, clipboardHistoryPath+"/") {
		d.controlClipboardHistory(w, r)
		return
	}
	if r.URL.Path == "/v1/clipboard/offer" || r.URL.Path == "/v1/clipboard/offer-png" || r.URL.Path == "/v1/clipboard/offer-file-ref" || r.URL.Path == "/v1/clipboard/pull" || r.URL.Path == "/v1/clipboard/cancel" {
		d.controlClipboard(w, r)
		return
	}
	if r.URL.Path == syncGrantRevokePath {
		d.controlSyncGrantRevoke(w, r)
		return
	}
	if r.URL.Path == localSyncCreateResultPath {
		d.controlSyncCreateResult(w, r)
		return
	}
	if r.URL.Path == localPrepareCreateBatch || r.URL.Path == localApplyCreateBatch {
		d.controlReviewedCreateBatch(w, r)
		return
	}
	if r.URL.Path == localSyncPrepareCreatePath || r.URL.Path == localSyncApplyCreatePath {
		d.controlReviewedSyncCreate(w, r)
		return
	}
	if r.URL.Path == syncCreateReviewPath {
		d.controlSyncCreateReview(w, r)
		return
	}
	if r.URL.Path == localSyncAskPath {
		d.controlSyncAsk(w, r)
		return
	}
	if r.URL.Path == localSyncAnswerPath {
		d.controlSyncAnswer(w, r)
		return
	}
	if r.URL.Path == "/v1/sync/watches" || r.URL.Path == "/v1/sync" || r.URL.Path == "/v1/sync/grants" || strings.HasPrefix(r.URL.Path, "/v1/sync/grants/") {
		d.controlSync(w, r)
		return
	}
	if r.URL.Path == "/v1/peer-book" {
		d.controlPeerBook(w, r)
		return
	}
	if r.URL.Path == "/v1/incoming/policy" {
		d.controlIncomingPolicy(w, r)
		return
	}
	if r.URL.Path == "/v1/incoming" || r.URL.Path == "/v1/incoming/decision" {
		d.controlIncoming(w, r)
		return
	}
	if r.URL.Path == "/v1/config" {
		d.controlConfig(w, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/peers/blocked", "POST /v1/peers/unblock":
		d.controlBlockedPeers(w, r)
	case "POST /v1/pair-card/preview":
		previewPairCard(w, r)
	case "GET /v1/status":
		emit(w, self)
	case "GET /v1/networks/outbound-policy":
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.ForceQuery || r.URL.RawQuery != "" {
			http.Error(w, "invalid outbound policy request", http.StatusBadRequest)
			return
		}
		emit(w, d.routePolicy.View())
	case "GET /v1/discovery/tailscale":
		d.controlTailscaleInventory(w, r)
	case "GET /v1/discovery":
		w.Header().Set("Cache-Control", "no-store")
		emit(w, d.discoveryStatus())
	case "GET /v1/peers":
		d.mu.Lock()
		defer d.mu.Unlock()
		a := []Peer{}
		for _, p := range d.data.Peers {
			a = append(a, p)
		}
		emit(w, a)
	case "GET /v1/inbox":
		d.mu.Lock()
		defer d.mu.Unlock()
		items := []Item{}
		for _, item := range d.data.Inbox {
			if !item.Dismissed {
				items = append(items, item)
			}
		}
		emit(w, items)
	case "GET /v1/inbox/archived":
		d.controlInboxArchived(w, r)
	case "POST /v1/inbox/restore":
		d.controlInboxRestore(w, r)
	case "POST /v1/inbox/dismiss":
		d.controlInboxDismiss(w, r)
	case "POST /v1/update":
		d.controlUpdate(w, r)
	case "GET /v1/update/download", "POST /v1/update/download":
		d.controlUpdateDownload(w, r)
	case "POST /v1/inbox/forget":
		d.controlInboxForget(w, r)
	case "POST /v1/inbox/clear":
		d.controlInboxClear(w, r)
	case "POST /v1/inbox/forward":
		d.controlInboxForward(w, r)
	case "GET /v1/queue":
		d.mu.Lock()
		rows := make([]queueEntry, 0, len(d.data.Queue))
		now := time.Now()
		for _, job := range d.data.Queue {
			// Completion mutates the live file outcomes. The response is
			// encoded after releasing d.mu, so snapshot its mutable slices.
			job.Files = slices.Clone(job.Files)
			job.Paths = slices.Clone(job.Paths)
			job.Results = slices.Clone(job.Results)
			row := queueEntry{Job: job}
			if p := d.outbound[job.ID]; job.Status == "sending" && p != nil {
				snapshot := p.snapshot(now)
				row.Progress = &snapshot
			}
			rows = append(rows, row)
		}
		d.mu.Unlock()
		emit(w, rows)
	case "POST /v1/peers", "POST /v1/revoke", "POST /v1/peers/block":
		blocking := r.URL.Path == "/v1/peers/block"
		revoking := r.URL.Path == "/v1/revoke" || blocking
		var request struct {
			Peer
			RequireExisting bool `json:"require_existing,omitempty"`
			RequireNew      bool `json:"require_new,omitempty"`
		}
		if !decode(w, r, &request) {
			return
		}
		p := request.Peer
		p.Fingerprint = strings.ToLower(p.Fingerprint)
		if request.RequireExisting && request.RequireNew || request.RequireNew && revoking {
			http.Error(w, "invalid peer preconditions", 400)
			return
		}
		if p.Name == "" || len(p.Name) > 100 || blocking && (!validSyncDigest(p.Fingerprint) || p.Address != "" || len(p.Endpoints) != 0 || p.Permissions != nil || request.RequireExisting || request.RequireNew) {
			http.Error(w, "invalid peer name", 400)
			return
		}

		d.mu.Lock()
		defer d.mu.Unlock()
		old, exists := d.data.Peers[p.Name]
		comparePin := blocking || request.RequireExisting || (revoking && p.Fingerprint != "")
		if request.RequireNew && exists || comparePin && (!exists || old.Fingerprint != p.Fingerprint) {
			http.Error(w, "peer changed; reload before editing", 409)
			return
		}
		if revoking {
			p.Fingerprint = old.Fingerprint // a request may name only the device
		}
		if r.URL.Path == "/v1/peers" && request.RequireExisting && p.Address == "" && len(p.Endpoints) == 0 {
			p.Address, p.Endpoints = old.Address, old.Endpoints
		}
		if r.URL.Path == "/v1/peers" {
			if _, denied := d.data.BlockedPeers[p.Fingerprint]; denied {
				http.Error(w, "identity blocked; unblock separately before pairing", 409)
				return
			}
			b, e := hex.DecodeString(p.Fingerprint)
			if e != nil || len(b) != 32 || p.Fingerprint == self.Fingerprint || !validEndpoint(p.Address) || len(p.Endpoints) > 7 {
				http.Error(w, "invalid peer parameters", 400)
				return
			}
			for _, ep := range p.Endpoints {
				if !validEndpoint(ep) {
					http.Error(w, "invalid fallback endpoint", 400)
					return
				}
			}

		}
		revokedGrants := map[string]SyncGrant{}
		oldBook := d.data.PeerBook
		oldFolder := d.data.Config.PerPeer[p.Name]
		removedPinnedFolder := false
		oldIncomingPolicy, hadIncomingPolicy := d.data.Config.IncomingPeerPolicies[p.Name]
		var blocked BlockedPeer
		var paused blockPausedState
		if blocking {
			if len(d.data.BlockedPeers) >= maxBlockedPeers {
				http.Error(w, "blocked identity limit reached", 409)
				return
			}
			blocked, paused = d.blockPeerLocked(old)
		}
		if revoking {
			delete(d.data.Peers, p.Name)
			delete(d.data.Config.IncomingPeerPolicies, p.Name)
			if exists && oldFolder.PeerFingerprint != "" {
				delete(d.data.Config.PerPeer, p.Name)
				removedPinnedFolder = true
			}
			d.data.PeerBook = oldBook.withoutPeer(p.Name)
			for n, g := range d.data.Grants {
				if g.Peer == p.Name {
					revokedGrants[n] = g
					delete(d.data.Grants, n)
				}
			}
		} else {
			for n, v := range d.data.Peers {
				if n != p.Name && v.Fingerprint == p.Fingerprint {
					http.Error(w, "identity already paired", 409)
					return
				}
			}
			if exists && old.Fingerprint != p.Fingerprint {
				http.Error(w, "revoke old identity before pairing", 409)
				return
			}
			if exists && p.Permissions == nil {
				p.Permissions = old.Permissions
			}
			if p.Device = deviceKind(p.Device); exists && p.Device == "" {
				p.Device = old.Device
			}
			if exists {
				p.Label = old.Label
				p.RemoteName = old.RemoteName
				p.OS = old.OS
				p.RemotePicture = old.RemotePicture
				p.CustomPicture = old.CustomPicture
			} else {
				p.Label, p.RemoteName, p.OS, p.RemotePicture, p.CustomPicture = "", "", "", "", ""
			}
			d.data.Peers[p.Name] = p
		}
		oldClipboard := d.data.Config.Clipboard
		if oldClipboard.AutoTargetPeer == p.Name && !d.clipboardAutoEligible(p.Name, oldClipboard.AutoTargetFingerprint) {
			d.data.Config.Clipboard.AutoTargetPeer = ""
			d.data.Config.Clipboard.AutoTargetFingerprint = ""
			d.data.Config.Clipboard.Paused = true
		}
		if e := d.save(); e != nil {
			d.data.Config.Clipboard = oldClipboard
			if hadIncomingPolicy {
				d.data.Config.IncomingPeerPolicies[p.Name] = oldIncomingPolicy
			}
			if blocking {
				d.rollbackBlockLocked(blocked, paused)
			}
			if removedPinnedFolder {
				d.data.Config.PerPeer[p.Name] = oldFolder
			}
			if exists {
				d.data.Peers[p.Name] = old
			} else {
				delete(d.data.Peers, p.Name)
			}
			d.data.PeerBook = oldBook
			for n, g := range revokedGrants {
				d.data.Grants[n] = g
			}
			http.Error(w, "could not save peer", 500)
			return
		}
		d.signalQueueLocked()
		d.invalidateClipboardAutoLocked(oldClipboard)
		d.invalidateReachabilityLocked(p.Name)
		d.forgetRoute(p.Fingerprint)
		if revoking {
			d.forgetRemoteLocked(p.Fingerprint)
		} else if !exists {
			d.renewRemoteLocked(p)
		}
		if revoking || !exists || old.Fingerprint != p.Fingerprint {
			delete(d.tailscaleShareGrants, p.Name)
		}
		if revoking || !exists || !sameIncomingPermissions(old.Permissions, p.Permissions) {
			d.invalidateIncomingApprovalsLocked()
		}
		d.clipboardFileRequestLocked(time.Now()) // Never revive a ticket after revocation or permission loss.
		if revoking && exists {
			d.removePeerPictureFiles(old.Fingerprint)
			d.syncAsks.forgetPeer(old.Fingerprint)
			d.live.mu.Lock()
			delete(d.live.profileAt, old.Fingerprint)
			delete(d.live.profileMissing, old.Fingerprint)
			delete(d.live.remotePicSeen, old.Fingerprint)
			d.live.mu.Unlock()
			if d.clipboardOffer != nil && d.clipboardOffer.pin == old.Fingerprint {
				d.clearClipboardOffer()
			}
			for _, j := range d.data.Queue {
				if j.TargetFingerprint == old.Fingerprint {
					if cancel := d.jobCancels[j.ID]; cancel != nil {
						cancel()
					}
				}
			}
		}
		if blocking {
			if _, active := paused.watches[d.watchID]; active && d.watchCancel != nil {
				d.watchCancel()
			}
			emit(w, blocked)
			return
		}
		emit(w, map[string]bool{"ok": true})
	case "POST /v1/queue":
		var req struct {
			ID     string `json:"id"`
			Action string `json:"action"`
			After  string `json:"after,omitempty"`
		}
		if !decode(w, r, &req) {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		now := time.Now()
		d.expireJobsLocked(now)
		index := -1
		for i, j := range d.data.Queue {
			if j.ID == req.ID {
				index = i
				break
			}
		}
		if index < 0 {
			if d.queueLocalSend(w, req.ID, req.Action) {
				return
			}
			http.NotFound(w, r)
			return
		}
		old := append([]Job(nil), d.data.Queue...)
		j := &d.data.Queue[index]
		if _, blocked := d.data.BlockedPeers[j.TargetFingerprint]; blocked && (req.Action == "resume" || req.Action == "retry") {
			http.Error(w, "identity blocked", 409)
			return
		}
		cancel := false
		switch req.Action {
		case "expire":
			if (j.Status != "queued" && j.Status != "paused") || j.elapsed(now) || d.jobCancels[j.ID] != nil {
				http.Error(w, "set expiry on waiting transfers only", 409)
				return
			}
			deadline, err := transferDeadline(now, req.After)
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			j.Expires = deadline
		case "discard":
			if !j.terminal() || d.jobCancels[j.ID] != nil {
				http.Error(w, "only inactive, terminal jobs can be discarded", 409)
				return
			}
			target := *j
			d.data.Queue = append(d.data.Queue[:index], d.data.Queue[index+1:]...)
			if e := d.save(); e != nil {
				d.data.Queue = old
				http.Error(w, "could not persist discard", 500)
				return
			}
			d.signalQueueLocked()
			if target.Spooled {
				d.removeSpool(target.ID)
			}
			if target.Kind != "file" && !target.Spooled && len(target.Files) > 0 {
				_ = os.Remove(target.Files[0].Path)
			}
			emit(w, map[string]bool{"discarded": true})
			return
		case "pause":
			if j.Status != "queued" && j.Status != "sending" {
				http.Error(w, "cannot pause this state", 409)
				return
			}
			j.Status = "paused"
			j.networkRetryEligible = false
			j.Error = ""
			cancel = true
		case "resume":
			if j.Status != "paused" || j.elapsed(now) || d.jobCancels[j.ID] != nil {
				http.Error(w, "transfer is not paused or is still stopping", 409)
				return
			}
			j.Status = "queued"
			j.Next = time.Now()
		case "cancel":
			if j.Status != "queued" && j.Status != "sending" && j.Status != "paused" {
				http.Error(w, "cannot cancel this state", 409)
				return
			}
			j.Status = "cancelled"
			j.networkRetryEligible = false
			j.Error = ""
			cancel = true
		case "retry":
			if (j.Status != "failed" && j.Status != "cancelled") || j.elapsed(now) || d.jobCancels[j.ID] != nil {
				http.Error(w, "cannot retry this state", 409)
				return
			}
			j.Status = "queued"
			j.Error = ""
			j.Next = time.Now()
			j.Attempts = 0
			j.networkRetryEligible = false
			j.sendAttempt = ""
		case "prioritize":
			if j.Status != "queued" {
				http.Error(w, "can prioritize queued transfers only", 409)
				return
			}
			chosen := *j
			copy(d.data.Queue[1:index+1], d.data.Queue[:index])
			d.data.Queue[0] = chosen
			j = &d.data.Queue[0]
		default:
			http.Error(w, "unknown queue action", 400)
			return
		}
		var cancelTarget activeSend
		if cancel && req.Action == "cancel" {
			cancelTarget = d.activeSends[req.ID]
		}
		if e := d.save(); e != nil {
			d.data.Queue = old
			http.Error(w, "could not save queue", 500)
			return
		}
		d.signalQueueLocked()
		if cancel {
			if f := d.jobCancels[req.ID]; f != nil {
				f()
			}
		}
		if cancelTarget.attempt != "" {
			d.notifyPeerCancel(cancelTarget, req.ID)
		}
		emit(w, j)
	case "POST /v1/send-stream":
		d.receiveStdin(w, r)
	case "POST /v1/send-snapshot":
		d.receiveSnapshot(w, r)
	case "POST /v1/send":
		var req struct {
			Job
			IncludeHidden bool             `json:"include_hidden"`
			GroupReview   *groupSendReview `json:"group_review,omitempty"`
		}
		if !decode(w, r, &req) {
			return
		}
		j := req.Job
		if req.IncludeHidden && len(j.Paths) == 0 || len(j.Paths) == 0 && j.Text == "" || len(j.Paths) > maxJobFiles || len(j.Text) > 1<<20 || len(j.Paths) > 0 && j.Text != "" {
			http.Error(w, "invalid sources", 400)
			return
		}
		if req.GroupReview != nil && (len(j.Paths) == 0 || j.Text != "" || req.IncludeHidden || !req.GroupReview.validFor(j.Peer, j.TargetFingerprint)) {
			http.Error(w, "invalid reviewed group file send", 400)
			return
		}
		d.mu.Lock()
		paired, ok := d.data.Peers[j.Peer]
		groupCurrent := d.groupSendMatchesLocked(req.GroupReview)
		d.mu.Unlock()
		if !groupCurrent {
			http.Error(w, "reviewed group or member identity changed", 409)
			return
		}
		if !ok {
			http.Error(w, "unknown peer", 400)
			return
		}
		if j.TargetFingerprint != "" && j.TargetFingerprint != paired.Fingerprint {
			http.Error(w, "paired device identity changed", http.StatusConflict)
			return
		}
		j.ID = random()
		j.Spooled = false
		j.Status = "queued"
		j.Attempts = 0
		j.Error = ""
		j.Next = time.Now()
		j.Created = j.Next
		j.Expires = nil
		j.Files = nil
		j.Skipped = 0
		if len(j.Paths) > 0 {
			j.Kind = "file"
			// Final relative path -> the name as it was on disk. Cleaning can
			// make two different names equal; the later one gets " (n)".
			taken := map[string]string{}
			for _, p := range j.Paths {
				abs, e := filepath.Abs(p)
				if e != nil {
					http.Error(w, "invalid source", 400)
					return
				}
				info, err := os.Lstat(abs)
				if err != nil {
					http.Error(w, "missing source", 400)
					return
				}
				e = filepath.WalkDir(abs, func(path string, f os.DirEntry, e error) error {
					if e != nil {
						return e
					}
					if !req.IncludeHidden && path != abs && strings.HasPrefix(f.Name(), ".") {
						if f.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
					if f.IsDir() {
						return nil
					}
					if len(j.Files) >= maxJobFiles {
						return errors.New("too many files")
					}
					i, e := f.Info()
					if e != nil {
						return errors.New("not a regular file")
					}
					if !i.Mode().IsRegular() {
						// Inside a folder, links and devices are left out and counted.
						// A path the user chose directly is still refused.
						if path != abs {
							j.Skipped++
							return nil
						}
						if f.Type()&os.ModeSymlink != 0 {
							return errors.New("unsupported source")
						}
						return errors.New("not a regular file")
					}
					shown := filepath.Base(path)
					name := sendableName(shown)
					key, raw := name, shown
					rel := ""
					if info.IsDir() {
						r, e := filepath.Rel(abs, path)
						if e != nil {
							return e
						}
						raw = filepath.ToSlash(filepath.Join(filepath.Base(abs), r))
						parts := strings.Split(raw, "/")
						for k := range parts {
							parts[k] = sendableName(parts[k])
						}
						key = strings.Join(parts, "/")
						if !safeRelative(key) {
							return errors.New("invalid relative path")
						}
					}
					if prev, dup := taken[key]; dup && prev != raw {
						// Only cleaning made these equal. Identical raw names keep
						// their existing behavior.
						dir := key[:len(key)-len(name)]
						for n := 1; ; n++ {
							if _, used := taken[dir+renameCandidate(name, n)]; !used {
								name = renameCandidate(name, n)
								key = dir + name
								break
							}
						}
					}
					taken[key] = raw
					if info.IsDir() {
						rel = key
					}
					j.Files = append(j.Files, File{Path: path, Name: name, Relative: rel, Size: i.Size(), Digest: strconv.FormatInt(i.ModTime().UnixNano(), 10)})
					return nil
				})
				if e != nil {
					http.Error(w, e.Error(), 400)
					return
				}
			}
			if len(j.Files) == 0 {
				http.Error(w, "no regular files", 400)
				return
			}
		} else {
			switch j.Kind {
			case "clipboard", "url", "text":
			default:
				j.Kind = "text"
			}
			p := filepath.Join(d.dir, ".partial", "out-"+j.ID)
			if e := atomic(p, []byte(j.Text)); e != nil {
				http.Error(w, "could not stage text", 500)
				return
			}
			j.Files = []File{{Path: p, Name: j.Kind + ".txt", Size: int64(len(j.Text))}}
			j.Text = ""
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		// The source walk occurred outside d.mu. Revalidate before any queue
		// mutation (including terminal-entry eviction) and never silently
		// rebind an alias or accept an altered group.
		if req.GroupReview != nil && (!d.groupSendMatchesLocked(req.GroupReview) || r.Context().Err() != nil) {
			http.Error(w, "reviewed group or member identity changed", 409)
			return
		}
		current, ok := d.data.Peers[j.Peer]
		if len(d.data.Queue) >= 512 {
			for i, v := range d.data.Queue {
				if v.terminal() && d.jobCancels[v.ID] == nil {
					if v.Kind != "file" && !v.Spooled && len(v.Files) > 0 {
						_ = os.Remove(v.Files[0].Path)
					}
					if v.Spooled {
						d.removeSpool(v.ID)
					}
					d.data.Queue = append(d.data.Queue[:i], d.data.Queue[i+1:]...)
					d.receiptStoreReady = false // eviction may return without a snapshot save
					break
				}
			}
		}
		if !ok || current.Fingerprint != paired.Fingerprint || len(d.data.Queue) >= 512 {
			if j.Kind != "file" {
				_ = os.Remove(j.Files[0].Path)
			}
			http.Error(w, "peer unavailable or queue full", 400)
			return
		}
		j.TargetFingerprint = paired.Fingerprint
		d.data.Queue = append(d.data.Queue, j)
		if e := d.save(); e != nil {
			d.data.Queue = d.data.Queue[:len(d.data.Queue)-1]
			if j.Kind != "file" {
				_ = os.Remove(j.Files[0].Path)
			}
			http.Error(w, "could not save queue", 500)
			return
		}
		d.signalQueueLocked()
		w.WriteHeader(202)
		emit(w, j)
	default:
		http.NotFound(w, r)
	}
}

const maxNetworkRetryWait = 30 * time.Second

func retryDelay(attempts int, networkOnly bool) time.Duration {
	if attempts == 1 && !networkOnly {
		return time.Second / 4 // a connection that broke usually stands again at once
	}
	wait := attempts
	if wait > 8 {
		wait = 8
	}
	delay := time.Second << wait
	if networkOnly && delay > maxNetworkRetryWait {
		return maxNetworkRetryWait
	}
	return delay
}

type peerStatusWriter struct {
	http.ResponseWriter
	wrote bool
	ok    bool
}

func (w *peerStatusWriter) WriteHeader(code int) {
	if code >= 100 && code < 200 {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if !w.wrote {
		w.wrote = true
		w.ok = code >= 200 && code < 400
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *peerStatusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
		w.ok = true
	}
	return w.ResponseWriter.Write(p)
}

func (w *peerStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (d *daemon) work(ctx context.Context) {
	// Join every worker before Run closes the store or root.
	var workers sync.WaitGroup
	for i := range queueWorkers + smallQueueWorkers {
		workers.Go(func() { d.workLane(ctx, i >= queueWorkers) })
	}
	workers.Wait()
}

func (d *daemon) workLane(ctx context.Context, smallOnly bool) {
	for {
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		now := time.Now()
		d.expireJobsLocked(now)
		idx := d.nextQueueJobLocked(now, smallOnly)
		if idx < 0 {
			wake := d.queueWakeLocked()
			due := d.nextQueueDeadlineLocked(now, smallOnly)
			d.mu.Unlock()
			if !waitQueueChange(ctx, wake, due) {
				return
			}
			continue
		}
		if d.data.Queue[idx].sums == nil {
			d.data.Queue[idx].sums = &sumCache{}
		}
		j := d.data.Queue[idx]
		j.sendAttempt = random()
		d.data.Queue[idx].sendAttempt = j.sendAttempt
		p := d.data.Peers[j.Peer]
		if p.Fingerprint != j.TargetFingerprint {
			p = Peer{}
		}
		d.data.Queue[idx].Status = "sending"
		d.receiptStoreReady = false // reservation is not immediately persisted
		d.data.Queue[idx].networkRetryEligible = false
		runCtx, finish := context.WithCancel(ctx)
		d.jobCancels[j.ID] = finish
		progress := newTransferProgress(j)
		d.outbound[j.ID] = progress
		// Another worker may now be eligible for a different slot.
		d.signalQueueLocked()
		d.mu.Unlock()
		e := errors.New("peer revoked")
		done := transferRunning()
		success := ""
		networkOnly := p.Address != ""
		var outcomes []FileResult
		if p.Address != "" {
			for _, ep := range d.sendRoutes(runCtx, p) {
				route := p
				route.Address = ep
				d.mu.Lock()
				if runCtx.Err() != nil {
					d.mu.Unlock()
					break
				}
				if d.activeSends == nil {
					d.activeSends = map[string]activeSend{}
				}
				d.activeSends[j.ID] = activeSend{peer: route, attempt: j.sendAttempt}
				d.mu.Unlock()
				outcomes, e = d.send(runCtx, j, route, progress)
				if !networkDialFailure(e) {
					networkOnly = false
				}
				if e == nil {
					success = ep
					d.setPresence(p.Fingerprint, presence{ready: true, known: true, route: ep})
					break
				}
				if runCtx.Err() != nil || errors.Is(e, errAwaitingApproval) || errors.Is(e, errDeclined) {
					break
				}
			}
		}
		networkOnly = networkOnly && runCtx.Err() == nil
		finish()
		d.mu.Lock()
		done()
		delete(d.jobCancels, j.ID)
		delete(d.activeSends, j.ID)
		delete(d.outbound, j.ID)
		// Freeing a reservation changes lane eligibility even when the
		// current job was cancelled or paused while sending.
		d.signalQueueLocked()
		d.applySendOutcomeLocked(j, p, success, outcomes, e, networkOnly)
		d.mu.Unlock()
	}
}

func (d *daemon) applySendOutcomeLocked(j Job, p Peer, success string, outcomes []FileResult, e error, networkOnly bool) {
	idx := 0
	for idx < len(d.data.Queue) && d.data.Queue[idx].ID != j.ID {
		idx++
	}
	if idx >= len(d.data.Queue) {
		return
	}
	v := &d.data.Queue[idx]
	// Never leave a false cancelled/paused/expired status when delivery succeeded.
	if v.Status != "sending" && !(e == nil && (v.Status == "cancelled" || v.Status == "paused" || v.Status == "expired")) {
		if v.Status == "complete" && v.Error == alreadyDeliveredMessage {
			if v.Kind != "file" && !v.Spooled && len(v.Files) > 0 {
				_ = os.Remove(v.Files[0].Path)
			}
			if v.Spooled {
				d.removeSpool(v.ID)
			}
		}
		return
	}
	if e == nil {
		if current, ok := d.data.Peers[p.Name]; ok && current.Fingerprint == p.Fingerprint && current.Address == p.Address && success != current.Address && success != remoteRoute(p.Fingerprint) {
			fallback := []string{current.Address}
			for _, ep := range current.Endpoints {
				if ep != success && ep != current.Address {
					fallback = append(fallback, ep)
				}
			}
			current.Address = success
			current.Endpoints = fallback[:min(len(fallback), 7)] // the most a peer record may hold
			d.data.Peers[p.Name] = current
			d.invalidateReachabilityLocked(p.Name)
		}
		v.Status = "complete"
		v.Error = ""
		if len(outcomes) > 0 {
			v.Results = outcomes
			for i := range outcomes {
				if i < len(v.Files) {
					v.Files[i].Outcome = outcomes[i].Outcome
					v.Files[i].StoredAs = outcomes[i].StoredAs
				}
			}
		}
		if v.Kind != "file" && !v.Spooled {
			_ = os.Remove(v.Files[0].Path)
		}
	} else if errors.Is(e, errDeclined) {
		v.Status, v.Error = "failed", e.Error()
	} else if now := time.Now(); errors.Is(e, errAwaitingApproval) {
		// A person is deciding. That is not a failed attempt.
		again := !v.awaitingSince.IsZero()
		if !again {
			v.awaitingSince = now
		}
		wait, poll := now.Sub(v.awaitingSince), approvalPoll
		if wait < approvalSoonTime {
			poll = approvalSoon
		}
		v.Status, v.Error, v.Next = "queued", e.Error(), now.Add(poll)
		if wait > incomingNoticeTTL {
			v.Status, v.Error = "failed", "no answer"
		} else if again {
			return // only the time of the next question changed: no disk write
		}
	} else {
		v.awaitingSince = time.Time{}
		v.Attempts++
		v.networkRetryEligible = networkOnly
		v.Status = "queued"
		v.Error = e.Error()
		v.Next = time.Now().Add(retryDelay(v.Attempts, networkOnly))
		// A device that could not be dialled is away, not refusing. Its job
		// keeps the capped backoff until expiry, cancel or success.
		if p.Address == "" || v.Attempts >= 16 && !networkOnly {
			v.Status = "failed"
		}
	}
	if err := d.save(); err == nil && v.Spooled && v.Status == "complete" {
		d.removeSpool(v.ID)
	}
}

const (
	// Files in one job, chosen one by one or found inside folders.
	maxJobFiles = 10000
	// Files of one job sent at the same time.
	sendStreams = 3
	// Small files in flight to a receiver that says it can take them.
	// They share its disk flushes, so more of them means fewer flushes.
	manyStreams = 24
	// Above this a file takes one of the sendStreams places.
	largeFile = 4 << 20
	// Transfers accepted at once, enough for two busy senders plus messages.
	inboundSlots = 56
	// Up to this size a file is sent without first asking for a resume offset.
	directSendLimit = 4 << 20
	// The same for the first file, which the receiver may still have to ask
	// its user about. That is refused, so it should not cost much.
	directFirstLimit = 64 << 10
	// Bundles on their way at the same time.
	bundlesAtOnce = 4
	busyRetries   = 5
	// How often a sender checks whether the other person has decided: often at
	// first, while they are likely looking at the question.
	approvalSoon     = 500 * time.Millisecond
	approvalSoonTime = 30 * time.Second
	approvalPoll     = 2 * time.Second
)

func (d *daemon) send(ctx context.Context, j Job, p Peer, progress *transferProgress) ([]FileResult, error) {
	progress.newRoute()
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert}, InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if e := validCert(raw); e != nil {
			return e
		}
		if fingerprint(raw[0]) != p.Fingerprint {
			return errors.New("paired certificate mismatch")
		}
		return nil
	}}
	t := &http.Transport{TLSClientConfig: cfg, DialContext: d.dialRoute(p.Fingerprint, 4*time.Second), TLSHandshakeTimeout: 6 * time.Second, ResponseHeaderTimeout: 30 * time.Second,
		// Drop idle connections before the receiver does, so a small body is
		// never written to a connection the other side is closing.
		MaxIdleConnsPerHost: manyStreams, IdleConnTimeout: 8 * time.Second, WriteBufferSize: 256 << 10,
		// Lets a side lane wait until the receiver has found its file.
		ExpectContinueTimeout: 10 * time.Second}
	defer t.CloseIdleConnections()
	c := &http.Client{Transport: t, Timeout: 50 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	outcomes := make([]FileResult, len(j.Files))
	// Both are written only by the first file, which goes alone.
	streams, bundles := sendStreams, false
	large := make(chan struct{}, sendStreams)
	one := func(ctx context.Context, i int) error {
		x := j.Files[i]
		if x.Size > largeFile {
			large <- struct{}{}
			defer func() { <-large }()
		}
		progress.preparing()
		result, e := sendFile(ctx, c, p, j, i, x, progress)
		if e == nil {
			if i == 0 {
				streams = max(streams, min(result.Streams, manyStreams))
				bundles = result.Bundles && j.Kind == "file"
			}
			outcomes[i] = FileResult{Name: x.Name, Outcome: result.Outcome, StoredAs: result.StoredAs}
		}
		return e
	}
	// The first file goes alone. It settles the route, trust and approval
	// before anything else is attempted.
	if e := one(ctx, 0); e != nil {
		return nil, e
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	units := make([][]int, 0, len(j.Files))
	// After a failed attempt the receiver has some of the files, so ask for each.
	if bundles && j.Attempts == 0 {
		units = j.bundles()
	} else {
		for i := 1; i < len(j.Files); i++ {
			units = append(units, []int{i})
		}
	}
	bundling := make(chan struct{}, bundlesAtOnce)
	unit := func(files []int) error {
		var done map[int]sendResult
		if len(files) > 1 {
			bundling <- struct{}{}
			progress.preparing()
			var e error
			done, e = sendBundle(ctx, c, p, j, files, progress)
			<-bundling
			if e != nil {
				return e
			}
		}
		for _, i := range files {
			if result, ok := done[i]; ok {
				outcomes[i] = FileResult{Name: j.Files[i].Name, Outcome: result.Outcome, StoredAs: result.StoredAs}
			} else if e := one(ctx, i); e != nil {
				return e
			}
		}
		return nil
	}
	var next satomic.Int64
	var workers sync.WaitGroup
	for range min(streams, len(units)) {
		workers.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(units) {
					return
				}
				if e := unit(units[i]); e != nil {
					stop(e) // keeps the first failure; later ones are fallout
					return
				}
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return outcomes, nil
}

// contextReader lets queue pause or shutdown interrupt the source digest
// pass before an outgoing HTTP request exists.
type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

type sendResult struct {
	Outcome  string
	StoredAs string
	Streams  int  // how many files the receiver can take at once
	Bundles  bool // it takes many small files in one request
}

// accepted tells whether the receiver has the file now.
func accepted(res *http.Response) bool {
	return res.StatusCode == http.StatusCreated || res.StatusCode == http.StatusOK
}

// receiverOutcome reads what became of the file called name.
func receiverOutcome(res *http.Response, name string) sendResult {
	h := res.Header
	result := sendResult{Outcome: h.Get("X-Receive-Result"), Bundles: h.Get(bundleHeader) == "1"}
	result.Streams, _ = strconv.Atoi(h.Get("X-Streams"))
	if result.Outcome == "" {
		result.Outcome = "complete"
		if res.StatusCode == http.StatusCreated {
			result.Outcome = "published"
		}
	}
	if encoded := h.Get("X-Receive-Name"); encoded != "" && len(encoded) <= 480 {
		if raw, err := hex.DecodeString(encoded); err == nil && safeName(string(raw)) && string(raw) != name {
			result.StoredAs = string(raw)
		}
	}
	return result
}

// openSource opens a queued file, unless it is no longer the one that was queued.
func openSource(x File) (*os.File, os.FileInfo, error) {
	info, e := os.Lstat(x.Path)
	if e != nil {
		return nil, nil, e
	}
	if !info.Mode().IsRegular() || info.Size() != x.Size || x.Digest != "" && strconv.FormatInt(info.ModTime().UnixNano(), 10) != x.Digest {
		return nil, nil, errors.New("source changed since queueing")
	}
	f, e := os.Open(x.Path)
	if e != nil {
		return nil, nil, e
	}
	actual, e := f.Stat()
	if e != nil || !os.SameFile(info, actual) {
		f.Close()
		return nil, nil, errors.New("source replaced")
	}
	return f, info, nil
}

// fileRequest describes one file of a job. Without a digest, that follows the content.
func fileRequest(ctx context.Context, method string, p Peer, j Job, i int, info os.FileInfo, sum string, jobBytes int64, body io.Reader) (*http.Request, error) {
	x := j.Files[i]
	req, e := http.NewRequestWithContext(ctx, method, peerURL(p.Address, "/peer/v1/"+j.ID+"-"+strconv.Itoa(i)), body)
	if e != nil {
		return nil, e
	}
	req.Header.Set("X-File", hex.EncodeToString([]byte(x.Name)))
	if x.Relative != "" {
		req.Header.Set("X-Relative", hex.EncodeToString([]byte(x.Relative)))
	}
	if sum == "" {
		req.Header.Set("X-Digest", tailDigest)
	} else {
		req.Header.Set("X-SHA256", sum)
	}
	req.Header.Set("X-Total", strconv.FormatInt(x.Size, 10))
	req.Header.Set("X-Kind", j.Kind)
	req.Header.Set("X-Job-Files", strconv.Itoa(len(j.Files)))
	req.Header.Set("X-Job-Bytes", strconv.FormatInt(jobBytes, 10))
	req.Header.Set("X-Mtime", strconv.FormatInt(info.ModTime().UnixNano(), 10))
	req.Header.Set("X-Mode", strconv.FormatUint(uint64(info.Mode().Perm()), 8))
	if j.sendAttempt != "" {
		req.Header.Set(sendAttemptHeader, j.sendAttempt)
	}
	return req, nil
}

func sendFile(ctx context.Context, c *http.Client, p Peer, j Job, i int, x File, progress *transferProgress) (sendResult, error) {
	f, info, e := openSource(x)
	if e != nil {
		return sendResult{}, e
	}
	defer f.Close()
	tail := j.usesTailDigest(x)
	sum, cached := j.sums.get(i, info)
	hashSource := func() (string, error) {
		if sum, ok := j.sums.get(i, info); ok {
			return sum, nil
		}
		if _, e := f.Seek(0, io.SeekStart); e != nil {
			return "", e
		}
		h := sha256.New()
		n, e := io.Copy(h, contextReader{ctx: ctx, Reader: io.LimitReader(f, x.Size)})
		if e != nil {
			return "", e
		}
		if n != x.Size {
			return "", errors.New("source truncated during verification")
		}
		sum := hex.EncodeToString(h.Sum(nil))
		j.sums.put(i, info, sum)
		return sum, nil
	}
	if !tail && !cached {
		if sum, e = hashSource(); e != nil {
			return sendResult{}, e
		}
	}
	if x.ExpectedSHA256 != "" && sum != x.ExpectedSHA256 {
		return sendResult{}, errors.New("snapshotted bytes changed since queueing")
	}
	makeReq := func(ctx context.Context, method string, body io.Reader) (*http.Request, error) {
		if tail {
			return fileRequest(ctx, method, p, j, i, info, "", progress.total, body)
		}
		return fileRequest(ctx, method, p, j, i, info, sum, progress.total, body)
	}
	remember := func(sum string) { j.sums.put(i, info, sum) }
	// attempt sends the file once from the given offset.
	attempt := func(offset int64, lanes int) (*http.Response, *progressReader, error) {
		if tail && lanes > 0 && x.Size-offset >= laneFrom {
			if p.Address == remoteRoute(p.Fingerprint) {
				lanes = 1 // they would share one connection
			}
			stream := progress.streaming(nil, x.Size, offset, time.Now())
			feed := newLaneFeed(ctx, f, info, offset, stream, remember)
			defer feed.close()
			res, e := sendLanes(ctx, c, feed, lanes, func(ctx context.Context, body io.Reader) (*http.Request, error) {
				req, e := makeReq(ctx, http.MethodPut, body)
				if e == nil {
					req.Header.Set("X-Offset", strconv.FormatInt(offset, 10))
				}
				return req, e
			})
			if e != nil {
				progress.discard(stream)
				return nil, nil, e
			}
			res.Body.Close()
			return res, stream, nil
		}
		if _, e := f.Seek(offset, io.SeekStart); e != nil {
			return nil, nil, e
		}
		var stream *progressReader
		track := func(r io.Reader) io.Reader {
			stream = progress.streaming(r, x.Size, offset, time.Now())
			return stream
		}
		length := x.Size - offset
		var body io.Reader
		if tail {
			var e error
			body, e = tailBody(f, info, contextReader{ctx: ctx, Reader: io.LimitReader(f, offset)}, offset, track, remember)
			if e != nil {
				return nil, nil, e
			}
			body = contextReader{ctx: ctx, Reader: body}
			length += sha256.Size
		} else if body = track(contextReader{ctx: ctx, Reader: io.LimitReader(f, length)}); length == 0 {
			body = http.NoBody
		}
		req, e := makeReq(ctx, http.MethodPut, body)
		if e != nil {
			progress.discard(stream)
			return nil, nil, e
		}
		req.ContentLength = length
		req.Header.Set("X-Offset", strconv.FormatInt(offset, 10))
		res, e := c.Do(req)
		if e != nil {
			progress.discard(stream)
			return nil, nil, e
		}
		res.Body.Close()
		return res, stream, nil
	}
	finish := func(res *http.Response, stream *progressReader) sendResult {
		progress.acknowledge(x.Size, stream)
		return receiverOutcome(res, x.Name)
	}
	direct := int64(directSendLimit)
	if i == 0 {
		direct = directFirstLimit
	}
	if j.Attempts == 0 && j.awaitingSince.IsZero() && x.Size <= direct {
		res, stream, e := attempt(0, 0)
		if e != nil {
			return sendResult{}, e
		}
		if accepted(res) {
			return finish(res, stream), nil
		}
		// A partial copy, a pending approval or a busy receiver. Ask properly.
		progress.discard(stream)
	}
	for busy := 0; ; busy++ {
		if busy > 0 {
			select {
			case <-ctx.Done():
				return sendResult{}, ctx.Err()
			case <-time.After(50 * time.Millisecond << busy):
			}
		}
		probe, e := makeReq(ctx, http.MethodHead, nil)
		if e != nil {
			return sendResult{}, e
		}
		head, e := c.Do(probe)
		if e != nil {
			return sendResult{}, e
		}
		head.Body.Close()
		if head.StatusCode == http.StatusTooManyRequests && busy < busyRetries {
			continue
		}
		if head.StatusCode == http.StatusTooEarly {
			return sendResult{}, errAwaitingApproval
		}
		if head.StatusCode == http.StatusForbidden && head.Header.Get("X-Receive-Result") == "declined" {
			return sendResult{}, errDeclined
		}
		if tail && head.StatusCode == http.StatusBadRequest {
			// A receiver from before tail digests. Hash this job's files first.
			j.sums.hashFirst()
			return sendFile(ctx, c, p, j, i, x, progress)
		}
		if head.StatusCode != 200 {
			return sendResult{}, fmt.Errorf("receiver status %d", head.StatusCode)
		}
		if head.Header.Get("X-Complete") == "1" {
			if tail {
				// Its receipt outlived this device's own note of the digest.
				own, e := hashSource()
				if e != nil {
					return sendResult{}, e
				}
				if head.Header.Get("X-SHA256") != own {
					return sendResult{}, errors.New("receiver has different content")
				}
			}
			return finish(head, nil), nil
		}
		offset, e := strconv.ParseInt(head.Header.Get("X-Offset"), 10, 64)
		if e != nil || offset < 0 || offset > x.Size {
			return sendResult{}, errors.New("invalid resume position")
		}
		res, stream, e := attempt(offset, offeredLanes(head.Header))
		if e != nil {
			return sendResult{}, e
		}
		if accepted(res) {
			return finish(res, stream), nil
		}
		progress.discard(stream)
		if res.StatusCode == http.StatusUnprocessableEntity {
			j.sums.drop(i) // read the source again before the next attempt
		}
		if res.StatusCode != http.StatusTooManyRequests || busy >= busyRetries {
			return sendResult{}, fmt.Errorf("receiver status %d", res.StatusCode)
		}
	}
}

var (
	errAwaitingApproval = errors.New("waiting for recipient approval")
	errDeclined         = errors.New("declined")
)

// sumCache keeps a job's source digests between attempts and routes, so a
// large file is not read in full again each time. The receiver still checks
// every byte, and a changed size or time discards the entry.
type sumCache struct {
	mu    sync.Mutex
	sums  map[int]cachedSum
	first bool // the receiver needs digests before the content
}

func (c *sumCache) hashFirst() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.first = true
}

// Without a cache there is nowhere to remember an old receiver.
func (c *sumCache) mustHashFirst() bool {
	if c == nil {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.first
}

type cachedSum struct {
	size  int64
	mtime time.Time
	sum   string
}

func (c *sumCache) get(i int, info os.FileInfo) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sums[i]
	return s.sum, ok && s.size == info.Size() && s.mtime.Equal(info.ModTime())
}
func (c *sumCache) put(i int, info os.FileInfo, sum string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sums == nil {
		c.sums = map[int]cachedSum{}
	}
	c.sums[i] = cachedSum{info.Size(), info.ModTime(), sum}
}
func (c *sumCache) drop(i int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sums, i)
}
