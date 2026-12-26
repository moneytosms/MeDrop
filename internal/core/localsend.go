package core

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"deviceshare/internal/discovery"
	"deviceshare/internal/localsend"
)

const (
	localSendLookWindow     = 15 * time.Second
	localSendMaxSends       = 64
	localSendTransferPrefix = "0000000000000000000000000000000000000000000000000000000000000000"
)

// Replaced in tests for deterministic disk-full coverage.
var (
	localSendFreeSpace     = systemFreeSpace
	localSendSafetyReserve = uint64(localsend.DefaultSafetyReserve)
)

type localSendState struct {
	mu                sync.Mutex
	svc               *localsend.Service
	sends             map[string]*localSendJob
	sendOrder         []string
	incoming          map[string]*localSendPending
	incomingBySession map[string]string
	lookUntil         time.Time
	reconcileCh       chan struct{}
	wg                sync.WaitGroup
}

type localSendJob struct {
	id          string
	peer        string
	fingerprint string
	kind        string
	name        string
	files       int
	bytes       int64
	sent        int64
	state       string
	err         string
	skipped     int
	cancel      context.CancelFunc
	doneAt      time.Time
}

func (j *localSendJob) terminal() bool {
	return j.state == "done" || j.state == "declined" || j.state == "failed" || j.state == "cancelled"
}

type localSendPending struct {
	notice    incomingNotice
	sessionID string
	ch        chan bool
	decided   bool
}

func (d *daemon) ownLocalSendInfo() localsend.DeviceInfo {
	fp := ""
	if len(d.cert.Certificate) > 0 {
		fp = localsend.CertFingerprint(d.cert.Certificate[0])
	}
	devType := "desktop"
	if ownDevice() == "phone" || ownDevice() == "tablet" {
		devType = "mobile"
	}
	return localsend.DeviceInfo{
		Alias:       d.selfLabel(),
		Version:     localsend.ProtocolVersion,
		DeviceModel: localSendModel(),
		DeviceType:  devType,
		Fingerprint: fp,
		Port:        localsend.DefaultPort,
		Protocol:    "https",
		Download:    false,
		MeDrop:      true,
	}
}

func localSendModel() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	case "android":
		return "Android"
	default:
		return runtime.GOOS
	}
}

func localSendSenderLabel(alias string) string {
	return localsend.SanitizeAlias(alias) + " (LocalSend)"
}

func (d *daemon) localSendReceiveSettings() receiveSettings {
	d.mu.Lock()
	defer d.mu.Unlock()
	cfg := d.data.Config.Receiving
	policy := cfg.ConflictPolicy
	// Never overwrite or silently drop duplicate files from LocalSend.
	if policy != "skip" && policy != "compare" {
		policy = "rename"
	}
	return receiveSettings{
		conflictPolicy:      policy,
		requireApproval:     true, // Always ask on this device.
		preserveTimes:       false,
		preservePermissions: false,
		configuredDir:       cfg.DefaultDir,
	}
}

func (d *daemon) checkLocalSendSpace(needed int64) error {
	if needed < 0 {
		return localsend.ErrInvalidPayload
	}
	settings := d.localSendReceiveSettings()
	dir := d.dir
	if settings.configuredDir != "" {
		valid, err := validateReceivingDir(settings.configuredDir, d.dir)
		if err != nil {
			return localsend.ErrInsufficientSpace
		}
		dir = valid
	}
	free, err := localSendFreeSpace(dir)
	if err != nil {
		// Fail closed on large writes when free space cannot be read.
		if needed > 64<<20 {
			return localsend.ErrInsufficientSpace
		}
		return nil
	}
	want := uint64(needed)
	if want > ^uint64(0)-localSendSafetyReserve {
		return localsend.ErrInsufficientSpace
	}
	if free < want+localSendSafetyReserve {
		return localsend.ErrInsufficientSpace
	}
	return nil
}

func (d *daemon) newLocalSendService() *localsend.Service {
	return localsend.NewService(localsend.ServiceConfig{
		Cert: d.cert,
		Hooks: localsend.Hooks{
			CanAnnounce: func() bool {
				return d.listeningView().On && d.visibility() == "everyone"
			},
			SelfInfo:           d.ownLocalSendInfo,
			CheckSpace:         d.checkLocalSendSpace,
			RequestApproval:    d.requestLocalSendApproval,
			StoreFile:          d.storeLocalSendFile,
			OnSessionCancelled: d.cancelLocalSendIncomingBySession,
			OnDevicesChanged:   d.wakeHomeFromAnnounce,
		},
		ScanHosts: func(prefix netip.Prefix, self netip.Addr) []netip.Addr {
			return discovery.IPv4ScanHosts(prefix, self)
		},
	})
}

func (d *daemon) runLocalSend(ctx context.Context) {
	// Skip binding port 53317 when started in fixed loopback-only mode (e.g. tests).
	if d.auto == nil {
		ip := net.ParseIP(hostIP(d.fixedAddress))
		if ip != nil && ip.IsLoopback() {
			return
		}
	}
	svc := d.newLocalSendService()
	svc.Start(ctx)

	ls := &d.localSend
	ls.mu.Lock()
	ls.svc = svc
	if ls.reconcileCh == nil {
		ls.reconcileCh = make(chan struct{}, 1)
	}
	reconcileCh := ls.reconcileCh
	ls.mu.Unlock()

	defer func() {
		svc.Stop()
		ls.mu.Lock()
		for _, p := range ls.incoming {
			if !p.decided {
				p.decided = true
				select {
				case p.ch <- false:
				default:
				}
			}
		}
		ls.incoming = nil
		ls.incomingBySession = nil
		for _, j := range ls.sends {
			if j.cancel != nil {
				j.cancel()
			}
		}
		ls.mu.Unlock()
		ls.wg.Wait()
	}()

	tick := time.NewTicker(listenRecheck)
	defer tick.Stop()

	syncOnce := func() {
		canAnnounce := d.listeningView().On && d.visibility() == "everyone"
		ls.mu.Lock()
		windowOpen := time.Now().Before(ls.lookUntil)
		ls.mu.Unlock()

		var nets []localsend.Network
		if d.auto != nil {
			if list, err := localNetworks(); err == nil {
				for _, n := range list {
					addr, err := netip.ParseAddr(n.Address)
					if err != nil {
						continue
					}
					nets = append(nets, localsend.Network{
						Interface: n.Interface,
						Addr:      addr.Unmap(),
						Prefix:    n.Prefix,
					})
				}
			}
		} else if host := hostIP(d.fixedAddress); host != "" {
			if addr, err := netip.ParseAddr(host); err == nil && !addr.IsLoopback() {
				nets = append(nets, localsend.Network{Addr: addr.Unmap()})
			}
		}
		svc.Reconcile(ctx, canAnnounce, nets, windowOpen)
		if windowOpen {
			svc.Look(ctx)
		}
	}

	syncOnce()
	for {
		select {
		case <-ctx.Done():
			return
		case <-reconcileCh:
			syncOnce()
		case <-tick.C:
			syncOnce()
		}
	}
}

// localSendLook marks that a visible home window is open. When no window is
// open, this is never called and LocalSend stays quiet unless receiving is on
// with visibility set to "everyone".
func (d *daemon) localSendLook() {
	ls := &d.localSend
	ls.mu.Lock()
	if ls.svc == nil {
		ls.mu.Unlock()
		return
	}
	wasOpen := time.Now().Before(ls.lookUntil)
	ls.lookUntil = time.Now().Add(localSendLookWindow)
	ch := ls.reconcileCh
	ls.mu.Unlock()
	if !wasOpen && ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (d *daemon) localSendNearby() []homeNearby {
	ls := &d.localSend
	ls.mu.Lock()
	svc := ls.svc
	ls.mu.Unlock()
	if svc == nil {
		return nil
	}
	devices := svc.Nearby()
	if len(devices) == 0 {
		return nil
	}

	// Hide any LocalSend device already shown as this device, a paired MeDrop
	// device, or a MeDrop device in Nearby at the same IP address.
	hideIPs := map[string]bool{}
	for _, ep := range d.peerAddresses() {
		if ip := hostIP(ep); ip != "" {
			hideIPs[ip] = true
		}
	}
	announced := d.discoveryStatus().Candidates
	d.mu.Lock()
	d.live.mu.Lock()
	hiddenPins := map[string]bool{d.ownPin(): true}
	for pin := range d.data.BlockedPeers {
		hiddenPins[pin] = true
	}
	for _, p := range d.data.Peers {
		hiddenPins[p.Fingerprint] = true
		for _, ep := range append([]string{p.Address}, p.Endpoints...) {
			if ip := hostIP(ep); ip != "" {
				hideIPs[ip] = true
			}
		}
	}
	mark := func(c discovery.Candidate, needsAnswer bool) {
		seen := d.live.peeked[c.Address]
		if hiddenPins[seen.pin] || needsAnswer && seen.pin == "" {
			return
		}
		if ip := hostIP(c.Address); ip != "" {
			hideIPs[ip] = true
		}
	}
	for _, c := range announced {
		mark(c, false)
	}
	for _, c := range d.auto.fastCandidates() {
		mark(c, true)
	}
	for _, c := range d.live.mesh {
		mark(c.Candidate, true)
	}
	for _, c := range d.live.scanned {
		mark(c, true)
	}
	d.live.mu.Unlock()
	d.mu.Unlock()

	out := make([]homeNearby, 0, len(devices))
	for _, dev := range devices {
		if hideIPs[dev.Addr.Unmap().String()] {
			continue
		}
		out = append(out, homeNearby{
			Name:    dev.Alias,
			Address: dev.Address,
			Device:  dev.DeviceType,
			OS:      dev.OS,
			App:     "localsend",
			ID:      dev.ID,
		})
	}
	return out
}

func (d *daemon) requestLocalSendApproval(ctx context.Context, req localsend.IncomingRequest) (bool, error) {
	if len(req.Files) == 0 {
		return false, localsend.ErrInvalidPayload
	}
	settings := d.localSendReceiveSettings()
	first := req.Files[0]
	id := random()
	notice := incomingNotice{
		ID:                 id,
		Peer:               localSendSenderLabel(req.SenderAlias),
		Fingerprint:        "", // Never carry an untrusted sender fingerprint into notices.
		TransferKey:        "localsend-" + req.SessionID,
		Name:               first.Name,
		Relative:           first.Relative,
		Kind:               req.Kind,
		Digest:             first.SHA256,
		Size:               first.Size,
		ConflictPolicy:     settings.conflictPolicy,
		ReceivingDirectory: settings.configuredDir,
		Files:              len(req.Files),
		Bytes:              req.TotalBytes,
		State:              "pending",
		Expires:            req.Expires,
	}
	pending := &localSendPending{
		notice:    notice,
		sessionID: req.SessionID,
		ch:        make(chan bool, 1),
	}
	ls := &d.localSend
	ls.mu.Lock()
	if ls.incoming == nil {
		ls.incoming = make(map[string]*localSendPending)
		ls.incomingBySession = make(map[string]string)
	}
	if len(ls.incoming) >= incomingNoticeLimit {
		ls.mu.Unlock()
		return false, localsend.ErrTooManyRequests
	}
	ls.incoming[id] = pending
	ls.incomingBySession[req.SessionID] = id
	ls.mu.Unlock()
	d.wakeHome()

	defer func() {
		ls.mu.Lock()
		delete(ls.incoming, id)
		if ls.incomingBySession[req.SessionID] == id {
			delete(ls.incomingBySession, req.SessionID)
		}
		ls.mu.Unlock()
		d.wakeHome()
	}()

	select {
	case accepted := <-pending.ch:
		return accepted, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (d *daemon) cancelLocalSendIncomingBySession(sessionID string) {
	ls := &d.localSend
	ls.mu.Lock()
	id, ok := ls.incomingBySession[sessionID]
	if ok {
		if p := ls.incoming[id]; p != nil && !p.decided {
			p.decided = true
			select {
			case p.ch <- false:
			default:
			}
		}
		delete(ls.incoming, id)
		delete(ls.incomingBySession, sessionID)
	}
	ls.mu.Unlock()
	if ok {
		d.wakeHome()
	}
}

func (d *daemon) localSendIncoming() []incomingNotice {
	ls := &d.localSend
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if len(ls.incoming) == 0 {
		return nil
	}
	now := time.Now()
	out := make([]incomingNotice, 0, len(ls.incoming))
	for id, p := range ls.incoming {
		if !now.Before(p.notice.Expires) || p.decided {
			delete(ls.incoming, id)
			if ls.incomingBySession[p.sessionID] == id {
				delete(ls.incomingBySession, p.sessionID)
			}
			continue
		}
		out = append(out, p.notice)
	}
	slices.SortFunc(out, func(a, b incomingNotice) int { return a.Expires.Compare(b.Expires) })
	return out
}

// decideLocalSendIncoming handles POST /v1/incoming/decision for LocalSend notices.
// Returns true if id belonged to LocalSend and a response was written.
func (d *daemon) decideLocalSendIncoming(w http.ResponseWriter, id, action string) bool {
	ls := &d.localSend
	ls.mu.Lock()
	p, ok := ls.incoming[id]
	if !ok {
		ls.mu.Unlock()
		return false
	}
	if p.decided || !time.Now().Before(p.notice.Expires) {
		ls.mu.Unlock()
		http.Error(w, "incoming notice stale or already decided", http.StatusConflict)
		return true
	}
	p.decided = true
	approved := action == "approve"
	state := "declined"
	if approved {
		state = "approved"
	}
	delete(ls.incoming, id)
	if ls.incomingBySession[p.sessionID] == id {
		delete(ls.incomingBySession, p.sessionID)
	}
	select {
	case p.ch <- approved:
	default:
	}
	ls.mu.Unlock()
	d.wakeHome()
	emit(w, struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}{id, state})
	return true
}

func (d *daemon) storeLocalSendFile(ctx context.Context, session localsend.IncomingRequest, file localsend.IncomingFile, lr *localsend.LimitedHashReader) (localsend.StoredFileResult, error) {
	if !safeName(file.Name) || (file.Relative != "" && !safeRelative(file.Relative)) {
		return localsend.StoredFileResult{}, localsend.ErrInvalidPayload
	}
	settings := d.localSendReceiveSettings()
	fileHashBytes := sha256.Sum256([]byte(file.ID))
	itemDirID := session.SessionID[:min(16, len(session.SessionID))] + "-" + hex.EncodeToString(fileHashBytes[:8])
	jobHex := session.SessionID[:min(32, len(session.SessionID))]
	dst, err := openReceiveDestination(d, settings, file.Kind, "localsend", itemDirID, jobHex, file.Name, file.Relative)
	if err != nil {
		return localsend.StoredFileResult{}, localsend.ErrInsufficientSpace
	}
	defer dst.close()

	d.mu.Lock()
	full := d.inboxFullLocked(1, session.SessionID+"-0")
	d.mu.Unlock()
	if full {
		return localsend.StoredFileResult{}, localsend.ErrInsufficientSpace
	}

	tempRel := filepath.Join(".partial", "localsend-"+session.SessionID+"-"+random())
	f, err := d.root.OpenFile(tempRel, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return localsend.StoredFileResult{}, err
	}
	cleanupTemp := true
	defer func() {
		if f != nil {
			_ = f.Close()
		}
		if cleanupTemp {
			_ = d.root.Remove(tempRel)
		}
	}()

	hasher := sha256.New()
	buf := make([]byte, 32<<10)
	var written int64
	for {
		if ctx.Err() != nil {
			return localsend.StoredFileResult{}, ctx.Err()
		}
		n, rerr := lr.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > file.Size {
				return localsend.StoredFileResult{}, localsend.ErrSizeMismatch
			}
			hasher.Write(buf[:n])
			if _, werr := f.Write(buf[:n]); werr != nil {
				return localsend.StoredFileResult{}, werr
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return localsend.StoredFileResult{}, rerr
		}
	}
	if err := lr.Verify(); err != nil {
		return localsend.StoredFileResult{}, err
	}
	if written != file.Size {
		return localsend.StoredFileResult{}, localsend.ErrSizeMismatch
	}
	digestBytes := hasher.Sum(nil)
	if file.SHA256 != "" {
		want, decErr := hex.DecodeString(file.SHA256)
		if decErr != nil || subtle.ConstantTimeCompare(digestBytes, want) != 1 {
			return localsend.StoredFileResult{}, localsend.ErrChecksumMismatch
		}
	}

	verifiedInfo, err := stagedDescriptorInfo(d.root, tempRel, f)
	if err != nil || verifiedInfo.Size() != file.Size {
		return localsend.StoredFileResult{}, errors.New("staged file changed")
	}
	if err := f.Chmod(0600); err != nil {
		return localsend.StoredFileResult{}, err
	}
	if err := f.Sync(); err != nil {
		return localsend.StoredFileResult{}, err
	}

	publishTmpRel := tempRel
	externalPrepared := false
	cleanupExternal := func() {
		if externalPrepared {
			_ = dst.root.Remove(publishTmpRel)
		}
	}
	defer cleanupExternal()
	if dst.external {
		if err := ensureDestParent(dst.root, dst.targetRel); err != nil {
			return localsend.StoredFileResult{}, err
		}
		publishTmpRel = joinRel(filepath.Dir(dst.targetRel), ".device-share-"+random())
		externalPrepared = true
		if err := copyStagedToExternal(f, dst.root, publishTmpRel, digestBytes, file.Size, receiveMetadata{}, settings); err != nil {
			return localsend.StoredFileResult{}, err
		}
	}
	if err := f.Close(); err != nil {
		f = nil
		return localsend.StoredFileResult{}, err
	}
	f = nil

	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil {
		return localsend.StoredFileResult{}, ctx.Err()
	}
	if d.inboxFullLocked(1, session.SessionID+"-0") {
		return localsend.StoredFileResult{}, localsend.ErrInsufficientSpace
	}
	if !dst.external {
		if err := ensureDestParent(d.root, dst.targetRel); err != nil {
			return localsend.StoredFileResult{}, err
		}
		if !stagedPathMatches(d.root, tempRel, verifiedInfo) {
			return localsend.StoredFileResult{}, errors.New("staged file changed")
		}
	}
	outcome, err := publishReceived(dst.root, publishTmpRel, dst.targetRel, settings.conflictPolicy, digestBytes, file.Size)
	if err != nil {
		return localsend.StoredFileResult{}, err
	}
	if outcome.result == "skipped" || outcome.result == "present" {
		return localsend.StoredFileResult{StoredName: outcome.storedName, StoredPath: dst.itemPath(outcome.storedRel)}, nil
	}
	// Match MeDrop's <64hex>-<64hex>-<index> format so desktop and terminal
	// group all files from one LocalSend folder into one row and notification.
	transferKey := fmt.Sprintf("%s-%s-%d", localSendTransferPrefix, session.SessionID, file.Index)
	if len(session.SessionID) != 64 || file.Index < 0 || file.Index >= 10000 {
		transferKey = "localsend-" + session.SessionID + "-" + random()[:16]
	}
	item := Item{
		TransferKey: transferKey,
		Digest:      hex.EncodeToString(digestBytes),
		Name:        file.Name,
		Path:        dst.itemPath(outcome.storedRel),
		Kind:        file.Kind,
		Size:        file.Size,
		Sender:      localSendSenderLabel(session.SenderAlias),
		Received:    time.Now(),
	}
	if err := d.appendReceiptLocked(item); err != nil {
		_ = dst.root.Remove(outcome.storedRel)
		return localsend.StoredFileResult{}, err
	}
	if outcome.backupRel != "" {
		_ = dst.root.Remove(outcome.backupRel)
	}
	externalPrepared = false
	cleanupTemp = true
	return localsend.StoredFileResult{StoredName: outcome.storedName, StoredPath: item.Path}, nil
}

func (d *daemon) localSendSending() []homeSend {
	ls := &d.localSend
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if len(ls.sendOrder) == 0 {
		return nil
	}
	out := make([]homeSend, 0, len(ls.sendOrder))
	finished := 0
	for i := len(ls.sendOrder) - 1; i >= 0; i-- {
		j := ls.sends[ls.sendOrder[i]]
		if j == nil {
			continue
		}
		if j.terminal() {
			finished++
			if finished > homeFinished {
				continue
			}
		}
		out = append(out, homeSend{
			ID:          j.id,
			Peer:        j.peer,
			Fingerprint: j.fingerprint,
			Kind:        j.kind,
			Name:        j.name,
			Files:       j.files,
			Bytes:       j.bytes,
			Sent:        j.sent,
			State:       j.state,
			Error:       j.err,
			Skipped:     j.skipped,
		})
	}
	return out
}

// queueLocalSend handles cancel and discard actions from POST /v1/queue.
// Must NOT acquire d.mu because the caller already holds it.
func (d *daemon) queueLocalSend(w http.ResponseWriter, id, action string) bool {
	ls := &d.localSend
	ls.mu.Lock()
	j, ok := ls.sends[id]
	if !ok {
		ls.mu.Unlock()
		return false
	}
	switch action {
	case "cancel":
		if j.terminal() {
			ls.mu.Unlock()
			http.Error(w, "cannot cancel this state", http.StatusConflict)
			return true
		}
		j.state = "cancelled"
		j.err = ""
		j.doneAt = time.Now()
		cancel := j.cancel
		row := homeSend{ID: j.id, Peer: j.peer, Fingerprint: j.fingerprint, Kind: j.kind, Name: j.name, Files: j.files, Bytes: j.bytes, Sent: j.sent, State: j.state, Skipped: j.skipped}
		ls.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		emit(w, row)
		return true
	case "discard":
		if !j.terminal() {
			ls.mu.Unlock()
			http.Error(w, "only inactive, terminal jobs can be discarded", http.StatusConflict)
			return true
		}
		delete(ls.sends, id)
		ls.sendOrder = slices.DeleteFunc(ls.sendOrder, func(x string) bool { return x == id })
		ls.mu.Unlock()
		emit(w, map[string]bool{"discarded": true})
		return true
	default:
		ls.mu.Unlock()
		return false
	}
}

func truncateLabel(s string, max int) string {
	if len(s) <= max {
		return s
	}
	n := max
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (d *daemon) controlLocalSend(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID    string   `json:"id"`
		Paths []string `json:"paths"`
		Text  string   `json:"text"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.ID == "" || len(req.ID) > 128 || len(req.Paths) == 0 && req.Text == "" || len(req.Paths) > 0 && req.Text != "" || len(req.Paths) > localsend.MaxFilesPerSession || len(req.Text) > localsend.MaxTextBytes {
		http.Error(w, "invalid sources", http.StatusBadRequest)
		return
	}

	ls := &d.localSend
	ls.mu.Lock()
	svc := ls.svc
	ls.mu.Unlock()
	if svc == nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	dev, ok := svc.DeviceByID(req.ID)
	if !ok {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}

	jobID := random()
	baseCtx := d.runCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	jobCtx, cancel := context.WithCancel(baseCtx)
	kind := "file"
	name := ""
	if req.Text != "" {
		kind = "text"
		name = truncateLabel(req.Text, 80)
	} else if len(req.Paths) > 0 {
		name = filepath.Base(req.Paths[0])
	}
	job := &localSendJob{
		id:          jobID,
		peer:        dev.Alias,
		fingerprint: dev.Fingerprint,
		kind:        kind,
		name:        name,
		files:       len(req.Paths),
		state:       "waiting",
		cancel:      cancel,
	}
	if kind == "text" {
		job.files = 1
		job.bytes = int64(len(req.Text))
	}

	ls.mu.Lock()
	if ls.sends == nil {
		ls.sends = make(map[string]*localSendJob)
	}
	// Keep send list bounded by pruning oldest terminal entries.
	for len(ls.sendOrder) >= localSendMaxSends {
		dropped := false
		for i, oid := range ls.sendOrder {
			if old := ls.sends[oid]; old != nil && old.terminal() {
				delete(ls.sends, oid)
				ls.sendOrder = append(ls.sendOrder[:i], ls.sendOrder[i+1:]...)
				dropped = true
				break
			}
		}
		if !dropped {
			ls.mu.Unlock()
			cancel()
			http.Error(w, "too many active sends", http.StatusTooManyRequests)
			return
		}
	}
	ls.sends[jobID] = job
	ls.sendOrder = append(ls.sendOrder, jobID)
	ls.wg.Add(1)
	ls.mu.Unlock()

	go func() {
		defer ls.wg.Done()
		defer cancel()
		_ = svc.Send(jobCtx, dev, localsend.SendRequest{Paths: req.Paths, Text: req.Text}, func(p localsend.SendProgress) {
			ls.mu.Lock()
			defer ls.mu.Unlock()
			cur := ls.sends[jobID]
			if cur == nil {
				return
			}
			// Do not overwrite an explicit user cancel with a racing in-flight update.
			if cur.state == "cancelled" {
				return
			}
			cur.state = string(p.State)
			cur.files = p.Files
			cur.bytes = p.Bytes
			cur.sent = p.Sent
			cur.skipped = p.Skipped
			cur.err = p.Error
			if p.Name != "" {
				cur.name = p.Name
			}
			if p.Kind != "" {
				cur.kind = p.Kind
			}
			if cur.terminal() {
				cur.doneAt = time.Now()
				cur.cancel = nil
			}
		})
	}()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	emit(w, struct {
		ID string `json:"id"`
	}{jobID})
}
