package syncplan

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestGitIgnoreMatchesGitCLI(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	cases := []struct {
		name  string
		files map[string]string
	}{
		{"basic", map[string]string{".gitignore": "# c\n\n*.tmp\nbuild/\n/onlyroot.txt\n", "a.tmp": "x", "sub/b.tmp": "x", "build/x": "x", "sub/build/y": "x", "onlyroot.txt": "x", "sub/onlyroot.txt": "x", "keep": "x"}},
		{"neg", map[string]string{".gitignore": "*.log\n!important.log\ndir/\n!dir/keep.txt\n", "a.log": "x", "important.log": "x", "dir/keep.txt": "x", "dir/other": "x"}},
		{"nested", map[string]string{".gitignore": "*.txt\nbuild/\n", "root.txt": "x", "root.md": "x", "sub/.gitignore": "!keep.txt\n*.md\n", "sub/a.txt": "x", "sub/keep.txt": "x", "sub/doc.md": "x", "sub/keep.md": "x", "sub/nested.png": "x", "sub/deep/keep.txt": "x", "sub/deep/other.txt": "x", "sub/deep/.gitignore": "/local.txt\n", "sub/deep/local.txt": "x", "other/doc.md": "x"}},
		{"stars", map[string]string{".gitignore": "doc/**/tmp\n**/cache\nlogs/**\nabc/**\n", "doc/tmp": "x", "doc/a/b/tmp": "x", "doc/keep": "x", "cache/a": "x", "x/y/cache/z": "x", "logs/a/b": "x", "logs/keep": "x", "abc/x": "x"}},
		{"esc", map[string]string{".gitignore": "\\#hash.txt\n\\!bang.txt\nfoo\\ \nspace.txt   \n?.dat\n[ab].cfg\n\\*literal\n", "#hash.txt": "x", "!bang.txt": "x", "foo ": "x", "space.txt": "x", "a.dat": "x", "aa.dat": "x", "a.cfg": "x", "c.cfg": "x", "*literal": "x", "literalx": "x"}},
		{"dironly", map[string]string{".gitignore": "cache/\n", "cache": "x", "other/cache": "x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := t.TempDir()
			writeTree(t, src, tc.files)
			if out, err := exec.Command("git", "init", "-q", src).CombinedOutput(); err != nil {
				t.Fatalf("git init: %v %s", err, out)
			}
			// Git must not consider global/system excludes.
			env := append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+src, "XDG_CONFIG_HOME="+src)
			var all []string
			filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, _ := filepath.Rel(src, path)
				rel = filepath.ToSlash(rel)
				if rel == ".gitignore" || strings.HasPrefix(filepath.Base(rel), ".") {
					return nil
				}
				if strings.HasPrefix(rel, ".git/") {
					return filepath.SkipDir
				}
				all = append(all, rel)
				return nil
			})
			sort.Strings(all)
			ctx := context.Background()
			p, err := BuildWithOptions(ctx, src, t.TempDir(), Options{GitIgnore: true})
			if err != nil {
				t.Fatal(err)
			}
			included := map[string]bool{}
			for _, c := range p.Changes {
				included[filepath.ToSlash(c.Path)] = true
			}
			for _, rel := range all {
				cmd := exec.Command("git", "-C", src, "check-ignore", "-q", "--no-index", "--", rel)
				cmd.Env = env
				gerr := cmd.Run()
				gitIgnored := gerr == nil
				oursIgnored := !included[rel]
				if gitIgnored != oursIgnored {
					t.Errorf("%s: git ignored=%v, ours ignored=%v", rel, gitIgnored, oursIgnored)
				}
			}
		})
	}
}
