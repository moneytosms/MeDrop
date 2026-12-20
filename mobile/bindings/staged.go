package bindings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// CleanupStagedFiles removes old staged outbound copies from root. keepJSON is
// a JSON array of absolute file paths still referenced by queued, active or
// retryable transfers; those entries are never removed. Symlinks and entries
// outside root are refused. optionsJSON carries max_age_seconds, max_bytes,
// keep_latest and min_age_seconds (zero means no age/byte limit; keep_latest
// defaults to 25 when omitted). The result is a JSON summary for the UI.
func CleanupStagedFiles(root, keepJSON, optionsJSON string) (string, error) {
	root, err := stagedRoot(root)
	if err != nil {
		return "", err
	}
	keep, err := stagedKeepSet(keepJSON)
	if err != nil {
		return "", err
	}
	options, err := stagedOptions(optionsJSON)
	if err != nil {
		return "", err
	}
	result := cleanupSummary{}
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return marshalCleanup(result)
	} else if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	staged := make([]*stagedEntry, 0, len(entries))
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		item, ok := scanStagedEntry(path, keep, &result.Skipped)
		if ok {
			staged = append(staged, item)
		}
	}
	now := time.Now()
	removed := map[string]bool{}
	var candidates []*stagedEntry
	for _, item := range staged {
		if item.kept {
			continue
		}
		age := now.Sub(item.newest)
		if options.MinAgeSeconds > 0 && age < time.Duration(options.MinAgeSeconds)*time.Second {
			continue
		}
		if options.MaxAgeSeconds > 0 && age >= time.Duration(options.MaxAgeSeconds)*time.Second {
			removeStaged(root, item, removed, &result)
			continue
		}
		candidates = append(candidates, item)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].newest.Equal(candidates[j].newest) {
			return candidates[i].path < candidates[j].path
		}
		return candidates[i].newest.Before(candidates[j].newest)
	})
	if len(candidates) > *options.KeepLatest {
		drop := len(candidates) - *options.KeepLatest
		for _, item := range candidates[:drop] {
			removeStaged(root, item, removed, &result)
		}
		candidates = candidates[drop:]
	}
	total := int64(0)
	for _, item := range candidates {
		total += item.size
	}
	for options.MaxBytes > 0 && total > options.MaxBytes && len(candidates) > 0 {
		item := candidates[0]
		candidates = candidates[1:]
		total -= item.size
		removeStaged(root, item, removed, &result)
	}
	for _, item := range staged {
		if removed[item.path] {
			continue
		}
		result.KeptEntries++
		result.KeptBytes += item.size
	}
	if len(result.Skipped) > 20 {
		result.Skipped = result.Skipped[:20]
	}
	return marshalCleanup(result)
}

type stagedCleanupOptions struct {
	MaxAgeSeconds int64 `json:"max_age_seconds"`
	MaxBytes      int64 `json:"max_bytes"`
	KeepLatest    *int  `json:"keep_latest"`
	MinAgeSeconds int64 `json:"min_age_seconds"`
}

type cleanupSummary struct {
	RemovedEntries int      `json:"removed_entries"`
	RemovedBytes   int64    `json:"removed_bytes"`
	KeptEntries    int      `json:"kept_entries"`
	KeptBytes      int64    `json:"kept_bytes"`
	Skipped        []string `json:"skipped,omitempty"`
}

type stagedEntry struct {
	path   string
	newest time.Time
	size   int64
	kept   bool
}

func stagedRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("staged folder is required")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(absolute)
	if errors.Is(err, os.ErrNotExist) {
		return absolute, nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New("staged folder must be a real directory")
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	if filepath.Dir(resolved) == resolved {
		return "", errors.New("refusing to clean a filesystem root")
	}
	if home, err := os.UserHomeDir(); err == nil && resolved == home {
		return "", errors.New("refusing to clean a home folder")
	}
	return resolved, nil
}

func stagedKeepSet(raw string) (map[string]struct{}, error) {
	keep := map[string]struct{}{}
	if strings.TrimSpace(raw) == "" {
		return keep, nil
	}
	if len(raw) > 4<<20 {
		return nil, errors.New("staged keep list too large")
	}
	var paths []string
	if err := json.Unmarshal([]byte(raw), &paths); err != nil {
		return nil, fmt.Errorf("invalid staged keep list: %w", err)
	}
	if len(paths) > 10000 {
		return nil, errors.New("too many staged keep paths")
	}
	for _, path := range paths {
		if path == "" || len(path) > 4096 || strings.ContainsRune(path, 0) {
			continue
		}
		keep[canonicalPath(path)] = struct{}{}
		keep[filepath.Clean(path)] = struct{}{}
	}
	return keep, nil
}

func stagedOptions(raw string) (stagedCleanupOptions, error) {
	options := stagedCleanupOptions{}
	if strings.TrimSpace(raw) != "" {
		if len(raw) > 4096 {
			return options, errors.New("staged cleanup options too large")
		}
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&options); err != nil {
			return options, fmt.Errorf("invalid staged cleanup options: %w", err)
		}
	}
	if options.MaxAgeSeconds < 0 || options.MaxBytes < 0 || options.MinAgeSeconds < 0 {
		return options, errors.New("staged cleanup limits cannot be negative")
	}
	if options.MaxAgeSeconds > 10*365*24*3600 || options.MinAgeSeconds > 10*365*24*3600 {
		return options, errors.New("staged cleanup age is too large")
	}
	if options.MaxBytes > 1<<60 {
		return options, errors.New("staged cleanup byte limit is too large")
	}
	if options.KeepLatest == nil {
		latest := 25
		options.KeepLatest = &latest
	}
	if *options.KeepLatest < 0 || *options.KeepLatest > 10000 {
		return options, errors.New("invalid keep_latest")
	}
	return options, nil
}

func scanStagedEntry(path string, keep map[string]struct{}, skipped *[]string) (*stagedEntry, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		*skipped = append(*skipped, filepath.Base(path)+": unreadable")
		return nil, false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		*skipped = append(*skipped, filepath.Base(path)+": symlink")
		return nil, false
	}
	item := &stagedEntry{path: path, newest: info.ModTime()}
	if _, ok := keep[canonicalPath(path)]; ok {
		item.kept = true
	}
	if _, ok := keep[filepath.Clean(path)]; ok {
		item.kept = true
	}
	if info.Mode().IsRegular() {
		item.size = info.Size()
		return item, true
	}
	if !info.IsDir() {
		*skipped = append(*skipped, filepath.Base(path)+": not a regular file or folder")
		return nil, false
	}
	err = filepath.WalkDir(path, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			*skipped = append(*skipped, filepath.Base(current)+": unreadable")
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			*skipped = append(*skipped, filepath.Base(current)+": symlink")
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		fileInfo, err := entry.Info()
		if err != nil {
			*skipped = append(*skipped, filepath.Base(current)+": unreadable")
			return nil
		}
		if !fileInfo.Mode().IsRegular() {
			*skipped = append(*skipped, filepath.Base(current)+": not a regular file")
			return nil
		}
		item.size += fileInfo.Size()
		if fileInfo.ModTime().After(item.newest) {
			item.newest = fileInfo.ModTime()
		}
		if _, ok := keep[canonicalPath(current)]; ok {
			item.kept = true
		}
		if _, ok := keep[filepath.Clean(current)]; ok {
			item.kept = true
		}
		return nil
	})
	if err != nil {
		*skipped = append(*skipped, filepath.Base(path)+": unreadable")
		return nil, false
	}
	return item, true
}

func removeStaged(root string, item *stagedEntry, removed map[string]bool, result *cleanupSummary) {
	if filepath.Dir(item.path) != root {
		result.Skipped = append(result.Skipped, filepath.Base(item.path)+": outside staged folder")
		return
	}
	info, err := os.Lstat(item.path)
	if err != nil {
		result.Skipped = append(result.Skipped, filepath.Base(item.path)+": unreadable")
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		result.Skipped = append(result.Skipped, filepath.Base(item.path)+": symlink")
		return
	}
	if err := os.RemoveAll(item.path); err != nil {
		result.Skipped = append(result.Skipped, filepath.Base(item.path)+": remove failed")
		return
	}
	removed[item.path] = true
	result.RemovedEntries++
	result.RemovedBytes += item.size
}

func canonicalPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func marshalCleanup(result cleanupSummary) (string, error) {
	data, err := json.Marshal(result)
	return string(data), err
}
