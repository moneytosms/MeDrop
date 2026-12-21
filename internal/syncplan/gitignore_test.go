package syncplan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func changedPaths(p Plan) []string {
	out := make([]string, 0, len(p.Changes))
	for _, c := range p.Changes {
		out = append(out, filepath.ToSlash(c.Path))
	}
	sort.Strings(out)
	return out
}

func gitIgnoreEscapeTree() map[string]string {
	files := map[string]string{
		".gitignore": "\\#hash.txt\n\\!bang.txt\nfoo\\ \nspace.txt   \n?.dat\n[ab].cfg\n\\*literal\n",
		"#hash.txt":  "x",
		"!bang.txt":  "x",
		"foo ":       "x",
		"space.txt":  "x",
		"a.dat":      "x",
		"aa.dat":     "x",
		"a.cfg":      "x",
		"c.cfg":      "x",
		"*literal":   "x",
		"literalx":   "x",
	}
	if runtime.GOOS == "windows" {
		// Win32 rejects a literal asterisk and can strip trailing spaces.
		// Test both names directly in TestGitIgnoreEscapedNames.
		delete(files, "*literal")
		delete(files, "foo ")
	}
	return files
}

func TestGitIgnoreEscapedNames(t *testing.T) {
	patterns := gitIgnoreEscapeTree()[".gitignore"]
	rules, err := parseGitIgnore([]byte(patterns), nil)
	if err != nil {
		t.Fatal(err)
	}
	ignore := GitIgnore{rules: rules}
	for name, want := range map[string]bool{
		"*literal": true, "xliteral": false, "foo ": true, "foo": false,
		"#hash.txt": true, "!bang.txt": true, "space.txt": true,
	} {
		if got := ignore.Ignore(name, false); got != want {
			t.Errorf("ignore %q = %t, want %t", name, got, want)
		}
	}
}

func TestGitIgnoreRules(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		files  map[string]string
		want   []string
		hidden bool
	}{
		{
			name: "comments, suffix, anchored root, directory glob, CRLF",
			files: map[string]string{
				".gitignore":       "# comment\r\n\r\n*.tmp\r\nbuild/\r\n/onlyroot.txt\r\n",
				"a.tmp":            "x",
				"sub/b.tmp":        "x",
				"build/x.txt":      "x",
				"sub/build/y.txt":  "x",
				"onlyroot.txt":     "x",
				"sub/onlyroot.txt": "x",
				"keep.txt":         "x",
				"sub/keep.txt":     "x",
			},
			want: []string{"keep.txt", "sub/keep.txt", "sub/onlyroot.txt"},
		},
		{
			name: "negation and excluded parent cannot be re-included",
			files: map[string]string{
				".gitignore":    "*.log\n!important.log\ndir/\n!dir/keep.txt\n",
				"a.log":         "x",
				"important.log": "x",
				"dir/keep.txt":  "x",
				"dir/other.txt": "x",
				"keep.log.txt":  "x",
			},
			want: []string{"important.log", "keep.log.txt"},
		},
		{
			name: "nested ignore scoped to its directory",
			files: map[string]string{
				".gitignore":          "*.txt\nbuild/\n",
				"root.txt":            "x",
				"root.md":             "x",
				"sub/.gitignore":      "!keep.txt\n*.md\n",
				"sub/a.txt":           "x",
				"sub/keep.txt":        "x",
				"sub/doc.md":          "x",
				"sub/keep.md":         "x",
				"sub/nested.png":      "x",
				"sub/deep/keep.txt":   "x",
				"sub/deep/other.txt":  "x",
				"sub/deep/local.txt":  "x",
				"sub/deep/.gitignore": "/local.txt\n",
				"other/doc.md":        "x",
				"other/keep.txt":      "x",
			},
			want: []string{"other/doc.md", "root.md", "sub/deep/keep.txt", "sub/keep.txt", "sub/nested.png"},
		},
		{
			name: "double star and trailing double star",
			files: map[string]string{
				".gitignore":   "doc/**/tmp\n**/cache\nlogs/**\nabc/**\n",
				"doc/tmp":      "x",
				"doc/a/tmp":    "x",
				"doc/a/b/tmp":  "x",
				"doc/keep.txt": "x",
				"cache/a":      "x",
				"x/y/cache/z":  "x",
				"logs/a/b":     "x",
				"logs/keep":    "x",
				"abc/x":        "x",
			},
			want: []string{"doc/keep.txt"},
		},
		{
			name: "trailing double star does not match a file with the same name",
			files: map[string]string{
				".gitignore": "abc/**\n",
				"abc":        "regular file",
				"keep":       "x",
			},
			want: []string{"abc", "keep"},
		},
		{
			name:  "escapes, trailing spaces, wildcards, character class",
			files: gitIgnoreEscapeTree(),
			want:  []string{"aa.dat", "c.cfg", "literalx"},
		},
		{
			name: "directory-only pattern does not match a regular file",
			files: map[string]string{
				".gitignore":  "cache/\n",
				"cache":       "regular file",
				"other/cache": "regular file",
			},
			want: []string{"cache", "other/cache"},
		},
		{
			name: "nested ignore inside excluded directory is not read",
			files: map[string]string{
				".gitignore":      "skip/\n",
				"skip/.gitignore": "[unterminated\n",
				"skip/file.txt":   "x",
				"keep.txt":        "x",
			},
			want: []string{"keep.txt"},
		},
		{
			name: "leading slash anchors in nested ignore",
			files: map[string]string{
				".gitignore":              "",
				"sub/.gitignore":          "/local.txt\n",
				"sub/local.txt":           "x",
				"sub/deep/local.txt":      "x",
				"sub/deep/more/local.txt": "x",
			},
			want: []string{"sub/deep/local.txt", "sub/deep/more/local.txt"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, dst := t.TempDir(), t.TempDir()
			writeTree(t, src, tc.files)
			p, err := BuildWithOptions(ctx, src, dst, Options{GitIgnore: true, IncludeHidden: tc.hidden})
			if err != nil {
				t.Fatal(err)
			}
			got := changedPaths(p)
			want := append([]string(nil), tc.want...)
			sort.Strings(want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("included %v, want %v", got, want)
			}
		})
	}
}

func TestGitIgnoreOptIn(t *testing.T) {
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	writeTree(t, src, map[string]string{
		".gitignore": "*.tmp\n",
		"a.tmp":      "x",
		"keep.txt":   "x",
	})
	p, err := BuildWithOptions(ctx, src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := changedPaths(p); !reflect.DeepEqual(got, []string{"a.tmp", "keep.txt"}) {
		t.Fatalf("default should not read .gitignore: %v", got)
	}
}

func TestGitIgnoreBoundsFailClosed(t *testing.T) {
	ctx := context.Background()
	t.Run("oversized", func(t *testing.T) {
		src, dst := t.TempDir(), t.TempDir()
		writeTree(t, src, map[string]string{
			".gitignore": strings.Repeat("a", MaxGitIgnoreFileSize+1),
			"keep.txt":   "x",
		})
		if _, err := BuildWithOptions(ctx, src, dst, Options{GitIgnore: true}); err == nil {
			t.Fatal("accepted oversized .gitignore")
		}
	})
	t.Run("invalid glob", func(t *testing.T) {
		src, dst := t.TempDir(), t.TempDir()
		writeTree(t, src, map[string]string{
			".gitignore": "[bad\n",
			"keep.txt":   "x",
		})
		if _, err := BuildWithOptions(ctx, src, dst, Options{GitIgnore: true}); err == nil {
			t.Fatal("accepted invalid .gitignore pattern")
		}
	})
	t.Run("symlink", func(t *testing.T) {
		src, dst, outside := t.TempDir(), t.TempDir(), t.TempDir()
		if err := os.WriteFile(filepath.Join(outside, "ignore"), []byte("*.txt\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "ignore"), filepath.Join(src, ".gitignore")); err != nil {
			t.Skip(err)
		}
		if err := os.WriteFile(filepath.Join(src, "keep.txt"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := BuildWithOptions(ctx, src, dst, Options{GitIgnore: true}); err == nil {
			t.Fatal("accepted symlink .gitignore")
		}
	})
	t.Run("too many pattern lines", func(t *testing.T) {
		src, dst := t.TempDir(), t.TempDir()
		var b strings.Builder
		for i := 0; i < MaxGitIgnorePatterns+1; i++ {
			b.WriteString("pattern")
			b.WriteString(strings.Repeat("x", 1))
			b.WriteString("\n")
		}
		writeTree(t, src, map[string]string{".gitignore": b.String()})
		if _, err := BuildWithOptions(ctx, src, dst, Options{GitIgnore: true}); err == nil {
			t.Fatal("accepted too many patterns")
		}
	})
	t.Run("too many files", func(t *testing.T) {
		src, dst := t.TempDir(), t.TempDir()
		files := map[string]string{".gitignore": "*.tmp\n"}
		for i := 0; i < MaxGitIgnoreFiles+1; i++ {
			files[fmt.Sprintf("d%03d/.gitignore", i)] = "*.log\n"
		}
		writeTree(t, src, files)
		if _, err := BuildWithOptions(ctx, src, dst, Options{GitIgnore: true}); err == nil {
			t.Fatal("accepted too many .gitignore files")
		}
	})
}
