package main

import (
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func peerSyncExclusions(source, ignore string, explicit []string) ([]string, error) {
	out := append([]string(nil), explicit...)
	if ignore != "" {
		root, err := filepath.EvalSymlinks(source)
		if err != nil {
			return nil, err
		}
		filename, err := filepath.Abs(ignore)
		if err != nil {
			return nil, err
		}
		filename, err = filepath.EvalSymlinks(filename)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, filename)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, errors.New("peer sync ignore file must be outside the source tree")
		}
		st, err := os.Stat(filename)
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() || st.Size() > 65536 {
			return nil, errors.New("ignore file must be regular and at most 64 KiB")
		}
		f, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 65537))
		if err != nil {
			return nil, err
		}
		if len(data) > 65536 {
			return nil, errors.New("ignore file exceeds 64 KiB")
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				out = append(out, line)
			}
		}
	}
	if len(out) > 256 {
		return nil, errors.New("too many exclusion patterns")
	}
	for _, glob := range out {
		if glob == "" || len(glob) > 1024 || strings.HasPrefix(glob, "!") || strings.Contains(glob, "**") || strings.ContainsAny(glob, "\\\x00\r\n") {
			return nil, errors.New("invalid or unsupported peer exclusion pattern")
		}
		if _, err := path.Match(glob, "validation"); err != nil {
			return nil, errors.New("invalid peer exclusion pattern")
		}
	}
	return out, nil
}
