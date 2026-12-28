package core

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var maxReceivedMtimeNano = time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano()

var errReceiveConflict = errors.New("existing destination")

type receiveMetadata struct {
	hasMtime bool
	mtime    time.Time
	hasMode  bool
	perm     os.FileMode
}

type receiveSettings struct {
	conflictPolicy      string
	requireApproval     bool
	preserveTimes       bool
	preservePermissions bool
	configuredDir       string
}

func (d *daemon) snapshotReceiveSettings(peerName, pin string) receiveSettings {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.receiveSettingsLocked(peerName, pin)
}

func (d *daemon) receiveSettingsLocked(peerName, pin string) receiveSettings {
	cfg := d.data.Config
	policy := cfg.Receiving.ConflictPolicy
	if policy == "" {
		policy = "reject"
	}
	configured := cfg.Receiving.DefaultDir
	if entry, ok := cfg.PerPeer[peerName]; ok && entry.ReceivingDir != "" &&
		(entry.PeerFingerprint == "" || entry.PeerFingerprint == pin) {
		configured = entry.ReceivingDir
	}
	return receiveSettings{
		conflictPolicy:      policy,
		requireApproval:     d.requiresIncomingApprovalLocked(peerName, pin),
		preserveTimes:       cfg.Receiving.PreserveTimes,
		preservePermissions: cfg.Receiving.PreservePermissions,
		configuredDir:       configured,
	}
}

type receiveDestination struct {
	settings      receiveSettings
	root          *os.Root
	ownsRoot      bool
	external      bool
	configuredDir string
	targetRel     string
}

func (dst *receiveDestination) close() {
	if dst.ownsRoot && dst.root != nil {
		_ = dst.root.Close()
	}
}

func (dst *receiveDestination) itemPath(storedRel string) string {
	if dst.external {
		return filepath.Join(dst.configuredDir, storedRel)
	}
	return storedRel
}

func openReceiveDestination(d *daemon, settings receiveSettings, kind, fp, id, jobHex, name, relative string) (*receiveDestination, error) {
	// Text and links are read in the app, so they never land in a folder.
	if settings.configuredDir == "" || kind != "file" {
		var targetRel string
		if relative != "" {
			targetRel = filepath.Join("inbox", fp, jobHex+"-tree", filepath.FromSlash(relative))
		} else {
			targetRel = filepath.Join("inbox", fp, id, name)
		}
		return &receiveDestination{settings: settings, root: d.root, targetRel: targetRel}, nil
	}
	dir, err := validateReceivingDir(settings.configuredDir, d.dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	targetRel := name
	if relative != "" {
		targetRel = filepath.FromSlash(relative)
	}
	if targetRel == "" || !filepath.IsLocal(targetRel) {
		_ = root.Close()
		return nil, errors.New("invalid destination path")
	}
	return &receiveDestination{settings: settings, root: root, ownsRoot: true, external: true, configuredDir: dir, targetRel: targetRel}, nil
}

func parseReceiveMetadata(r *http.Request) (receiveMetadata, error) {
	var meta receiveMetadata
	if raw := r.Header.Get("X-Mtime"); raw != "" {
		if len(raw) > 32 {
			return meta, errors.New("invalid mtime metadata")
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 || v > maxReceivedMtimeNano {
			return meta, errors.New("invalid mtime metadata")
		}
		meta.hasMtime = true
		meta.mtime = time.Unix(0, v).UTC()
	}
	if raw := r.Header.Get("X-Mode"); raw != "" {
		if len(raw) > 8 {
			return meta, errors.New("invalid permission metadata")
		}
		v, err := strconv.ParseUint(raw, 8, 32)
		if err != nil || v > 0777 {
			return meta, errors.New("invalid permission metadata")
		}
		meta.hasMode = true
		meta.perm = os.FileMode(v)
	}
	return meta, nil
}

// parseJobSize reads how many files and bytes the whole transfer holds. The
// sender's word is only used to describe the request and to cap what one
// approval admits.
func parseJobSize(r *http.Request, index int, size int64) (int, int64, error) {
	rawFiles, rawBytes := r.Header.Get("X-Job-Files"), r.Header.Get("X-Job-Bytes")
	if rawFiles == "" && rawBytes == "" {
		return 0, 0, nil
	}
	files, e := strconv.Atoi(rawFiles)
	bytes, be := strconv.ParseInt(rawBytes, 10, 64)
	if e != nil || be != nil || files <= index || files > 10000 || bytes < size {
		return 0, 0, errors.New("invalid transfer size")
	}
	return files, bytes, nil
}

func effectiveReceiveMode(meta receiveMetadata, settings receiveSettings) os.FileMode {
	if settings.preservePermissions && meta.hasMode {
		// Unix permission bits only: never preserve setuid, setgid or sticky.
		return meta.perm & 0777
	}
	return 0600
}

// stagedPathMatches requires the root-confined name to still describe the
// regular file we opened, not a symlink or a replacement. The private state
// directory and existing active-transfer lock remain the ownership boundary.
func stagedPathMatches(root *os.Root, rel string, expected os.FileInfo) bool {
	if expected == nil || !expected.Mode().IsRegular() {
		return false
	}
	current, err := root.Lstat(rel)
	return err == nil && current.Mode().IsRegular() && os.SameFile(expected, current) && expected.Size() == current.Size()
}

func stagedDescriptorInfo(root *os.Root, rel string, file *os.File) (os.FileInfo, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !stagedPathMatches(root, rel, info) {
		return nil, errors.New("staged file changed")
	}
	return info, nil
}

func applyStagedMetadata(flush flusher, root *os.Root, rel string, file *os.File, meta receiveMetadata, settings receiveSettings) error {
	if _, err := stagedDescriptorInfo(root, rel, file); err != nil {
		return err
	}
	// Apply mode to the already-verified descriptor. Root.Chmod on Linux
	// can invoke fchmodat2, which Android's app seccomp policy rejects;
	// File.Chmod uses the supported descriptor operation instead and cannot
	// chmod a replacement pathname.
	if err := file.Chmod(effectiveReceiveMode(meta, settings)); err != nil {
		return err
	}
	if settings.preserveTimes && meta.hasMtime {
		if _, err := stagedDescriptorInfo(root, rel, file); err != nil {
			return err
		}
		if err := root.Chtimes(rel, meta.mtime, meta.mtime); err != nil {
			return err
		}
	}
	if _, err := stagedDescriptorInfo(root, rel, file); err != nil {
		return err
	}
	return flush.sync(file)
}

var errUnverified = errors.New("staged content verification failed")

func copyStagedToExternal(flush flusher, src *os.File, destRoot *os.Root, destTmpRel string, digest []byte, total int64, meta receiveMetadata, settings receiveSettings) error {
	srcInfo, err := src.Stat()
	if err != nil || !srcInfo.Mode().IsRegular() || srcInfo.Size() != total {
		return errors.New("staged file changed")
	}
	if _, err = src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	dst, err := destRoot.OpenFile(destTmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = destRoot.Remove(destTmpRel)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, total+1))
	if err != nil {
		_ = dst.Close()
		return err
	}
	if n != total || subtle.ConstantTimeCompare(h.Sum(nil), digest) != 1 {
		_ = dst.Close()
		return errUnverified
	}
	if err = dst.Chmod(effectiveReceiveMode(meta, settings)); err == nil {
		err = flush.sync(dst)
	}
	c := dst.Close()
	if err == nil {
		err = c
	}
	if err != nil {
		return err
	}
	if settings.preserveTimes && meta.hasMtime {
		if err = destRoot.Chtimes(destTmpRel, meta.mtime, meta.mtime); err != nil {
			return err
		}
	}
	ok = true
	return nil
}

func ensureDestParent(root *os.Root, rel string) error {
	dir := filepath.Dir(rel)
	if dir == "." || dir == "" {
		return nil
	}
	current := ""
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		if !safeName(part) {
			return errors.New("unsafe destination path")
		}
		if current == "" {
			current = part
		} else {
			current = filepath.Join(current, part)
		}
		info, err := root.Lstat(current)
		if err == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("destination parent is not a real directory")
			}
			continue
		}
		if !os.IsNotExist(err) {
			return err
		}
		if err = root.Mkdir(current, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		info, err = root.Lstat(current)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("destination parent is not a real directory")
		}
	}
	return nil
}

type publishOutcome struct {
	result     string
	storedRel  string
	storedName string
	backupRel  string
}

func sameStagedInode(root *os.Root, tmpRel string, existing os.FileInfo) bool {
	temporary, err := root.Lstat(tmpRel)
	return err == nil && temporary.Mode().IsRegular() && existing.Mode().IsRegular() && os.SameFile(temporary, existing)
}

func renameCandidate(base string, n int) string {
	if n <= 0 {
		return base
	}
	ext := filepath.Ext(base)
	if ext == base {
		ext = ""
	}
	stem := strings.TrimSuffix(base, ext)
	suffix := " (" + strconv.Itoa(n) + ")"
	maxStem := 240 - len(suffix) - len(ext)
	if maxStem < 1 {
		ext = ""
		stem = base
		maxStem = 240 - len(suffix)
		if maxStem < 1 {
			maxStem = 1
		}
	}
	if len(stem) > maxStem {
		runes := []rune(stem)
		for len(string(runes)) > maxStem && len(runes) > 0 {
			runes = runes[:len(runes)-1]
		}
		stem = string(runes)
	}
	return stem + suffix + ext
}

func existingContentMatches(root *os.Root, rel string, expected os.FileInfo, digest []byte, total int64) (bool, error) {
	if !expected.Mode().IsRegular() || expected.Size() != total {
		return false, nil
	}
	f, err := root.Open(rel)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(expected, info) {
		return false, errors.New("destination changed")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, total+1))
	if err != nil {
		return false, err
	}
	if n != total {
		return false, nil
	}
	return subtle.ConstantTimeCompare(h.Sum(nil), digest) == 1, nil
}

func publishRenamed(root *os.Root, tmpRel, targetRel string) (publishOutcome, error) {
	dir := filepath.Dir(targetRel)
	base := filepath.Base(targetRel)
	try := func(candidate string) (bool, error) {
		if !safeName(candidate) {
			return false, nil
		}
		candidateRel := candidate
		if dir != "." {
			candidateRel = filepath.Join(dir, candidate)
		}
		err := publishReceiveAbsent(root, tmpRel, candidateRel)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, err
	}
	for n := 1; n <= 999; n++ {
		done, err := try(renameCandidate(base, n))
		if err != nil {
			return publishOutcome{}, err
		}
		if done {
			candidate := renameCandidate(base, n)
			return publishOutcome{result: "renamed", storedRel: joinRel(dir, candidate), storedName: candidate}, nil
		}
	}
	for i := 0; i < 8; i++ {
		ext := filepath.Ext(base)
		if ext == base {
			ext = ""
		}
		stem := strings.TrimSuffix(base, ext)
		suffix := "-" + random()[:12]
		maxStem := 240 - len(suffix) - len(ext)
		if maxStem < 1 {
			ext = ""
			stem = base
			maxStem = 240 - len(suffix)
			if maxStem < 1 {
				continue
			}
		}
		if len(stem) > maxStem {
			runes := []rune(stem)
			for len(string(runes)) > maxStem && len(runes) > 0 {
				runes = runes[:len(runes)-1]
			}
			stem = string(runes)
		}
		candidate := stem + suffix + ext
		done, err := try(candidate)
		if err != nil {
			return publishOutcome{}, err
		}
		if done {
			return publishOutcome{result: "renamed", storedRel: joinRel(dir, candidate), storedName: candidate}, nil
		}
	}
	return publishOutcome{}, errReceiveConflict
}

func joinRel(dir, name string) string {
	if dir == "." || dir == "" {
		return name
	}
	return filepath.Join(dir, name)
}

// publishReceived applies the configured conflict policy to a verified staged
// temp file. It never follows a destination symlink and never overwrites unless
// the replace policy was explicitly selected.
func publishReceived(root *os.Root, tmpRel, targetRel, policy string, digest []byte, total int64) (publishOutcome, error) {
	if !filepath.IsLocal(targetRel) {
		return publishOutcome{}, errReceiveConflict
	}
	for attempt := 0; attempt < 16; attempt++ {
		info, err := root.Lstat(targetRel)
		if os.IsNotExist(err) {
			lerr := publishReceiveAbsent(root, tmpRel, targetRel)
			if lerr == nil {
				return publishOutcome{result: "published", storedRel: targetRel, storedName: filepath.Base(targetRel)}, nil
			}
			if errors.Is(lerr, fs.ErrExist) {
				continue
			}
			return publishOutcome{}, lerr
		}
		if err != nil {
			return publishOutcome{}, err
		}
		// An interrupted publish may have linked the staged inode before the
		// inbox record committed. Recover only that exact verified inode.
		if sameStagedInode(root, tmpRel, info) {
			_ = root.Remove(tmpRel)
			return publishOutcome{result: "published", storedRel: targetRel, storedName: filepath.Base(targetRel)}, nil
		}
		switch policy {
		case "reject":
			return publishOutcome{}, errReceiveConflict
		case "skip":
			return publishOutcome{result: "skipped", storedRel: targetRel, storedName: filepath.Base(targetRel)}, nil
		case "replace":
			if !receiveReplaceSupported || !info.Mode().IsRegular() {
				return publishOutcome{}, errReceiveConflict
			}
			backup := ""
			backupName := ".device-share-backup-" + random()[:16]
			backupRel := joinRel(filepath.Dir(targetRel), backupName)
			if lerr := root.Link(targetRel, backupRel); lerr == nil {
				backup = backupRel
			}
			if rerr := root.Rename(tmpRel, targetRel); rerr != nil {
				if backup != "" {
					_ = root.Remove(backup)
				}
				if errors.Is(rerr, fs.ErrExist) {
					continue
				}
				return publishOutcome{}, rerr
			}
			return publishOutcome{result: "replaced", storedRel: targetRel, storedName: filepath.Base(targetRel), backupRel: backup}, nil
		case "compare":
			if info.Mode().IsRegular() {
				if match, cerr := existingContentMatches(root, targetRel, info, digest, total); cerr == nil && match {
					return publishOutcome{result: "present", storedRel: targetRel, storedName: filepath.Base(targetRel)}, nil
				}
			}
			return publishRenamed(root, tmpRel, targetRel)
		case "rename":
			return publishRenamed(root, tmpRel, targetRel)
		default:
			return publishOutcome{}, errReceiveConflict
		}
	}
	return publishOutcome{}, errReceiveConflict
}

func sameTransferItem(it Item, transferKey string, digest []byte, total int64, kind string) bool {
	return it.TransferKey == transferKey && it.Digest == hex.EncodeToString(digest) && it.Size == total && it.Kind == kind
}

func (d *daemon) storedItemAvailable(it Item, total int64) bool {
	var info os.FileInfo
	var err error
	if filepath.IsAbs(it.Path) {
		info, err = os.Lstat(it.Path)
	} else {
		info, err = d.root.Lstat(it.Path)
	}
	return err == nil && info.Mode().IsRegular() && info.Size() == total
}

// offerSpeed tells the sender which faster ways to send this version takes.
func offerSpeed(w http.ResponseWriter) {
	w.Header().Set("X-Streams", strconv.Itoa(manyStreams))
	w.Header().Set(laneHeader, strconv.Itoa(laneCount))
	w.Header().Set(bundleHeader, "1")
}

func setReceiveResult(w http.ResponseWriter, result, storedName string) {
	offerSpeed(w)
	w.Header().Set("X-Receive-Result", result)
	if storedName != "" {
		w.Header().Set("X-Receive-Name", hex.EncodeToString([]byte(storedName)))
	}
}

const resumeSyncLimit = 16 << 20

// tornManifest reports a resume note cut short by a crash: a proper prefix of
// the expected note, or blocks the filesystem allocated but never wrote.
func tornManifest(got, want string) bool {
	return len(got) < len(want) && strings.HasPrefix(want, got) || strings.ContainsRune(got, 0)
}

// resumeNotes lists the notes kept next to partial files.
func (d *daemon) resumeNotes() ([]os.FileInfo, error) {
	entries, err := os.ReadDir(filepath.Join(d.dir, ".partial"))
	if err != nil {
		return nil, err
	}
	var notes []os.FileInfo
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".digest") {
			if info, err := ent.Info(); err == nil { // else it is gone by now
				notes = append(notes, info)
			}
		}
	}
	return notes, nil
}

func (d *daemon) receive(w http.ResponseWriter, r *http.Request) {
	if (r.Method != "PUT" && r.Method != "HEAD") || !strings.HasPrefix(r.URL.Path, "/peer/v1/") || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.NotFound(w, r)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		http.Error(w, "busy", 429)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(45 * time.Minute))
	if r.URL.Path == peerBundlePath {
		d.receiveBundle(w, r)
		return
	}
	d.receiveItem(w, r, nil)
}

// receiveItem takes one file or message. A bundled one is small and complete
// in memory: it is sent again rather than resumed, so nothing is noted for it.
func (d *daemon) receiveItem(w http.ResponseWriter, r *http.Request, bundle *flushTogether) {
	flush, bundled := flusher(&d.flush), bundle != nil
	if bundled {
		flush = bundle
	}
	fp := fingerprint(r.TLS.PeerCertificates[0].Raw)
	p, ok := d.peerByFingerprint(fp)
	if !ok {
		http.Error(w, "revoked", 403)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/peer/v1/")
	a, b, cut := strings.Cut(id, "-")
	raw, e := hex.DecodeString(a)
	n, en := strconv.Atoi(b)
	name, ne := hex.DecodeString(r.Header.Get("X-File"))
	sum, se := hex.DecodeString(r.Header.Get("X-SHA256"))
	kind := r.Header.Get("X-Kind")
	tail := wantsTailDigest(r) // the digest follows the content
	total, te := strconv.ParseInt(r.Header.Get("X-Total"), 10, 64)
	if !cut || e != nil || len(raw) != 32 || en != nil || n < 0 || n >= 10000 || strconv.Itoa(n) != b || ne != nil || !safeName(string(name)) || se != nil || len(sum) != 32 && !(tail && kind == "file") || te != nil || total < 0 || kind != "file" && kind != "text" && kind != "clipboard" && kind != "url" || kind != "file" && total > 1<<20 {
		http.Error(w, "invalid metadata", 400)
		return
	}
	relative := ""
	if encoded := r.Header.Get("X-Relative"); encoded != "" {
		rel, re := hex.DecodeString(encoded)
		if re != nil || !safeRelative(string(rel)) || filepath.Base(string(rel)) != string(name) || kind != "file" {
			http.Error(w, "invalid relative path", 400)
			return
		}
		relative = string(rel)
	}
	meta, e := parseReceiveMetadata(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	attempt := r.Header.Get(sendAttemptHeader)
	if attempt != "" && !validReceivingFingerprint(attempt) {
		http.Error(w, "invalid metadata", 400)
		return
	}
	if !p.allows(kind) {
		http.Error(w, "peer permission denied", 403)
		return
	}
	settings := d.snapshotReceiveSettings(p.Name, fp)
	dst, e := openReceiveDestination(d, settings, kind, fp, id, a, string(name), relative)
	if e != nil {
		http.Error(w, "receiving directory unavailable", 507)
		return
	}
	defer dst.close()
	transferKey := fp + "-" + id
	lanes := r.Header.Get(laneHeader)
	if lanes != "" && (r.Method != "PUT" || !tail || bundled || lanes != "main" && lanes != "side") {
		http.Error(w, "invalid metadata", 400)
		return
	}
	if lanes == "side" {
		d.joinLane(w, r, filepath.Join(".partial", transferKey))
		return
	}
	notice := incomingNotice{Peer: p.Name, Fingerprint: fp, TransferKey: transferKey, Name: string(name), Relative: relative, Kind: kind, Digest: hex.EncodeToString(sum), Size: total, Mtime: r.Header.Get("X-Mtime"), Mode: r.Header.Get("X-Mode"), ConflictPolicy: settings.conflictPolicy, ReceivingDirectory: dst.configuredDir, PreserveTimes: settings.preserveTimes, PreservePermissions: settings.preservePermissions}
	if notice.Files, notice.Bytes, e = parseJobSize(r, n, total); e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	d.mu.Lock()
	if item, sameKey, conflict := d.receipts.firstConflict(d.data.Inbox, transferKey, dst.targetRel, !dst.external); conflict {
		known := sum
		if tail && sameKey {
			// The sender compares this with its own file.
			known, _ = hex.DecodeString(item.Digest)
		}
		available := sameKey && sameTransferItem(item, transferKey, known, total, kind) && d.storedItemAvailable(item, total)
		if available {
			d.recordPublishedAttemptLocked(fp, a, attempt, n, notice.Files, time.Now())
		}
		d.mu.Unlock()
		available = available && d.flushReceipts(flush) == nil
		if available {
			if tail {
				w.Header().Set("X-SHA256", item.Digest)
			}
			setReceiveResult(w, "complete", "")
			w.Header().Set("X-Complete", "1")
			w.WriteHeader(200)
		} else {
			http.Error(w, "existing or conflicting completed transfer", 409)
		}
		return
	}
	if d.inboxFullLocked(1, transferKey) {
		d.mu.Unlock()
		http.Error(w, "inbox full", 507)
		return
	}
	d.mu.Unlock()
	// Older Android releases have no public atomic no-overwrite rename
	// primitive for untrusted apps. They can still advertise already
	// recorded receipts above; reject new receives before staging bytes.
	if !receivePublicationAvailable() {
		http.Error(w, "native receiving requires Android 11 or later", http.StatusServiceUnavailable)
		return
	}
	temp := filepath.Join(".partial", fp+"-"+id)
	if bundled {
		temp = filepath.Join(".partial", bundleStage+random())
	}
	digestPath := temp + ".digest"
	// The notes of partial files, read before taking the lock everyone needs.
	var notes []os.FileInfo
	if _, e := d.root.Stat(temp); os.IsNotExist(e) && r.Method == "PUT" && !bundled {
		if notes, e = d.resumeNotes(); e != nil {
			http.Error(w, "staging unavailable", 507)
			return
		}
	}
	d.mu.Lock()
	if r.Method == http.MethodPut && d.isTransferCancelledLocked(fp, a, attempt) {
		d.mu.Unlock()
		http.Error(w, "transfer cancelled", 408)
		return
	}
	gate, allowed := d.incomingGateLocked(w, r, notice, settings)
	if !allowed {
		d.mu.Unlock()
		return
	}
	gate.job, gate.attempt = a, attempt
	if _, exists := d.active[temp]; exists {
		d.mu.Unlock()
		http.Error(w, "transfer already active", 409)
		return
	}
	if len(notes) > 0 {
		count := len(d.active)
		for _, note := range notes {
			base := filepath.Join(".partial", strings.TrimSuffix(note.Name(), ".digest"))
			_, working := d.active[base]
			// 1.0 kept the staged copy of files it had already saved elsewhere.
			_, received, _ := d.receipts.firstConflict(d.data.Inbox, filepath.Base(base), "", false)
			if working {
				continue // already counted
			}
			if received || time.Since(note.ModTime()) > 72*time.Hour {
				// Remove the manifest last so an interrupted cleanup cannot orphan content.
				if e := d.root.Remove(base); e == nil || os.IsNotExist(e) {
					_ = d.root.Remove(filepath.Join(".partial", note.Name()))
					continue
				}
			}
			count++
		}
		if count >= 64 {
			d.mu.Unlock()
			http.Error(w, "partial capacity reached", 507)
			return
		}
	}
	if bundled { // its staged name is its own
		d.mu.Unlock()
	} else {
		d.active[temp] = struct{}{}
		d.mu.Unlock()
		if r.Method == http.MethodPut {
			defer transferRunning()()
		}
		defer func() { d.mu.Lock(); delete(d.active, temp); d.mu.Unlock() }()
	}
	version := r.Header.Get("X-SHA256")
	if tail {
		version = "tail " + r.Header.Get("X-Mtime")
	}
	manifest := version + ":" + r.Header.Get("X-Total") + ":" + r.Header.Get("X-File") + ":" + r.Header.Get("X-Relative") + ":" + kind
	var read *os.File
	if !bundled {
		read, e = d.root.Open(digestPath)
	}
	if read != nil {
		previous, er := io.ReadAll(io.LimitReader(read, 4096))
		read.Close()
		if er == nil && (tornManifest(string(previous), manifest) || strings.HasPrefix(string(previous), "tail ") != tail) {
			// Power was lost while this note was being written, so the staged
			// bytes are not trustworthy either. Or one of the two devices was
			// updated midway. Start this file again.
			if e := d.root.Remove(temp); e != nil && !os.IsNotExist(e) {
				http.Error(w, "staging unavailable", 507)
				return
			}
			if e := d.root.Remove(digestPath); e != nil {
				http.Error(w, "staging unavailable", 507)
				return
			}
			read = nil
		} else if er != nil || string(previous) != manifest {
			http.Error(w, "conflicting resume metadata", 409)
			return
		}
	} else if !bundled && !os.IsNotExist(e) {
		http.Error(w, "resume metadata unavailable", 507)
		return
	}
	size := int64(0)
	var existingStage os.FileInfo
	if info, e := d.root.Lstat(temp); e == nil {
		if !info.Mode().IsRegular() || info.Size() > total {
			http.Error(w, "bad staged file", 409)
			return
		}
		existingStage = info
		size = info.Size()
	} else if !os.IsNotExist(e) {
		http.Error(w, "staging unavailable", 507)
		return
	}
	if r.Method == "HEAD" {
		offerSpeed(w)
		if d.lanesTaken() {
			w.Header().Del(laneHeader)
		}
		w.Header().Set("X-Offset", strconv.FormatInt(size, 10))
		w.WriteHeader(200)
		return
	}
	offset, oe := strconv.ParseInt(r.Header.Get("X-Offset"), 10, 64)
	length := total - size
	if lanes != "" && d.lanesTaken() {
		http.Error(w, "busy", 429)
		return
	}
	if lanes != "" {
		length = -1
	} else if tail {
		length += sha256.Size
	}
	if oe != nil || offset != size || r.ContentLength != length {
		http.Error(w, "invalid resume position", 409)
		return
	}
	if read == nil && !bundled {
		mf, me := d.root.OpenFile(digestPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if me == nil {
			_, me = mf.WriteString(manifest)
			// Small files are quicker to resend than to resume, so losing
			// this note to a power cut costs nothing.
			if me == nil && total > resumeSyncLimit {
				me = mf.Sync()
			}
			mc := mf.Close()
			if me == nil {
				me = mc
			}
		}
		if me != nil {
			http.Error(w, "resume metadata storage failed", 507)
			return
		}
	}
	// Keep one descriptor for append, digest verification and metadata.
	// A new stage uses an exclusive create; a resumed stage must be the
	// same regular file observed before opening, never a symlink.
	flags := os.O_APPEND | os.O_RDWR
	if existingStage == nil {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, e := d.root.OpenFile(temp, flags, 0600)
	if e != nil {
		http.Error(w, "staging unavailable", 507)
		return
	}
	defer f.Close()
	if bundled {
		defer d.root.Remove(temp) // gone already if it was published
	}
	initial, e := stagedDescriptorInfo(d.root, temp, f)
	if e != nil || initial.Size() != size || existingStage != nil && !os.SameFile(existingStage, initial) {
		http.Error(w, "bad staged file", 409)
		return
	}
	// Hash what is already staged, then the rest as it is written, so the
	// whole file is checked without reading it back.
	hash := sha256.New()
	body := approvedIncomingReader{Reader: r.Body, d: d, gate: gate, notice: notice}
	var join *laneJoin
	if lanes != "" {
		var end func()
		join, end = d.openLanes(w, r, temp, size, total)
		defer end()
		body.Reader = join
	}
	if _, e = io.CopyN(hash, io.NewSectionReader(f, 0, size), size); e != nil {
		http.Error(w, "staged file unavailable", 507)
		return
	}
	got, e := copyHashed(f, hash, body, size, total-size)
	got += size
	if e == nil && got == total && join != nil {
		sum, e = join.digest()
	} else if e == nil && got == total && tail {
		sum = make([]byte, sha256.Size)
		_, e = io.ReadFull(body, sum)
	}
	if e != nil || got != total {
		_ = f.Sync() // keep the partial copy for a later resume
		http.Error(w, "incomplete transfer", 422)
		return
	}
	verifiedInfo, identityErr := stagedDescriptorInfo(d.root, temp, f)
	unverified := func() {
		// Never remove a substituted pathname on verification failure.
		if identityErr == nil && os.SameFile(initial, verifiedInfo) {
			_ = f.Close()
			_ = d.root.Remove(temp)
			_ = d.root.Remove(digestPath)
		}
		http.Error(w, "transfer failed verification", 422)
	}
	if identityErr != nil || verifiedInfo.Size() != total {
		unverified()
		return
	}
	if subtle.ConstantTimeCompare(sum, hash.Sum(nil)) != 1 || !stagedPathMatches(d.root, temp, verifiedInfo) {
		unverified()
		return
	}
	d.mu.Lock()
	cancelled := d.isTransferCancelledLocked(fp, a, attempt)
	d.mu.Unlock()
	if r.Context().Err() != nil || cancelled {
		http.Error(w, "transfer cancelled", 408)
		return
	}
	if !(approvedIncomingReader{d: d, gate: gate, notice: notice}).allowed() {
		http.Error(w, "incoming authorization invalidated", 403)
		return
	}
	// Both branches flush the verified bytes to disk before publication.
	publishTmpRel := temp
	if e = applyStagedMetadata(flush, d.root, temp, f, meta, settings); e != nil {
		http.Error(w, "staging metadata update failed", 507)
		return
	}
	if dst.external {
		if e = ensureDestParent(dst.root, dst.targetRel); e != nil {
			http.Error(w, "recipient storage unavailable", 507)
			return
		}
		publishTmpRel = joinRel(filepath.Dir(dst.targetRel), ".device-share-"+random())
		// On the same filesystem a second name is enough; otherwise copy.
		if linkAcross(d.root, temp, dst.root, publishTmpRel) != nil {
			if e = copyStagedToExternal(flush, f, dst.root, publishTmpRel, sum, total, meta, settings); errors.Is(e, errUnverified) {
				unverified()
				return
			} else if e != nil {
				http.Error(w, "recipient storage unavailable", 507)
				return
			}
		}
	}
	externalPrepared := dst.external
	cleanupExternal := func() {
		if externalPrepared {
			_ = dst.root.Remove(publishTmpRel)
		}
	}
	// Close the verified descriptor before publication for portability.
	if e = f.Close(); e != nil {
		cleanupExternal()
		http.Error(w, "staging unavailable", 507)
		return
	}

	placed := d.flush.place()
	d.mu.Lock()
	unlock := sync.OnceFunc(func() { d.mu.Unlock(); placed() })
	defer unlock()
	if r.Context().Err() != nil || d.isTransferCancelledLocked(fp, a, attempt) {
		cleanupExternal()
		http.Error(w, "transfer cancelled", 408)
		return
	}
	current, still := d.data.Peers[p.Name]
	if !still || current.Fingerprint != fp || !current.allows(kind) || !d.incomingGateStillValidLocked(gate, notice) {
		cleanupExternal()
		http.Error(w, "revoked", 403)
		return
	}
	if item, sameKey, conflict := d.receipts.firstConflict(d.data.Inbox, transferKey, dst.targetRel, !dst.external); conflict {
		cleanupExternal()
		if sameKey && sameTransferItem(item, transferKey, sum, total, kind) {
			d.recordPublishedAttemptLocked(fp, a, attempt, n, notice.Files, time.Now())
			unlock()
			if e := d.flushReceipts(flush); e != nil {
				http.Error(w, "publish failed", 507)
				return
			}
			setReceiveResult(w, "complete", "")
			w.WriteHeader(200)
		} else {
			http.Error(w, "conflicting transfer", 409)
		}
		return
	}
	if d.inboxFullLocked(1, transferKey) {
		cleanupExternal()
		http.Error(w, "inbox full", 507)
		return
	}
	if !dst.external {
		if e = ensureDestParent(d.root, dst.targetRel); e != nil {
			http.Error(w, "recipient storage unavailable", 507)
			return
		}
	}
	// This is a private daemon stage, not a lock against arbitrary external
	// same-user writers. Still fail closed if its name no longer matches
	// the descriptor whose bytes and permissions were just verified.
	if !dst.external && !stagedPathMatches(d.root, temp, verifiedInfo) {
		http.Error(w, "staged file changed", 409)
		return
	}
	outcome, e := publishReceived(dst.root, publishTmpRel, dst.targetRel, settings.conflictPolicy, sum, total)
	if e != nil {
		cleanupExternal()
		if errors.Is(e, errReceiveConflict) {
			http.Error(w, "unavailable or existing destination", 409)
		} else {
			http.Error(w, "recipient storage unavailable", 507)
		}
		return
	}
	if outcome.result == "skipped" || outcome.result == "present" {
		cleanupExternal()
		_ = d.root.Remove(temp)
		_ = d.root.Remove(digestPath)
		d.recordPublishedAttemptLocked(fp, a, attempt, n, notice.Files, time.Now())
		d.finishIncomingLocked(gate, notice)
		setReceiveResult(w, outcome.result, "")
		w.WriteHeader(200)
		return
	}
	item := Item{TransferKey: transferKey, Digest: hex.EncodeToString(sum), Name: string(name), Path: dst.itemPath(outcome.storedRel), Kind: kind, Size: got, Sender: p.Name, Received: time.Now()}
	if e = d.appendReceiptLocked(item); e != nil {
		if outcome.result == "replaced" {
			if outcome.backupRel != "" {
				_ = dst.root.Rename(outcome.backupRel, outcome.storedRel)
			} else {
				_ = dst.root.Remove(outcome.storedRel)
			}
		} else {
			_ = dst.root.Remove(outcome.storedRel)
		}
		cleanupExternal()
		http.Error(w, "publish failed", 507)
		return
	}
	d.recordPublishedAttemptLocked(fp, a, attempt, n, notice.Files, time.Now())
	d.finishIncomingLocked(gate, notice)
	unlock()
	// Nothing is acknowledged until the receipt and the file's new name are on disk.
	if e = d.flushPlaced(flush, dst.root, outcome.storedRel); e != nil {
		http.Error(w, "publish failed", 507)
		return
	}
	if outcome.backupRel != "" {
		_ = dst.root.Remove(outcome.backupRel)
	}
	cleanupExternal()
	_ = d.root.Remove(temp)
	_ = d.root.Remove(digestPath)
	setReceiveResult(w, outcome.result, outcome.storedName)
	w.WriteHeader(201)
}
