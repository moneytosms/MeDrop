package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSendableNameTable(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain.pdf", "plain.pdf"},
		{"What?.pdf", "What_.pdf"},
		{"10:30.png", "10_30.png"},
		{"a/b\\c.txt", "a_b_c.txt"},
		{"/etc/passwd", "_etc_passwd"},
		{"CON.txt", "_CON.txt"},
		{"con", "_con"},
		{"COM¹.log", "_COM¹.log"},
		{"NUL ", "_NUL"},
		{"...", "untitled"},
		{"  .  ", "untitled"},
		{"", "untitled"},
		{".pdf", ".pdf"},
		{"draft.pdf ", "draft.pdf"},
		{"trailing.", "trailing"},
		{"a\u202eb.txt", "ab.txt"},
		{"café.txt", "café.txt"},
		{"cafe\u0301.txt", "cafe\u0301.txt"},
		{"a\x01b.txt", "ab.txt"},
		{"a\xffb.txt", "a_b.txt"},
		{strings.Repeat("a", 300) + ".pdf", strings.Repeat("a", 236) + ".pdf"},
		{strings.Repeat("é", 150) + ".pdf", strings.Repeat("é", 118) + ".pdf"},
	} {
		got := sendableName(tc.in)
		if got != tc.want {
			t.Errorf("sendableName(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if !safeName(got) {
			t.Errorf("sendableName(%q) = %q is not safe", tc.in, got)
		}
	}
}

func FuzzSendableName(f *testing.F) {
	for _, s := range []string{"What?.pdf", "CON.txt", "...", "a\xff", "\u202e", "", "NUL ", strings.Repeat("é", 150) + ".pdf"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		out := sendableName(name)
		if !safeName(out) || !utf8.ValidString(out) || len(out) > 240 {
			t.Fatalf("sendableName(%q) = %q", name, out)
		}
		if safeName(name) && utf8.ValidString(name) && out != name {
			t.Fatalf("accepted name %q changed to %q", name, out)
		}
	})
}

// Folder sends keep going past odd names, count the links they leave out, and
// give cleaned collisions their own names. A link the user picks directly stays
// an error.
func TestFolderSendCleansNamesAndSkipsLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("reserved characters in names need a POSIX file system")
	}
	src := canonicalTempDir(t)
	folder := filepath.Join(src, "trip?")
	nested := filepath.Join(folder, "a*b")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(folder, "What?.pdf"), filepath.Join(folder, "What_.pdf"), filepath.Join(nested, "c<d>.txt")} {
		if err := os.WriteFile(p, []byte(p), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(folder, "What_.pdf"), filepath.Join(folder, "link.pdf")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	odd := filepath.Join(src, "10:30.png")
	if err := os.WriteFile(odd, []byte("odd"), 0600); err != nil {
		t.Fatal(err)
	}
	d := daemon{dir: t.TempDir(), data: db{Peers: map[string]Peer{"peer": {Name: "peer", Fingerprint: "test"}}}}
	cleanupFixtureStore(t, &d)
	send := func(paths []string, want int) Job {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"peer": "peer", "paths": paths})
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest(http.MethodPost, "/v1/send", bytes.NewReader(b)), Peer{})
		if w.Code != want {
			t.Fatalf("status %d for %v: %s", w.Code, paths, w.Body)
		}
		var j Job
		if want == 202 {
			if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil {
				t.Fatal(err)
			}
		}
		return j
	}

	folderJob := send([]string{folder}, 202)
	if folderJob.Skipped != 1 {
		t.Fatalf("skipped %d, want the one link", folderJob.Skipped)
	}
	got := map[string]string{}
	for _, f := range folderJob.Files {
		if !safeName(f.Name) || filepath.Base(f.Relative) != f.Name {
			t.Fatalf("name %q does not match relative %q", f.Name, f.Relative)
		}
		got[f.Relative] = f.Path
	}
	want := map[string]string{
		"trip_/What_.pdf":     filepath.Join(folder, "What?.pdf"),
		"trip_/What_ (1).pdf": filepath.Join(folder, "What_.pdf"),
		"trip_/a_b/c_d_.txt":  filepath.Join(nested, "c<d>.txt"),
	}
	if len(got) != len(want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	for rel, path := range want {
		if got[rel] != path {
			t.Fatalf("relative %q has source %q, want %q", rel, got[rel], path)
		}
	}

	top := send([]string{odd}, 202)
	if len(top.Files) != 1 || top.Files[0].Name != "10_30.png" || top.Files[0].Relative != "" || top.Files[0].Path != odd {
		t.Fatalf("top-level file: %+v", top.Files)
	}
	send([]string{filepath.Join(folder, "link.pdf")}, 400)

	dirLink := filepath.Join(src, "dirlink")
	if err := os.Symlink(folder, dirLink); err != nil {
		t.Fatal(err)
	}
	send([]string{dirLink}, 400)

	empty := filepath.Join(src, "empty")
	if err := os.Mkdir(empty, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(folder, filepath.Join(empty, "only")); err != nil {
		t.Fatal(err)
	}
	send([]string{empty}, 400) // nothing regular left

	deep := filepath.Join(src, "deep")
	deepest := deep
	for range 25 {
		deepest = filepath.Join(deepest, "d")
	}
	if err := os.MkdirAll(deepest, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deepest, "f.txt"), []byte("deep"), 0600); err != nil {
		t.Fatal(err)
	}
	send([]string{deep}, 400) // depth limit still refuses

	sameA, sameB := filepath.Join(src, "a"), filepath.Join(src, "b")
	for _, dir := range []string{sameA, sameB} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "same.txt"), []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
	}
	identical := send([]string{filepath.Join(sameA, "same.txt"), filepath.Join(sameB, "same.txt")}, 202)
	if len(identical.Files) != 2 || identical.Files[0].Name != "same.txt" || identical.Files[1].Name != "same.txt" {
		t.Fatalf("identical raw names were renamed: %+v", identical.Files)
	}
}

func TestUnicodeNormalizationNameCollisionPreservesBothFiles(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	names := []string{"café.txt", "cafe\u0301.txt"}
	contents := [][]byte{[]byte("first"), []byte("second")}
	stored := make([]string, len(names))
	for i, name := range names {
		stage := fmt.Sprintf("stage-%d", i)
		if err := root.WriteFile(stage, contents[i], 0600); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(contents[i])
		out, err := publishReceived(root, stage, name, "rename", digest[:], int64(len(contents[i])))
		if err != nil {
			t.Fatal(err)
		}
		stored[i] = out.storedRel
	}
	if stored[0] == stored[1] {
		t.Fatalf("normalization collision reused %q", stored[0])
	}
	for i := range stored {
		got, err := root.ReadFile(stored[i])
		if err != nil || !bytes.Equal(got, contents[i]) {
			t.Fatalf("stored %q has %q, err %v", stored[i], got, err)
		}
	}
}

func TestHomeScreenReportsSkippedLinks(t *testing.T) {
	a, _ := startDaemonPair(t)
	src := canonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(src, "kept.txt"), []byte("kept"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(src, "kept.txt"), filepath.Join(src, "link.txt")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "file", "paths": []string{src}}, 202)
	_, body := callControl(a, "GET", "/v1/home", nil)
	var screen struct {
		Sending []homeSend `json:"sending"`
	}
	if err := json.Unmarshal(body, &screen); err != nil {
		t.Fatal(err)
	}
	if len(screen.Sending) != 1 || screen.Sending[0].Skipped != 1 || screen.Sending[0].Files != 1 {
		t.Fatalf("home screen sending rows: %+v", screen.Sending)
	}
}

func TestManyFilesPickedOneByOneArriveInChosenFolder(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	post(t, b, "/v1/config", map[string]any{"receiving": map[string]string{"default_dir": dst, "conflict_policy": "rename"}}, 200)
	paths := make([]string, 300)
	for i := range paths {
		paths[i] = filepath.Join(src, fmt.Sprintf("photo %d.jpg", i))
		if err := os.WriteFile(paths[i], fmt.Appendf(nil, "photo %d", i), 0600); err != nil {
			t.Fatal(err)
		}
	}
	post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "file", "paths": paths}, 202)
	waitFor(t, "300 files", func() bool { got, err := os.ReadDir(dst); return err == nil && len(got) == len(paths) })
	post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "file", "paths": make([]string, maxJobFiles+1)}, 400)
}
