package syncplan

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Bounds for optional .gitignore support. Ignore files are read only from the
// sender's source tree and only in memory; nothing is fetched from a peer.
const (
	MaxGitIgnoreFiles         = 256
	MaxGitIgnoreFileSize      = 64 << 10
	MaxGitIgnorePatterns      = 4096
	MaxGitIgnorePatternLength = 1024
)

type gitIgnoreRule struct {
	domain   []string
	segs     []string
	anchored bool
	dirOnly  bool
	negated  bool
}

// GitIgnore is an ordered set of parsed .gitignore rules loaded from a source
// tree. Rules keep the directory that declared them so nested ignore files are
// scoped to their own subtree. A zero value ignores nothing.
//
// Callers walking a tree must load a directory's .gitignore only after deciding
// to descend into it, and must skip ignored directories without loading rules
// inside them. That reproduces Git's rule that a file cannot be re-included if
// a parent directory is excluded.
type GitIgnore struct {
	rules []gitIgnoreRule
	files int
}

// Load reads dir/.gitignore from root (dir is slash-separated and relative to
// root; "" or "." is the root). A missing file is not an error. Symbolic links,
// non-regular files, oversized files and excessive counts fail closed.
func (g *GitIgnore) Load(root *os.Root, dir string) error {
	if root == nil {
		return fmt.Errorf("nil source root")
	}
	dir = strings.TrimSuffix(filepath.ToSlash(dir), "/")
	if dir == "." {
		dir = ""
	}
	var domain []string
	rel := ".gitignore"
	if dir != "" {
		if !fs.ValidPath(dir) || strings.ContainsAny(dir, "\\\x00") || !filepath.IsLocal(filepath.FromSlash(dir)) {
			return fmt.Errorf("invalid ignore directory %q", dir)
		}
		domain = strings.Split(dir, "/")
		rel = dir + "/.gitignore"
	}
	if g.files >= MaxGitIgnoreFiles {
		return fmt.Errorf("too many .gitignore files (limit %d)", MaxGitIgnoreFiles)
	}
	f, err := regular(root, filepath.FromSlash(rel))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("invalid .gitignore: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > MaxGitIgnoreFileSize {
		return fmt.Errorf(".gitignore exceeds %d bytes", MaxGitIgnoreFileSize)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxGitIgnoreFileSize+1))
	if err != nil {
		return err
	}
	if len(data) > MaxGitIgnoreFileSize {
		return fmt.Errorf(".gitignore exceeds %d bytes", MaxGitIgnoreFileSize)
	}
	rules, err := parseGitIgnore(data, domain)
	if err != nil {
		return fmt.Errorf(".gitignore: %w", err)
	}
	if len(g.rules)+len(rules) > MaxGitIgnorePatterns {
		return fmt.Errorf("too many .gitignore patterns (limit %d)", MaxGitIgnorePatterns)
	}
	g.files++
	g.rules = append(g.rules, rules...)
	return nil
}

// Ignore reports whether rel is ignored by the loaded rules. Rules from
// deeper .gitignore files override rules from shallower ones and the last
// matching line in a file wins, including negation. Callers are responsible
// for pruning ignored directories during traversal; see GitIgnore.
func (g *GitIgnore) Ignore(rel string, isDir bool) bool {
	if len(g.rules) == 0 {
		return false
	}
	rel = strings.TrimSuffix(filepath.ToSlash(rel), "/")
	if rel == "" || rel == "." {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	ignored := false
	for _, rule := range g.rules {
		if rule.match(parts, isDir) {
			ignored = !rule.negated
		}
	}
	return ignored
}

func parseGitIgnore(data []byte, domain []string) ([]gitIgnoreRule, error) {
	// Strip a UTF-8 byte order mark if present on the first line.
	if len(data) >= 3 && data[0] == 0xef && data[1] == 0xbb && data[2] == 0xbf {
		data = data[3:]
	}
	text := string(data)
	var rules []gitIgnoreRule
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		line = trimGitIgnoreTrailingSpaces(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > MaxGitIgnorePatternLength {
			return nil, fmt.Errorf("pattern exceeds %d bytes", MaxGitIgnorePatternLength)
		}
		if strings.IndexByte(line, 0) >= 0 {
			return nil, fmt.Errorf("pattern contains NUL")
		}
		rule := gitIgnoreRule{domain: append([]string(nil), domain...)}
		if strings.HasPrefix(line, "!") {
			rule.negated = true
			line = line[1:]
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/") {
			rule.anchored = true
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") && !strings.HasSuffix(line, `\/`) {
			rule.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if line == "" {
			continue
		}
		if strings.Contains(line, "/") {
			rule.anchored = true
		}
		segs := strings.Split(line, "/")
		for _, seg := range segs {
			if seg == "" {
				return nil, fmt.Errorf("invalid empty path segment in %q", line)
			}
			if seg == "**" {
				continue
			}
			if _, err := path.Match(seg, "x"); err != nil {
				return nil, fmt.Errorf("invalid pattern %q: %w", line, err)
			}
		}
		rule.segs = segs
		rules = append(rules, rule)
		if len(rules) > MaxGitIgnorePatterns {
			return nil, fmt.Errorf("too many patterns in .gitignore")
		}
	}
	return rules, nil
}

// trimGitIgnoreTrailingSpaces removes trailing unescaped spaces. A space
// preceded by an odd number of backslashes is escaped and kept, including its
// backslash for glob matching.
func trimGitIgnoreTrailingSpaces(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		slashes := 0
		for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
			slashes++
		}
		if slashes%2 == 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

func (r gitIgnoreRule) match(parts []string, isDir bool) bool {
	if len(parts) <= len(r.domain) {
		return false
	}
	for i, d := range r.domain {
		if parts[i] != d {
			return false
		}
	}
	rest := parts[len(r.domain):]
	if !r.anchored {
		seg := r.segs[0]
		for i, comp := range rest {
			// A directory-only pattern only matches a component that is a
			// directory: an earlier prefix is always a directory, and the last
			// component is one only if the candidate itself is a directory.
			if r.dirOnly && i == len(rest)-1 && !isDir {
				continue
			}
			if ok, _ := path.Match(seg, comp); ok {
				return true
			}
		}
		return false
	}
	// Anchored patterns are relative to the .gitignore location. Matching any
	// ancestor prefix of a candidate mirrors Git ignoring everything beneath a
	// matched directory (and trailing "/**" matching only contents).
	limit := len(rest)
	if r.dirOnly && !isDir {
		limit--
	}
	for k := 1; k <= limit; k++ {
		if matchGitIgnoreSegments(r.segs, rest[:k]) {
			return true
		}
	}
	return false
}

func matchGitIgnoreSegments(pattern, parts []string) bool {
	if len(pattern) == 0 {
		return len(parts) == 0
	}
	if pattern[0] == "**" {
		if len(pattern) == 1 {
			// A trailing "/**" matches everything inside, not the directory
			// itself, so at least one component must remain.
			return len(parts) >= 1
		}
		for k := 0; k <= len(parts); k++ {
			if matchGitIgnoreSegments(pattern[1:], parts[k:]) {
				return true
			}
		}
		return false
	}
	if len(parts) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], parts[0])
	if err != nil || !ok {
		return false
	}
	return matchGitIgnoreSegments(pattern[1:], parts[1:])
}
