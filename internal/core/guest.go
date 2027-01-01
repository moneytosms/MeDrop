package core

// The page for a phone without MeDrop. internal/guest serves it; this file
// picks the network, asks the person here before anything is taken, and puts
// accepted files in the inbox the same way a paired device's files arrive.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"deviceshare/internal/guest"
)

type guestState struct {
	mu      sync.Mutex // one open or close at a time
	server  *guest.Server
	network string   // "lan", "mesh" or "direct"
	paths   []string // full paths currently offered, for switching network
	swept   bool
	// asks maps the transfer key of each question from the page to what was
	// asked. Guarded by daemon.mu, like the notices themselves.
	asks map[string]*guestBatch
}

// guestView is the open page for a phone without MeDrop.
type guestView struct {
	URL      string    `json:"url"`
	Expires  time.Time `json:"expires"`
	Files    []string  `json:"files"`              // names offered for download
	Visited  bool      `json:"visited"`            // somebody opened the page
	Network  string    `json:"network,omitempty"`  // "lan", "mesh" or "direct"
	Networks []string  `json:"networks,omitempty"` // available choices of these
	// Phones are the browsers on the page now and what each last asked for.
	Phones   []guest.Phone `json:"phones,omitempty"`
	Unopened bool          `json:"unopened,omitempty"` // made by a tap, and nobody came yet
}

// guestPreviewMax is the largest picture read to make a small preview of it.
const guestPreviewMax = 16 << 20

// Replaced in tests.
var (
	guestIdle  = guest.IdleTimeout
	guestRoute = func() string {
		// Connecting a datagram socket sends nothing; it only asks which
		// address this computer would use to leave its network.
		c, err := net.Dial("udp4", "192.0.2.1:9")
		if err != nil {
			return ""
		}
		defer c.Close()
		return hostIP(c.LocalAddr().String())
	}
)

func isGuestLAN(n localNetwork) bool {
	if n.Kind != "lan" {
		return false
	}
	ip, err := netip.ParseAddr(n.Address)
	return err == nil && ip.Is4() && (ip.IsPrivate() || ip.IsLoopback())
}

func isGuestMesh(n localNetwork) bool {
	if n.Kind != "mesh" {
		return false
	}
	ip, err := netip.ParseAddr(n.Address)
	return err == nil && ip.Is4() && pairingMeshRange.Contains(ip)
}

func isGuestDirect(n localNetwork) bool { return isGuestLAN(n) && isDirectLink(n) }

func guestNetworkKinds(networks []localNetwork) []string {
	var hasLAN, hasMesh, hasDirect bool
	for _, n := range networks {
		hasLAN = hasLAN || isGuestLAN(n) && !isDirectLink(n)
		hasDirect = hasDirect || isGuestDirect(n)
		hasMesh = hasMesh || isGuestMesh(n)
	}
	var out []string
	if hasLAN {
		out = append(out, "lan")
	}
	if hasMesh {
		out = append(out, "mesh")
	}
	if hasDirect {
		out = append(out, "direct")
	}
	return out
}

// guestAddress picks the private Wi-Fi, hotspot, cable or Tailscale address a
// phone can reach. Public and virtual addresses never are. A hotspot this
// computer runs comes first on LAN. With no choice, LAN is preferred and mesh
// (Tailscale, 100.64.0.0/10) is used only when there is no LAN address.
func guestAddress(networks []localNetwork, route, choice string) (localNetwork, bool) {
	rank := func(n localNetwork) int {
		name := strings.ToLower(n.Interface)
		switch {
		case name == "bridge100" && strings.HasPrefix(n.Address, "192.168.64."):
			return 4 // usually a virtual machine's network
		case name == "bridge100" || n.Address == "192.168.137.1": // macOS and Windows sharing
			return 0
		case n.Address == route:
			return 1
		case strings.HasPrefix(name, "wl"), strings.HasPrefix(name, "wi-fi"), strings.HasPrefix(name, "en"), strings.HasPrefix(name, "eth"):
			return 2
		}
		return 3
	}
	var lan, mesh, direct []localNetwork
	for _, n := range networks {
		if isGuestDirect(n) {
			direct = append(direct, n)
		} else if isGuestLAN(n) {
			lan = append(lan, n)
		} else if isGuestMesh(n) {
			mesh = append(mesh, n)
		}
	}
	pickLAN := func() (localNetwork, bool) {
		if len(lan) == 0 {
			return localNetwork{}, false
		}
		return slices.MinFunc(lan, func(a, b localNetwork) int {
			if c := rank(a) - rank(b); c != 0 {
				return c
			}
			return strings.Compare(a.Interface+a.Address, b.Interface+b.Address)
		}), true
	}
	pickMesh := func() (localNetwork, bool) {
		if len(mesh) == 0 {
			return localNetwork{}, false
		}
		return slices.MinFunc(mesh, func(a, b localNetwork) int {
			if (a.Address == route) != (b.Address == route) {
				if a.Address == route {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Interface+a.Address, b.Interface+b.Address)
		}), true
	}
	switch choice {
	case "lan":
		return pickLAN()
	case "mesh":
		return pickMesh()
	case "direct":
		if len(direct) > 0 {
			return direct[0], true
		}
	case "":
		if len(lan) == 0 && len(direct) > 0 {
			return direct[0], true
		}
		if len(lan) > 0 {
			return pickLAN()
		}
		return pickMesh()
	}
	return localNetwork{}, false
}

func (d *daemon) guestView() *guestView {
	d.guest.mu.Lock()
	s := d.guest.server
	network := d.guest.network
	d.guest.mu.Unlock()
	if s == nil {
		return nil
	}
	select {
	case <-s.Done():
		return nil
	default:
	}
	var choices []string
	if nets, err := localNetworks(); err == nil {
		choices = guestNetworkKinds(nets)
	} else if network != "" {
		choices = []string{network}
	}
	return &guestView{URL: s.URL(), Expires: s.Expires(), Files: s.Names(), Visited: s.Visited(), Network: network, Networks: choices, Phones: s.Phones(), Unopened: s.Unopened()}
}

func (d *daemon) controlGuest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var q struct {
			Paths     []string `json:"paths"`
			Network   string   `json:"network"`
			KeepFiles bool     `json:"keep_files"`
			Shared    bool     `json:"shared"` // several phones may use the link
			Add       bool     `json:"add"`    // offer these too, on the page already open
			Brief     bool     `json:"brief"`  // made by a tap: close it soon unless it is opened
		}
		if !decode(w, r, &q) {
			return
		}
		switch q.Network {
		case "", "lan", "mesh", "direct":
		default:
			http.Error(w, "choose Wi-Fi or Tailscale", http.StatusBadRequest)
			return
		}
		if q.KeepFiles && len(q.Paths) > 0 {
			http.Error(w, "choose files or keep the open ones", http.StatusBadRequest)
			return
		}
		for _, p := range q.Paths {
			if !filepath.IsAbs(p) {
				http.Error(w, "choose files by their full path", http.StatusBadRequest)
				return
			}
		}
		if q.Add {
			if added, err := d.addToGuest(q.Paths); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			} else if added {
				break
			}
		}
		if code, err := d.openGuest(q.Paths, q.Network, q.KeepFiles, q.Shared, q.Brief); err != nil {
			http.Error(w, err.Error(), code)
			return
		}
	case http.MethodDelete:
		d.closeGuest()
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	emit(w, d.guestView())
}

func (d *daemon) closeGuest() {
	d.guest.mu.Lock()
	defer d.guest.mu.Unlock()
	if d.guest.server != nil {
		d.guest.server.Close()
		d.guest.server = nil
		d.guest.network = ""
		d.guest.paths = nil
		d.wakeHome()
	}
}

// addToGuest offers more files on the open page, so its link stays the same.
// It reports false when no page is open.
func (d *daemon) addToGuest(paths []string) (bool, error) {
	d.guest.mu.Lock()
	defer d.guest.mu.Unlock()
	s := d.guest.server
	if s == nil {
		return false, nil
	}
	select {
	case <-s.Done():
		return false, nil
	default:
	}
	if err := s.Add(paths); err != nil {
		return false, err
	}
	d.guest.paths = append(d.guest.paths, paths...)
	d.wakeHome()
	return true, nil
}

// openGuest replaces any open page with one for these files. The old one
// stays if the new one cannot be opened.
func (d *daemon) openGuest(paths []string, choice string, keepFiles, shared, brief bool) (int, error) {
	networks, err := localNetworks()
	if err != nil {
		return http.StatusConflict, errors.New("could not read this computer's network")
	}
	network, ok := guestAddress(networks, guestRoute(), choice)
	if !ok {
		if choice == "mesh" {
			return http.StatusConflict, errors.New("connect to Tailscale first")
		}
		return http.StatusConflict, errors.New("connect to Wi-Fi or a hotspot first")
	}
	d.guest.mu.Lock()
	defer d.guest.mu.Unlock()
	if !d.guest.swept {
		d.sweepGuestPartials()
		d.guest.swept = true
	}
	if d.runCtx.Err() != nil {
		return http.StatusServiceUnavailable, errors.New("MeDrop is stopping")
	}
	if keepFiles {
		if s := d.guest.server; s != nil {
			select {
			case <-s.Done():
			default:
				paths = slices.Clone(d.guest.paths)
			}
		}
	}
	s, err := guest.Open(guest.Options{
		IP: network.Address, Computer: d.selfLabel(), Files: paths,
		Receive: guestReceiver{d}, Preview: guestPreview, Idle: guestIdle, Changed: d.wakeHome, Shared: shared, Brief: brief,
		Online: func() bool {
			now, err := localNetworks()
			return err != nil || slices.Contains(now, network)
		},
	})
	if err != nil {
		return http.StatusBadRequest, err
	}
	if d.guest.server != nil {
		d.guest.server.Close()
	}
	d.guest.server = s
	d.guest.network = network.Kind
	if isDirectLink(network) {
		d.guest.network = "direct"
	}
	d.guest.paths = slices.Clone(paths)
	d.wakeHome()
	d.background.Add(1)
	go func() {
		defer d.background.Done()
		select {
		case <-d.runCtx.Done():
			s.Close()
		case <-s.Done():
		}
		s.Wait()
		d.wakeHome()
	}()
	return 0, nil
}

// sweepGuestPartials removes what a stopped or crashed upload left behind.
func (d *daemon) sweepGuestPartials() {
	entries, err := os.ReadDir(filepath.Join(d.dir, ".partial"))
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "guest-") {
			_ = d.root.Remove(filepath.Join(".partial", e.Name()))
		}
	}
}

// guestPreview makes a tiny copy of a picture to show next to its name.
func guestPreview(path string) []byte {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > guestPreviewMax {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, guestPreviewMax))
	if err != nil {
		return nil
	}
	pictureDecodeMu.Lock()
	defer pictureDecodeMu.Unlock()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > pictureMaxDim || cfg.Height > pictureMaxDim || int64(cfg.Width)*int64(cfg.Height) > pictureMaxPixels {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	small := scaleDownLongSide(img, 128)
	if format == "jpeg" {
		if o := jpegOrientation(raw); o != 1 {
			small = applyOrientation(small, o)
		}
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, small, &jpeg.Options{Quality: 70}) != nil {
		return nil
	}
	return out.Bytes()
}

// ---- receiving ----

type guestReceiver struct{ d *daemon }

// guestBatch is one set of files a phone asked to send. Its notice in
// d.incomingApprovals, guarded by daemon.mu, says where it stands: pending,
// approved, or gone once declined.
type guestBatch struct {
	d        *daemon
	key      string // transfer key of the notice
	pin, job string // stand in for a certificate and a job: both random
	noticeID string
	sender   string
	names    []string
	sizes    []int64
}

func (g guestReceiver) Offer(phone string, files []guest.File) (guest.Batch, error) {
	d := g.d
	if !receivePublicationAvailable() {
		return nil, errors.New("receiving is unavailable")
	}
	b := &guestBatch{d: d, pin: random(), job: random()}
	b.key, b.noticeID = b.pin+"-"+b.job+"-0", random()
	var total int64
	for _, f := range files {
		b.names = append(b.names, sendableName(f.Name))
		b.sizes = append(b.sizes, f.Size)
		total += f.Size
	}
	manifest, err := json.Marshal(files)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sweepIncomingApprovalsLocked(time.Now())
	if d.inboxFullLocked(len(files), "") || len(d.incomingApprovals) >= incomingNoticeLimit {
		return nil, errors.New("inbox full")
	}
	// Never borrow the name of a device that is paired.
	b.sender = phone
	if _, taken := d.data.Peers[b.sender]; taken {
		b.sender += " (browser)"
	}
	if d.incomingApprovals == nil {
		d.incomingApprovals = map[string]incomingNotice{}
	}
	if d.guest.asks == nil {
		d.guest.asks = map[string]*guestBatch{}
	}
	d.guest.asks[b.key] = b
	d.incomingApprovals[b.key] = incomingNotice{
		ID: b.noticeID, Peer: b.sender, Fingerprint: b.pin, TransferKey: b.key, Name: b.names[0], Kind: "file",
		Digest: fingerprint(manifest), Size: b.sizes[0], ConflictPolicy: "rename",
		ReceivingDirectory: d.data.Config.Receiving.DefaultDir, Files: len(files), Bytes: total,
		State: "pending", Expires: time.Now().Add(incomingNoticeTTL),
	}
	d.wakeHome()
	return b, nil
}

// noticeLocked is the batch's own question, while it still stands. Changing
// who may send drops every question, this one included.
func (b *guestBatch) noticeLocked() (incomingNotice, bool) {
	n, ok := b.d.incomingApprovals[b.key]
	return n, ok && n.ID == b.noticeID && time.Now().Before(n.Expires)
}

func (b *guestBatch) State() string {
	b.d.mu.Lock()
	defer b.d.mu.Unlock()
	n, ok := b.noticeLocked()
	switch {
	case !ok:
		return "declined"
	case n.State == "approved":
		return "accepted"
	}
	return "waiting"
}

func (b *guestBatch) Close() {
	b.d.mu.Lock()
	defer b.d.mu.Unlock()
	if n, ok := b.d.incomingApprovals[b.key]; ok && n.ID == b.noticeID {
		delete(b.d.incomingApprovals, b.key)
	}
	delete(b.d.guest.asks, b.key)
	b.d.wakeHome()
}

// guestOwnsNoticeLocked keeps a question from the page until it expires. Its
// sender is not a paired device, so the usual sweep would remove it.
func (d *daemon) guestOwnsNoticeLocked(key string, now time.Time) bool {
	n, ok := d.incomingApprovals[key]
	b := d.guest.asks[key]
	return ok && b != nil && n.ID == b.noticeID && now.Before(n.Expires)
}

// guestDecideLocked answers Accept or Decline for a question from the page.
func (d *daemon) guestDecideLocked(w http.ResponseWriter, id, action string) bool {
	for key, b := range d.guest.asks {
		if b.noticeID != id {
			continue
		}
		n, ok := b.noticeLocked()
		if !ok || action == "approve" && n.State != "pending" {
			return false // the usual "stale" answer
		}
		if action == "approve" {
			n.State, n.Expires = "approved", time.Now().Add(incomingApprovalTTL)
			d.incomingApprovals[key] = n
		} else {
			n.State = "declined"
			delete(d.incomingApprovals, key)
		}
		d.wakeHome()
		emit(w, struct {
			ID    string `json:"id"`
			State string `json:"state"`
		}{id, n.State})
		return true
	}
	return false
}

func (b *guestBatch) allowedLocked() bool {
	n, ok := b.noticeLocked()
	return ok && n.State == "approved"
}

// guestSink stages one file privately and publishes it only when all of it
// arrived and was checked, never over an existing file.
type guestSink struct {
	b    *guestBatch
	file int
	temp string
	f    *os.File
	sum  hash.Hash
	n    int64
}

func (b *guestBatch) Create(file int) (guest.Sink, error) {
	b.d.mu.Lock()
	allowed := b.allowedLocked()
	b.d.mu.Unlock()
	if !allowed || file < 0 || file >= len(b.sizes) {
		return nil, errors.New("not accepted")
	}
	temp := filepath.Join(".partial", "guest-"+b.job+"-"+strconv.Itoa(file))
	f, err := b.d.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	return &guestSink{b: b, file: file, temp: temp, f: f, sum: sha256.New()}, nil
}

func (s *guestSink) Write(p []byte) (int, error) {
	d := s.b.d
	d.mu.Lock()
	allowed := s.b.allowedLocked()
	if allowed { // a long upload keeps its acceptance while it moves
		n := d.incomingApprovals[s.b.key]
		n.Expires = time.Now().Add(incomingApprovalTTL)
		d.incomingApprovals[s.b.key] = n
	}
	d.mu.Unlock()
	if !allowed {
		return 0, errors.New("not accepted")
	}
	if s.n+int64(len(p)) > s.b.sizes[s.file] {
		return 0, errors.New("more than was shown")
	}
	n, err := s.f.Write(p)
	s.sum.Write(p[:n])
	s.n += int64(n)
	return n, err
}

func (s *guestSink) Abort() {
	_ = s.f.Close()
	_ = s.b.d.root.Remove(s.temp)
}

func (s *guestSink) Commit() error {
	d, b := s.b.d, s.b
	total := b.sizes[s.file]
	defer s.Abort() // whatever is left of the staged copy
	if s.n != total {
		return errors.New("incomplete file")
	}
	sum := s.sum.Sum(nil)
	name, id := b.names[s.file], b.job+"-"+strconv.Itoa(s.file)
	transferKey := b.pin + "-" + id
	settings := d.snapshotReceiveSettings("", b.pin)
	settings.conflictPolicy = "rename" // a phone never replaces a file here
	dst, err := openReceiveDestination(d, settings, "file", b.pin, id, b.job, name, "")
	if err != nil {
		return err
	}
	defer dst.close()
	info, err := stagedDescriptorInfo(d.root, s.temp, s.f)
	if err != nil || info.Size() != total {
		return errors.New("staged file changed")
	}
	if err = applyStagedMetadata(&d.flush, d.root, s.temp, s.f, receiveMetadata{}, settings); err != nil {
		return err
	}
	publish := s.temp
	if dst.external {
		if err = ensureDestParent(dst.root, dst.targetRel); err != nil {
			return err
		}
		publish = joinRel(filepath.Dir(dst.targetRel), ".device-share-"+random())
		if linkAcross(d.root, s.temp, dst.root, publish) != nil {
			if err = copyStagedToExternal(&d.flush, s.f, dst.root, publish, sum, total, receiveMetadata{}, settings); err != nil {
				return err
			}
		}
		defer func() { _ = dst.root.Remove(publish) }()
	}
	if err = s.f.Close(); err != nil {
		return err
	}

	placed := d.flush.place()
	d.mu.Lock()
	unlock := sync.OnceFunc(func() { d.mu.Unlock(); placed() })
	defer unlock()
	if !b.allowedLocked() || d.inboxFullLocked(1, transferKey) {
		return errors.New("not accepted")
	}
	if !dst.external {
		if err = ensureDestParent(d.root, dst.targetRel); err != nil {
			return err
		}
	}
	outcome, err := publishReceived(dst.root, publish, dst.targetRel, settings.conflictPolicy, sum, total)
	if err != nil {
		return err
	}
	item := Item{TransferKey: transferKey, Digest: hex.EncodeToString(sum), Name: name, Path: dst.itemPath(outcome.storedRel), Kind: "file", Size: total, Sender: b.sender, Received: time.Now()}
	if err = d.appendReceiptLocked(item); err != nil {
		_ = dst.root.Remove(outcome.storedRel)
		return err
	}
	d.wakeHome()
	unlock()
	return d.flushPlaced(&d.flush, dst.root, outcome.storedRel)
}
