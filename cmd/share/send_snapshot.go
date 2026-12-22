package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"deviceshare/internal/client"
)

const snapshotLimit int64 = 512 << 20

func sendSnapshot(ctx context.Context, state string, args []string, out io.Writer) error {
	if len(args) != 4 || args[0] != "--fingerprint" {
		return errors.New("usage: send --snapshot --fingerprint FULL_PIN PEER FILE (one regular file, up to 512 MiB)")
	}
	pin, peer, path := args[1], args[2], args[3]
	b, e := hex.DecodeString(pin)
	if e != nil || len(b) != 32 || strings.ToLower(pin) != pin || peer == "" {
		return errors.New("provide the paired device's exact full fingerprint")
	}
	before, e := os.Lstat(path)
	if e != nil || !before.Mode().IsRegular() || before.Size() > snapshotLimit {
		return errors.New("snapshot source must be a regular file up to 512 MiB")
	}
	f, e := os.Open(path)
	if e != nil {
		return errors.New("could not open snapshot source")
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(before, opened) || !opened.Mode().IsRegular() {
		return errors.New("snapshot source changed")
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, snapshotLimit+1))
	after, se := f.Stat()
	if e != nil || se != nil || n != opened.Size() || n > snapshotLimit || !after.ModTime().Equal(opened.ModTime()) || after.Size() != opened.Size() {
		return errors.New("snapshot source changed or could not be read")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return errors.New("could not rewind snapshot source")
	}
	digest := hex.EncodeToString(h.Sum(nil))
	raw, e := client.SendSnapshot(ctx, state, peer, filepath.Base(path), pin, digest, n, f)
	if e != nil {
		return errors.New("snapshot queue not confirmed; inspect queue before retrying")
	}
	var receipt struct {
		ID, Peer, Kind, Status string
		Pin                    string `json:"target_fingerprint"`
		Spooled                bool
		Files                  []struct {
			Name           string
			Size           int64
			ExpectedSHA256 string `json:"expected_sha256"`
		}
	}
	if json.Unmarshal(raw, &receipt) != nil || receipt.ID == "" || receipt.Peer != peer || receipt.Pin != pin || receipt.Status != "queued" || receipt.Kind != "file" || !receipt.Spooled || len(receipt.Files) != 1 || receipt.Files[0].Name != filepath.Base(path) || receipt.Files[0].Size != n || receipt.Files[0].ExpectedSHA256 != digest {
		return errors.New("snapshot queue not confirmed; inspect queue before retrying")
	}
	_, e = fmt.Fprintln(out, string(raw))
	return e
}
