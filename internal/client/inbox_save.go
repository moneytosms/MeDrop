package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type InboxReceipt struct {
	Key    string `json:"transfer_key"`
	Path   string `json:"path"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
	Name   string `json:"name"`
	Sender string `json:"sender"`
}

func InboxReceipts(ctx context.Context, state string) ([]InboxReceipt, error) {
	raw, err := Call(ctx, state, "GET", "inbox", nil)
	if err != nil {
		return nil, err
	}
	var entries []InboxReceipt
	err = json.Unmarshal(raw, &entries)
	return entries, err
}

func SaveInbox(ctx context.Context, state, key, destination string, expected *InboxReceipt) (string, int64, error) {
	if key == "" {
		return "", 0, errors.New("use the complete transfer key from the inbox")
	}
	entries, err := InboxReceipts(ctx, state)
	if err != nil {
		return "", 0, err
	}
	for _, item := range entries {
		if item.Key != key {
			continue
		}
		if expected != nil && item != *expected {
			return "", 0, errors.New("inbox receipt changed; choose it again")
		}
		target, err := copyInboxReceipt(ctx, state, destination, item)
		return target, item.Size, err
	}
	return "", 0, errors.New("no matching transfer key; refresh the inbox")
}

func copyInboxReceipt(ctx context.Context, state, destination string, item InboxReceipt) (string, error) {
	if filepath.IsAbs(item.Path) {
		return "", errors.New("item is already in a configured receiving directory; Save As is only available for the managed inbox")
	}
	name, ok := strings.CutPrefix(filepath.FromSlash(item.Path), "inbox"+string(os.PathSeparator))
	if !ok || !filepath.IsLocal(name) || name == "." || filepath.Clean(name) != name || item.Size < 0 {
		return "", errors.New("invalid received item metadata")
	}
	expected, err := hex.DecodeString(item.Digest)
	if err != nil || len(expected) != sha256.Size {
		return "", errors.New("missing verified inbox digest")
	}
	stateRoot, err := os.OpenRoot(state)
	if err != nil {
		return "", err
	}
	defer stateRoot.Close()
	inbox, err := realChildDir(stateRoot, "inbox")
	if err != nil {
		return "", err
	}
	defer inbox.Close()
	info, err := inbox.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != item.Size {
		return "", errors.New("received file is unavailable or its size changed")
	}
	src, err := inbox.Open(name)
	if err != nil {
		return "", err
	}
	defer src.Close()
	actual, err := src.Stat()
	if err != nil || !os.SameFile(info, actual) || actual.Size() != item.Size {
		return "", errors.New("received file changed")
	}
	target, dst, err := openInboxSaveParent(destination)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	base := filepath.Base(target)
	if _, err = dst.Lstat(base); err == nil {
		return "", errors.New("destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	stage := ".device-share-" + rand.Text()
	f, err := dst.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer dst.Remove(stage)
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(src, item.Size))
	if err != nil {
		return "", err
	}
	var extra [1]byte
	more, end := src.Read(extra[:])
	if n != item.Size || more != 0 || end != io.EOF || !bytes.Equal(h.Sum(nil), expected) {
		return "", errors.New("received file failed verification")
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	// Publish only after hashing the copied file. A link never replaces a name
	// that appeared after the preflight check; do not fall back to an overwrite.
	if err = dst.Link(stage, base); err != nil {
		return "", fmt.Errorf("could not save without replacing existing files: %w", err)
	}
	return target, nil
}

func realChildDir(root *os.Root, name string) (*os.Root, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("parent must be a real directory, not a symlink")
	}
	next, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := next.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		next.Close()
		return nil, errors.New("parent directory changed while opening it")
	}
	return next, nil
}

func openInboxSaveParent(destination string) (string, *os.Root, error) {
	if destination == "" || os.IsPathSeparator(destination[len(destination)-1]) || filepath.Base(destination) == "." {
		return "", nil, errors.New("choose a new destination file, not a directory")
	}
	for _, part := range strings.FieldsFunc(destination, func(r rune) bool {
		return r < 128 && os.IsPathSeparator(byte(r))
	}) {
		if part == ".." {
			return "", nil, errors.New("destination must not traverse parent directories")
		}
	}
	target, err := filepath.Abs(destination)
	if err != nil {
		return "", nil, err
	}
	vol := filepath.VolumeName(target)
	base := filepath.Base(target)
	if (vol != "" && (len(vol) != 2 || vol[1] != ':')) || !filepath.IsLocal(base) || base == "." || base == ".." {
		return "", nil, errors.New("choose a local destination filename")
	}
	anchor := vol + string(os.PathSeparator)
	rel, err := filepath.Rel(anchor, filepath.Dir(target))
	if err != nil || !filepath.IsLocal(rel) {
		return "", nil, errors.New("invalid destination parent directory")
	}
	root, err := os.OpenRoot(anchor)
	if err != nil {
		return "", nil, err
	}
	if rel != "." {
		for _, part := range strings.Split(rel, string(os.PathSeparator)) {
			next, err := realChildDir(root, part)
			root.Close()
			if err != nil {
				return "", nil, err
			}
			root = next
		}
	}
	return target, root, nil
}
