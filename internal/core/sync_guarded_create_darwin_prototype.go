//go:build darwin && reviewedcreateprototype

package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Unrouted prototype. The staging root must be an existing daemon-owned,
// private directory on the same filesystem as the reviewed destination.
type darwinReviewedCreate struct {
	destination *os.File
	private     *os.File
	path        string
}

func openDarwinReviewedDir(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path {
		return nil, os.ErrInvalid
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW_ANY, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "reviewed directory descriptor"), nil
}

// os.File.Sync may fall back to weaker fsync on Darwin ENOTSUP.
func syncDarwinReviewedFD(f *os.File) error {
	for {
		_, err := unix.FcntlInt(f.Fd(), unix.F_FULLFSYNC, 0)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func newDarwinReviewedCreate(destination, private string) (*darwinReviewedCreate, error) {
	d, err := openDarwinReviewedDir(destination)
	if err != nil {
		return nil, err
	}
	p, err := openDarwinReviewedDir(private)
	if err != nil {
		d.Close()
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			p.Close()
			d.Close()
		}
	}()
	var ds, ps unix.Stat_t
	if err := unix.Fstat(int(d.Fd()), &ds); err != nil {
		return nil, err
	}
	if err := unix.Fstat(int(p.Fd()), &ps); err != nil {
		return nil, err
	}
	if ds.Dev != ps.Dev || ds.Ino == ps.Ino || ps.Uid != uint32(os.Geteuid()) || ps.Mode&0777 != 0700 ||
		under(destination, private) || under(private, destination) {
		return nil, errors.New("reviewed create requires isolated owner-only staging on the same volume")
	}
	// Verify directory flush support before accepting bytes; repeat after
	// publishing to confirm the namespace update. Unsupported stays disabled.
	if err := syncDarwinReviewedFD(d); err != nil {
		return nil, err
	}
	if err := syncDarwinReviewedFD(p); err != nil {
		return nil, err
	}
	ok = true
	return &darwinReviewedCreate{destination: d, private: p, path: destination}, nil
}

func (d *darwinReviewedCreate) close() {
	d.private.Close()
	d.destination.Close()
}

// beforePublish must revalidate the caller and grant in a future integration.
// The caller must keep that authority live through this entire operation.
func (d *darwinReviewedCreate) publish(ctx context.Context, name string, size int64, digest string, contents io.Reader, beforePublish func() bool) error {
	if !reviewCreateBasename(name) || size < 0 || size > syncCreateMaxBytes || !validReceivingFingerprint(digest) ||
		beforePublish == nil || ctx.Err() != nil {
		return os.ErrInvalid
	}
	dir, source := int(d.destination.Fd()), int(d.private.Fd())
	var existing unix.Stat_t
	if err := unix.Fstatat(dir, name, &existing, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return errors.New("destination absence not confirmed")
	}
	stageName := ".reviewed-create-" + random()
	fd, err := unix.Openat(source, stageName, unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_WRONLY|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	stage := os.NewFile(uintptr(fd), "private reviewed source")
	defer stage.Close()
	published := false
	defer func() {
		if !published {
			_ = unix.Unlinkat(source, stageName, 0)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(stage, h), io.LimitReader(contents, size+1))
	if err != nil || n != size || hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("reviewed bytes could not be verified")
	}
	if err := syncDarwinReviewedFD(stage); err != nil {
		return err
	}
	current, err := openDarwinReviewedDir(d.path)
	if err != nil {
		return err
	}
	defer current.Close()
	var held, reopened, file, named unix.Stat_t
	if unix.Fstat(dir, &held) != nil || unix.Fstat(int(current.Fd()), &reopened) != nil || held.Dev != reopened.Dev || held.Ino != reopened.Ino ||
		unix.Fstat(fd, &file) != nil || unix.Fstatat(source, stageName, &named, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		file.Dev != named.Dev || file.Ino != named.Ino || !beforePublish() || ctx.Err() != nil {
		return errors.New("reviewed directory, source or authority changed")
	}
	if err := unix.RenameatxNp(source, stageName, dir, name, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return err
		}
		return errGuardedCreatePublicationUnknown
	}
	published = true
	if syncDarwinReviewedFD(d.destination) != nil || syncDarwinReviewedFD(d.private) != nil {
		return errGuardedCreatePublicationUnknown
	}
	return nil
}
