//go:build android || (linux && metadata_android_publish)

package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Android app SELinux policy prohibits hard links, including in private
// app data. Do not emulate replacement via an unsafe check-then-rename or
// the old best-effort hard-link backup. Existing targets remain untouched.
const receiveReplaceSupported = false

func androidPublicationAPIAvailable(api int, hasPublicSymbol bool) bool {
	return api >= 30 && hasPublicSymbol
}

func receivePublicationAvailable() bool {
	return platformReceivePublicationAvailable()
}

type receiveNoReplaceFunc func(oldDir *os.File, oldName string, newDir *os.File, newName string) error

func openReceivePublishParent(root *os.Root, rel string) (*os.File, os.FileInfo, string, error) {
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || !safeName(filepath.Base(rel)) {
		return nil, nil, "", errors.New("unsafe publication path")
	}
	parent := filepath.Dir(rel)
	current := ""
	if parent != "." {
		for _, component := range strings.Split(parent, string(filepath.Separator)) {
			if !safeName(component) {
				return nil, nil, "", errors.New("unsafe publication parent")
			}
			current = filepath.Join(current, component)
			info, err := root.Lstat(current)
			if err != nil || !info.IsDir() {
				return nil, nil, "", errors.New("publication parent is not a real directory")
			}
		}
	}
	expected, err := root.Lstat(parent)
	if err != nil || !expected.IsDir() {
		return nil, nil, "", errors.New("publication parent unavailable")
	}
	f, err := root.Open(parent)
	if err != nil {
		return nil, nil, "", err
	}
	info, err := f.Stat()
	latest, pathErr := root.Lstat(parent)
	if err != nil || pathErr != nil || !info.IsDir() || !latest.IsDir() || !os.SameFile(expected, info) || !os.SameFile(info, latest) {
		f.Close()
		return nil, nil, "", errors.New("publication parent changed")
	}
	return f, info, filepath.Base(rel), nil
}

func sameReceiveParent(root *os.Root, rel string, expected os.FileInfo) bool {
	latest, err := root.Lstat(filepath.Dir(rel))
	return err == nil && latest.IsDir() && os.SameFile(latest, expected)
}

func renameReceiveAbsent(root *os.Root, oldRel, newRel string, rename receiveNoReplaceFunc) error {
	if rename == nil {
		return errors.New("atomic publication unavailable")
	}
	// Both pathnames must be rooted and confined to stable parent
	// descriptors. The kernel rename operation receives only basenames.
	oldParent, oldParentInfo, oldName, err := openReceivePublishParent(root, oldRel)
	if err != nil {
		return err
	}
	defer oldParent.Close()
	newParent, newParentInfo, newName, err := openReceivePublishParent(root, newRel)
	if err != nil {
		return err
	}
	defer newParent.Close()
	expected, err := root.Lstat(oldRel)
	if err != nil || !expected.Mode().IsRegular() {
		return errors.New("publication source must be a regular file")
	}
	if !sameReceiveParent(root, oldRel, oldParentInfo) || !sameReceiveParent(root, newRel, newParentInfo) || !stagedPathMatches(root, oldRel, expected) {
		return errors.New("publication path changed")
	}
	// No fallback to Link, ordinary Rename, or create/copy: the destination
	// must become visible atomically without replacing any existing name.
	if err := rename(oldParent, oldName, newParent, newName); err != nil {
		return err
	}
	// The state directory is private and the caller holds the active
	// transfer lock. These checks detect substitution, not an absolute
	// lock against arbitrary same-user external filesystem writers.
	if !sameReceiveParent(root, newRel, newParentInfo) || !stagedPathMatches(root, newRel, expected) {
		return errors.New("published file identity changed")
	}
	return nil
}

func publishReceiveAbsent(root *os.Root, oldRel, newRel string) error {
	if !receivePublicationAvailable() {
		return errors.New("atomic publication requires Android 11 or later")
	}
	return renameReceiveAbsent(root, oldRel, newRel, platformReceiveRenameAbsent)
}
