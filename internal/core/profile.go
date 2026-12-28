package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/discovery"
)

const (
	maxDeviceLabelBytes    = 63
	peerProfilePath        = "/peer/v1/profile"
	peerProfilePicturePath = "/peer/v1/profile/picture"
	profileRefreshInterval = 15 * time.Second
	profileMaxBodyBytes    = 4 << 10
)

type peerProfile struct {
	Name    string `json:"name"`
	Device  string `json:"device,omitempty"` // older versions read only this
	Kind    string `json:"kind,omitempty"`
	OS      string `json:"os,omitempty"`
	Picture string `json:"picture"`
	// Addresses on this Wi-Fi, for a paired device that knows a slower way here.
	Addresses []string `json:"addresses,omitempty"`
}

func (d *daemon) findPeerByFingerprintLocked(pin string) (string, Peer, bool) {
	for name, p := range d.data.Peers {
		if p.Fingerprint == pin {
			return name, p, true
		}
	}
	return "", Peer{}, false
}

func sanitizeOS(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > 24 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return ""
		}
	}
	return s
}

func (d *daemon) clearUnownedRemotePicturesLocked() map[string]Peer {
	var old map[string]Peer
	for name, p := range d.data.Peers {
		if p.RemotePicture == "" || !d.requiresIncomingApprovalLocked(name, p.Fingerprint) {
			continue
		}
		if old == nil {
			old = map[string]Peer{}
		}
		old[name] = p
		p.RemotePicture = ""
		d.data.Peers[name] = p
	}
	return old
}

func (d *daemon) finishDroppedRemotePictures(dropped map[string]Peer) {
	if len(dropped) == 0 {
		return
	}
	d.live.mu.Lock()
	for _, p := range dropped {
		delete(d.live.remotePicSeen, p.Fingerprint)
	}
	d.live.mu.Unlock()
	for _, p := range dropped {
		d.removePictureFile(p.Fingerprint + "-remote.jpg")
	}
}

func (d *daemon) receiveProfile(w http.ResponseWriter, r *http.Request, pin string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet || r.URL.ForceQuery || r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		http.NotFound(w, r)
		return
	}
	d.mu.Lock()
	_, p, ok := d.findPeerByFingerprintLocked(pin)
	_, blocked := d.data.BlockedPeers[pin]
	if !ok || blocked {
		d.mu.Unlock()
		http.Error(w, "not paired", http.StatusForbidden)
		return
	}
	mine := !d.requiresIncomingApprovalLocked(p.Name, pin)
	shared := !d.data.Config.PictureSharingOff
	pic := ""
	if mine && shared {
		pic = d.data.Config.SelfPictures.active()
	}
	prof := peerProfile{
		Name:    d.selfLabelLocked(),
		Device:  ownDevice(),
		Kind:    d.data.Config.SelfKind,
		OS:      runtime.GOOS,
		Picture: pic,
	}
	d.mu.Unlock()
	prof.Addresses = lanOnly(d.peerAddresses())
	emit(w, prof)
}

func (d *daemon) receiveProfilePicture(w http.ResponseWriter, r *http.Request, pin string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet || r.URL.ForceQuery || r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		http.NotFound(w, r)
		return
	}
	d.mu.Lock()
	_, p, ok := d.findPeerByFingerprintLocked(pin)
	_, blocked := d.data.BlockedPeers[pin]
	if !ok || blocked {
		d.mu.Unlock()
		http.Error(w, "not paired", http.StatusForbidden)
		return
	}
	if d.requiresIncomingApprovalLocked(p.Name, pin) || d.data.Config.PictureSharingOff {
		d.mu.Unlock()
		http.Error(w, "picture not shared", http.StatusForbidden)
		return
	}
	file := d.data.Config.SelfPictures.activeFile()
	ver := d.data.Config.SelfPictures.active()
	d.mu.Unlock()
	if file == "" {
		http.Error(w, "no picture", http.StatusNotFound)
		return
	}
	data, err := d.readPictureFile(file)
	if err != nil {
		http.Error(w, "no picture", http.StatusNotFound)
		return
	}
	writePictureResponse(w, data, ver)
}

func (d *daemon) maybeFetchProfile(pin, route string, becameReady bool) {
	if route == "" || d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	now := time.Now()
	d.live.mu.Lock()
	if d.live.profileBusy[pin] {
		d.live.mu.Unlock()
		return
	}
	lastAt := d.live.profileAt[pin]
	missing := d.live.profileMissing[pin]
	wait := profileRefreshInterval
	if missing {
		wait = peekRetry
	}
	if !lastAt.IsZero() && now.Sub(lastAt) < wait && (!becameReady || missing) {
		d.live.mu.Unlock()
		return
	}
	if d.live.profileBusy == nil {
		d.live.profileBusy = map[string]bool{}
	}
	if d.live.profileAt == nil {
		d.live.profileAt = map[string]time.Time{}
	}
	d.live.profileBusy[pin] = true
	d.live.profileAt[pin] = now
	d.live.mu.Unlock()

	d.background.Go(func() {
		defer func() {
			d.live.mu.Lock()
			delete(d.live.profileBusy, pin)
			d.live.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(d.runCtx, 10*time.Second)
		defer cancel()
		d.fetchPeerProfile(ctx, pin, route)
	})
}

func (d *daemon) fetchPeerProfile(ctx context.Context, pin, route string) {
	if !permittedProbeEndpoint(route) {
		return
	}
	c, tr := d.clipboardPeerClient(pin)
	defer tr.CloseIdleConnections()
	dial := d.dialRoute(pin, 2*time.Second)
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, "tcp", route) }
	tr.MaxResponseHeaderBytes = 4 << 10
	tr.DisableCompression = true
	tr.ResponseHeaderTimeout = 3 * time.Second
	tr.TLSHandshakeTimeout = 3 * time.Second
	c.Timeout = 8 * time.Second

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerURL(route, peerProfilePath), nil)
	if err != nil {
		return
	}
	res, err := c.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		// Older MeDrop: remember not to retry for peekRetry.
		d.live.mu.Lock()
		if d.live.profileMissing == nil {
			d.live.profileMissing = map[string]bool{}
		}
		d.live.profileMissing[pin] = true
		d.live.mu.Unlock()
		return
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "" {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, profileMaxBodyBytes+1))
	if err != nil || len(raw) > profileMaxBodyBytes {
		return
	}
	var prof peerProfile
	if json.Unmarshal(raw, &prof) != nil {
		return
	}
	d.maybeMeetRemote(ctx, pin, route)
	d.live.mu.Lock()
	delete(d.live.profileMissing, pin)
	if d.live.near == nil {
		d.live.near = map[string][]string{}
	}
	d.live.near[pin] = lanOnly(prof.Addresses)
	prevSeen := d.live.remotePicSeen[pin]
	d.live.mu.Unlock()

	remoteName := ""
	if prof.Name != "" {
		remoteName = discovery.DisplayLabel(prof.Name)
	}
	device := deviceKind(prof.Device)
	kind := ""
	if validKind(prof.Kind) {
		kind = prof.Kind
	}
	osName := sanitizeOS(prof.OS)
	picVer := ""
	if validPictureVersion(prof.Picture) {
		picVer = prof.Picture
	}

	d.mu.Lock()
	_, current, ok := d.findPeerByFingerprintLocked(pin)
	if !ok {
		d.mu.Unlock()
		return
	}
	mine := !d.requiresIncomingApprovalLocked(current.Name, pin)
	haveRemotePic := current.RemotePicture != ""
	d.mu.Unlock()

	needFetchPic := mine && picVer != "" && (picVer != prevSeen || !haveRemotePic)
	var newPicVer string
	var fetchedPic bool
	dropPic := !mine || picVer == ""

	if needFetchPic {
		picReq, err := http.NewRequestWithContext(ctx, http.MethodGet, peerURL(route, peerProfilePicturePath), nil)
		if err != nil {
			return
		}
		picRes, err := c.Do(picReq)
		if err != nil {
			return
		}
		if picRes.StatusCode == http.StatusForbidden || picRes.StatusCode == http.StatusNotFound {
			picRes.Body.Close()
			dropPic = true
		} else if picRes.StatusCode == http.StatusOK && picRes.Header.Get("Content-Encoding") == "" {
			picRaw, readErr := io.ReadAll(io.LimitReader(picRes.Body, pictureMaxInputBytes+1))
			picRes.Body.Close()
			if readErr == nil && len(picRaw) <= pictureMaxInputBytes {
				if reencoded, ver, procErr := processPicture(picRaw); procErr == nil {
					if err := d.writePictureFile(pin+"-remote.jpg", reencoded); err == nil {
						newPicVer = ver
						fetchedPic = true
					}
				}
			}
		} else {
			picRes.Body.Close()
		}
	}

	d.mu.Lock()
	name, p, ok := d.findPeerByFingerprintLocked(pin)
	if !ok {
		d.mu.Unlock()
		if fetchedPic {
			d.removePictureFile(pin + "-remote.jpg")
		}
		return
	}
	mine = !d.requiresIncomingApprovalLocked(name, pin)
	old := p
	changed := false
	if remoteName != "" && p.RemoteName != remoteName {
		p.RemoteName = remoteName
		changed = true
	}
	if device != "" && p.Device != device {
		p.Device = device
		changed = true
	}
	if p.Kind != kind {
		p.Kind = kind
		changed = true
	}
	if osName != "" && p.OS != osName {
		p.OS = osName
		changed = true
	}
	removeFile := false
	if !mine || dropPic {
		if p.RemotePicture != "" {
			p.RemotePicture = ""
			changed = true
		}
		removeFile = true
	} else if fetchedPic && p.RemotePicture != newPicVer {
		p.RemotePicture = newPicVer
		changed = true
	}
	if changed {
		d.data.Peers[name] = p
		if err := d.save(); err != nil {
			d.data.Peers[name] = old
			d.mu.Unlock()
			return
		}
	}
	d.mu.Unlock()

	d.live.mu.Lock()
	if removeFile {
		delete(d.live.remotePicSeen, pin)
	} else if fetchedPic {
		if d.live.remotePicSeen == nil {
			d.live.remotePicSeen = map[string]string{}
		}
		d.live.remotePicSeen[pin] = picVer
	}
	d.live.mu.Unlock()
	if removeFile {
		d.removePictureFile(pin + "-remote.jpg")
	}
}

func (d *daemon) selfLabel() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.selfLabelLocked()
}

func (d *daemon) selfLabelLocked() string {
	if d.data.Config.SelfName != "" {
		return d.data.Config.SelfName
	}
	if d.label != "" {
		return d.label
	}
	return d.defaultLabel
}

func peerDisplayLabel(p Peer, mine bool) string {
	if p.Label != "" {
		return p.Label
	}
	if mine && p.RemoteName != "" {
		return p.RemoteName
	}
	return p.Name
}

func validateSelfName(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if !utf8.ValidString(raw) {
		return "", errors.New("invalid name")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", errors.New("invalid name")
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxDeviceLabelBytes {
		return "", errors.New("invalid name")
	}
	cleaned := discovery.DisplayLabel(trimmed)
	if cleaned == "" || len(cleaned) > maxDeviceLabelBytes {
		return "", errors.New("invalid name")
	}
	if cleaned == "Device" && !strings.EqualFold(trimmed, "device") {
		return "", errors.New("invalid name")
	}
	return cleaned, nil
}

func validatePeerLabel(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if !utf8.ValidString(raw) {
		return "", errors.New("invalid label")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", errors.New("invalid label")
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxDeviceLabelBytes {
		return "", errors.New("invalid label")
	}
	return trimmed, nil
}

func (d *daemon) controlSelfName(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid name request", http.StatusBadRequest)
		return
	}
	var q struct {
		Name *string `json:"name"`
	}
	if !decode(w, r, &q) || q.Name == nil {
		if q.Name == nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
		}
		return
	}
	next, err := validateSelfName(*q.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	oldName := d.data.Config.SelfName
	oldLabel := d.label
	d.data.Config.SelfName = next
	if next != "" {
		d.label = next
	} else {
		d.label = d.defaultLabel
	}
	if err := d.save(); err != nil {
		d.data.Config.SelfName = oldName
		d.label = oldLabel
		d.mu.Unlock()
		http.Error(w, "could not save name", http.StatusInternalServerError)
		return
	}
	label := d.selfLabelLocked()
	d.mu.Unlock()
	d.auto.setLabel(d.runCtx, label)
	emit(w, struct {
		Name string `json:"name"`
	}{label})
}

func (d *daemon) controlPeerLabel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid label request", http.StatusBadRequest)
		return
	}
	var q struct {
		Peer        string  `json:"peer"`
		Fingerprint string  `json:"fingerprint"`
		Label       *string `json:"label"`
	}
	if !decode(w, r, &q) {
		return
	}
	if q.Label == nil || validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Fingerprint) {
		http.Error(w, "invalid label request", http.StatusBadRequest)
		return
	}
	label, err := validatePeerLabel(*q.Label)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.data.Peers[q.Peer]
	if !ok || p.Fingerprint != q.Fingerprint {
		http.Error(w, "paired device changed", http.StatusConflict)
		return
	}
	old := p
	p.Label = label
	d.data.Peers[q.Peer] = p
	if err := d.save(); err != nil {
		d.data.Peers[q.Peer] = old
		http.Error(w, "could not save label", http.StatusInternalServerError)
		return
	}
	mine := !d.requiresIncomingApprovalLocked(p.Name, p.Fingerprint)
	emit(w, struct {
		Peer        string `json:"peer"`
		Fingerprint string `json:"fingerprint"`
		Label       string `json:"label"`
	}{p.Name, p.Fingerprint, peerDisplayLabel(p, mine)})
}
