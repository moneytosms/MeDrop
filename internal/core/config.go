package core

import (
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxPerPeerReceiving = 256

// ReceivingSettings is the shared control API shape for receiver behaviour.
type ReceivingSettings struct {
	ConflictPolicy      string `json:"conflict_policy"`
	RequireApproval     bool   `json:"require_approval"`
	DefaultDir          string `json:"default_dir"`
	PreserveTimes       bool   `json:"preserve_times"`
	PreservePermissions bool   `json:"preserve_permissions"`
}

// PeerReceiving configures a receiving directory override for one paired peer.
type PeerReceiving struct {
	ReceivingDir    string `json:"receiving_dir"`
	PeerFingerprint string `json:"peer_fingerprint,omitempty"`
}

// DaemonConfig is returned by GET /v1/config and persisted in the store.
type DaemonConfig struct {
	Clipboard            ClipboardSettings             `json:"clipboard"`
	Receiving            ReceivingSettings             `json:"receiving"`
	PerPeer              map[string]PeerReceiving      `json:"per_peer"`
	IncomingPeerPolicies map[string]IncomingPeerPolicy `json:"incoming_peer_policies,omitempty"`
	Listening            ListeningSettings             `json:"listening,omitzero"`
	Visibility           string                        `json:"visibility,omitempty"`
	SelfName             string                        `json:"self_name,omitempty"`
	SelfKind             string                        `json:"self_kind,omitempty"` // chosen at setup; see kind.go
	SetupSkipped         bool                          `json:"setup_skipped,omitempty"`
	PictureSharingOff    bool                          `json:"picture_sharing_off,omitempty"`
	SelfPictures         selfPictures                  `json:"self_pictures,omitzero"`
}

func defaultDaemonConfig() DaemonConfig {
	var c DaemonConfig
	normalizeConfig(&c)
	return c
}

func normalizeConfig(c *DaemonConfig) {
	normalizeClipboardConfig(&c.Clipboard)
	if c.Receiving.ConflictPolicy == "" {
		c.Receiving.ConflictPolicy = "reject"
	}
	if c.PerPeer == nil {
		c.PerPeer = map[string]PeerReceiving{}
	}
}

func cloneConfig(c DaemonConfig) DaemonConfig {
	out := c
	out.PerPeer = make(map[string]PeerReceiving, len(c.PerPeer))
	out.IncomingPeerPolicies = maps.Clone(c.IncomingPeerPolicies)
	out.Clipboard.ExcludedApps = slices.Clone(c.Clipboard.ExcludedApps)
	for name, value := range c.PerPeer {
		out.PerPeer[name] = value
	}
	return out
}

func validConflictPolicy(policy string) bool {
	switch policy {
	case "reject", "rename", "skip", "replace", "compare":
		return true
	}
	return false
}

func validConfigPeerName(name string) error {
	if name == "" || len(name) > 100 || !utf8.ValidString(name) {
		return errors.New("invalid peer name")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return errors.New("invalid peer name")
		}
	}
	return nil
}

func validReceivingFingerprint(pin string) bool {
	if len(pin) != 64 || pin != strings.ToLower(pin) {
		return false
	}
	_, err := hex.DecodeString(pin)
	return err == nil
}

func validStoredDirValue(p string) error {
	if !filepath.IsAbs(p) || len(p) > 4096 || strings.ContainsRune(p, 0) {
		return errors.New("receiving directory must be an absolute path")
	}
	if filepath.Clean(p) != p {
		return errors.New("receiving directory must be a clean path")
	}
	if filepath.Dir(p) == p {
		return errors.New("filesystem root is not a valid receiving directory")
	}
	return nil
}

func validateStoredConfig(c DaemonConfig) error {
	if !validConflictPolicy(c.Receiving.ConflictPolicy) {
		return errors.New("invalid conflict policy")
	}
	if c.Receiving.DefaultDir != "" {
		if err := validStoredDirValue(c.Receiving.DefaultDir); err != nil {
			return err
		}
	}
	if len(c.PerPeer) > maxPerPeerReceiving {
		return errors.New("too many per-peer receiving entries")
	}
	for name, entry := range c.PerPeer {
		if err := validConfigPeerName(name); err != nil {
			return err
		}
		if entry.PeerFingerprint != "" && !validReceivingFingerprint(entry.PeerFingerprint) {
			return errors.New("invalid receiving peer fingerprint")
		}
		if entry.ReceivingDir != "" {
			if err := validStoredDirValue(entry.ReceivingDir); err != nil {
				return err
			}
		}
	}
	if len(c.IncomingPeerPolicies) > incomingPeerPolicyLimit {
		return errors.New("too many incoming peer policies")
	}
	for name, policy := range c.IncomingPeerPolicies {
		if validConfigPeerName(name) != nil || !validReceivingFingerprint(policy.Fingerprint) || (policy.Mode != "manual" && policy.Mode != "automatic") {
			return errors.New("invalid stored incoming peer policy")
		}
	}
	if c.Visibility != "" && !validVisibilityMode(c.Visibility) {
		return errors.New("invalid stored visibility mode")
	}
	if c.SelfName != "" {
		if _, err := validateSelfName(c.SelfName); err != nil {
			return errors.New("invalid stored self name")
		}
	}
	if c.SelfPictures.Wallpaper != "" && !validPictureVersion(c.SelfPictures.Wallpaper) {
		return errors.New("invalid stored wallpaper version")
	}
	if c.SelfPictures.Chosen != "" && !validPictureVersion(c.SelfPictures.Chosen) {
		return errors.New("invalid stored picture version")
	}
	if c.SelfKind != "" && !validKind(c.SelfKind) {
		return errors.New("invalid stored device kind")
	}
	return validateClipboardConfig(c.Clipboard)
}

func canonicalStateDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return filepath.Clean(dir)
	}
	if canon, err := filepath.EvalSymlinks(abs); err == nil {
		return canon
	}
	return abs
}

func pathWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// validateReceivingDir requires an existing, real (no symlink components)
// directory outside the daemon state tree and returns its clean absolute path.
func validateReceivingDir(input, stateDir string) (string, error) {
	if input == "" || len(input) > 4096 || strings.ContainsRune(input, 0) {
		return "", errors.New("invalid receiving directory")
	}
	if !filepath.IsAbs(input) {
		return "", errors.New("receiving directory must be absolute")
	}
	clean := filepath.Clean(input)
	if filepath.Dir(clean) == clean {
		return "", errors.New("filesystem root is not a valid receiving directory")
	}
	if canon, err := filepath.EvalSymlinks(clean); err != nil || canon != clean {
		return "", errors.New("receiving directory must exist and contain no symlink components")
	}
	info, err := os.Lstat(clean)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("receiving directory must be a real directory")
	}
	state := canonicalStateDir(stateDir)
	if pathWithin(clean, state) || pathWithin(state, clean) {
		return "", errors.New("receiving directory overlaps daemon state")
	}
	return clean, nil
}

type configReceivingPatch struct {
	ConflictPolicy      *string `json:"conflict_policy"`
	RequireApproval     *bool   `json:"require_approval"`
	DefaultDir          *string `json:"default_dir"`
	PreserveTimes       *bool   `json:"preserve_times"`
	PreservePermissions *bool   `json:"preserve_permissions"`
}

type configPerPeerPatch struct {
	ReceivingDir            *string `json:"receiving_dir"`
	ExpectedPeerFingerprint *string `json:"expected_peer_fingerprint"`
	ExpectedReceivingDir    *string `json:"expected_receiving_dir"`
}

type configPatch struct {
	Clipboard *clipboardConfigPatch         `json:"clipboard"`
	Receiving *configReceivingPatch         `json:"receiving"`
	PerPeer   map[string]configPerPeerPatch `json:"per_peer"`
}

func (d *daemon) controlConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		d.mu.Lock()
		cfg := cloneConfig(d.data.Config)
		d.mu.Unlock()
		normalizeConfig(&cfg)
		emit(w, cfg)
	case http.MethodPost:
		var patch configPatch
		if !decode(w, r, &patch) {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		old := cloneConfig(d.data.Config)
		normalizeConfig(&old)
		next := cloneConfig(old)
		if patch.Clipboard != nil {
			patch.Clipboard.apply(&next.Clipboard)
		}
		if patch.Receiving != nil {
			if patch.Receiving.RequireApproval != nil {
				next.Receiving.RequireApproval = *patch.Receiving.RequireApproval
			}
			if patch.Receiving.ConflictPolicy != nil {
				if !validConflictPolicy(*patch.Receiving.ConflictPolicy) {
					http.Error(w, "invalid conflict policy", http.StatusBadRequest)
					return
				}
				next.Receiving.ConflictPolicy = *patch.Receiving.ConflictPolicy
			}
			if patch.Receiving.DefaultDir != nil {
				raw := *patch.Receiving.DefaultDir
				if raw == "" {
					next.Receiving.DefaultDir = ""
				} else {
					dir, err := validateReceivingDir(raw, d.dir)
					if err != nil {
						http.Error(w, err.Error(), http.StatusBadRequest)
						return
					}
					next.Receiving.DefaultDir = dir
				}
			}
			if patch.Receiving.PreserveTimes != nil {
				next.Receiving.PreserveTimes = *patch.Receiving.PreserveTimes
			}
			if patch.Receiving.PreservePermissions != nil {
				next.Receiving.PreservePermissions = *patch.Receiving.PreservePermissions
			}
		}
		for name, entry := range patch.PerPeer {
			if err := validConfigPeerName(name); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			previous := old.PerPeer[name]
			guarded := entry.ExpectedPeerFingerprint != nil || entry.ExpectedReceivingDir != nil
			var pin string
			if guarded {
				if entry.ExpectedPeerFingerprint == nil || entry.ExpectedReceivingDir == nil || entry.ReceivingDir == nil {
					http.Error(w, "guarded folder update requires fingerprint, previous folder, and new folder", http.StatusBadRequest)
					return
				}
				pin = strings.ToLower(*entry.ExpectedPeerFingerprint)
				expectedDir := *entry.ExpectedReceivingDir
				if !validReceivingFingerprint(pin) || expectedDir != "" && validStoredDirValue(expectedDir) != nil {
					http.Error(w, "invalid receiving folder preconditions", http.StatusBadRequest)
					return
				}
				peer, paired := d.data.Peers[name]
				if !paired || peer.Fingerprint != pin || previous.ReceivingDir != expectedDir ||
					previous.PeerFingerprint != "" && previous.PeerFingerprint != pin {
					http.Error(w, "receiving peer or folder changed; reload before editing", http.StatusConflict)
					return
				}
			}
			if entry.ReceivingDir == nil {
				continue
			}
			if !guarded && previous.PeerFingerprint != "" {
				http.Error(w, "use a guarded update for this receiving folder", http.StatusConflict)
				return
			}
			raw := *entry.ReceivingDir
			if raw == "" {
				delete(next.PerPeer, name)
				continue
			}
			if _, exists := next.PerPeer[name]; !exists && len(next.PerPeer) >= maxPerPeerReceiving {
				http.Error(w, "too many per-peer receiving directories", http.StatusBadRequest)
				return
			}
			dir, err := validateReceivingDir(raw, d.dir)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			next.PerPeer[name] = PeerReceiving{ReceivingDir: dir, PeerFingerprint: pin}
		}
		if err := validateStoredConfig(next); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		d.data.Config = next
		var droppedPictures map[string]Peer
		if old.Receiving.RequireApproval != next.Receiving.RequireApproval {
			droppedPictures = d.clearUnownedRemotePicturesLocked()
		}
		if err := d.save(); err != nil {
			d.data.Config = old
			for name, p := range droppedPictures {
				d.data.Peers[name] = p
			}
			http.Error(w, "could not save config", http.StatusInternalServerError)
			return
		}
		d.finishDroppedRemotePictures(droppedPictures)
		d.invalidateClipboardAutoLocked(old.Clipboard)
		if old.Receiving != next.Receiving || !maps.Equal(old.PerPeer, next.PerPeer) {
			d.invalidateIncomingApprovalsLocked()
		}
		emit(w, next)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
