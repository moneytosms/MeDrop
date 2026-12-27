package core

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestReceiveMetadataDescriptorRejectsWrongInode(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"stage", "other"} {
		if err := root.WriteFile(name, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := root.OpenFile("other", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := applyStagedMetadata(&flushGroup{}, root, "stage", f, receiveMetadata{hasMode: true, perm: 0400}, receiveSettings{preservePermissions: true}); err == nil {
		t.Fatal("applied metadata using an unrelated descriptor")
	}
	for _, name := range []string{"stage", "other"} {
		fi, err := root.Lstat(name)
		if err != nil || !observedModeMatches(fi.Mode(), 0600) {
			t.Fatalf("unrelated path %s changed mode: %v, %v", name, fi, err)
		}
	}
}

func TestReceiveVerifiedStagingFreshResumeAndSymlink(t *testing.T) {
	for _, tc := range []struct {
		name     string
		kind     string
		resume   bool
		preserve bool
		symlink  bool
		external bool
	}{
		{"fresh_default_text", "text", false, false, false, false},
		{"resume_preserve_file", "file", true, true, false, false},
		{"reject_symlink", "file", false, true, true, false},
		{"external_rename_preserve_file", "file", false, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if err := root.Mkdir(".partial", 0700); err != nil {
				t.Fatal(err)
			}
			cert := []byte("staging fixture")
			fp := fingerprint(cert)
			id := strings.Repeat("c", 64) + "-0"
			stage := filepath.Join(".partial", fp+"-"+id)
			payload := []byte("exact verified bytes")
			digest := fingerprint(payload)
			name := hex.EncodeToString([]byte("sample.txt"))
			offset := 0
			if tc.resume {
				offset = 5
				if err := root.WriteFile(stage, payload[:offset], 0600); err != nil {
					t.Fatal(err)
				}
				manifest := digest + ":" + strconv.Itoa(len(payload)) + ":" + name + "::" + tc.kind
				if err := root.WriteFile(stage+".digest", []byte(manifest), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.symlink {
				if err := root.WriteFile("protected.txt", []byte("protected"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := root.Symlink(filepath.Join("..", "protected.txt"), stage); err != nil {
					t.Skipf("symlink fixture unavailable: %v", err)
				}
			}
			receiving := ReceivingSettings{PreservePermissions: tc.preserve, PreserveTimes: tc.preserve}
			if tc.external {
				receiving.DefaultDir = canonicalTempDir(t)
				receiving.ConflictPolicy = "rename"
				if err := os.WriteFile(filepath.Join(receiving.DefaultDir, "sample.txt"), []byte("untouched"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			d := &daemon{
				dir: dir, root: root, inbound: make(chan struct{}, 4), active: map[string]struct{}{},
				data: db{
					Peers:  map[string]Peer{"sender": {Name: "sender", Fingerprint: fp}},
					Config: DaemonConfig{Receiving: receiving},
				},
			}
			cleanupFixtureStore(t, d)
			r := httptest.NewRequest("PUT", "https://local/peer/v1/"+id, bytes.NewReader(payload[offset:]))
			r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
			r.Header.Set("X-File", name)
			r.Header.Set("X-Kind", tc.kind)
			r.Header.Set("X-Total", strconv.Itoa(len(payload)))
			r.Header.Set("X-SHA256", digest)
			r.Header.Set("X-Offset", strconv.Itoa(offset))
			r.Header.Set("X-Mode", "640")
			mt := time.Unix(1700000000, 0).UTC()
			r.Header.Set("X-Mtime", strconv.FormatInt(mt.UnixNano(), 10))
			w := httptest.NewRecorder()
			d.receive(w, r)
			if tc.symlink {
				got, err := root.ReadFile("protected.txt")
				fi, statErr := root.Lstat("protected.txt")
				if w.Code != 409 || len(d.data.Inbox) != 0 || err != nil || string(got) != "protected" || statErr != nil || !observedModeMatches(fi.Mode(), 0600) {
					t.Fatalf("unsafe staging symlink: status=%d bytes=%q err=%v info=%v", w.Code, got, err, fi)
				}
				return
			}
			if w.Code != 201 || len(d.data.Inbox) != 1 {
				t.Fatalf("receive failed: %d %s", w.Code, w.Body.String())
			}
			item := d.data.Inbox[0]
			path := filepath.Join(dir, item.Path)
			if tc.external {
				path = item.Path
				if filepath.Dir(path) != receiving.DefaultDir || filepath.Base(path) == "sample.txt" {
					t.Fatalf("external collision was not renamed: %q", path)
				}
				original, err := os.ReadFile(filepath.Join(receiving.DefaultDir, "sample.txt"))
				if err != nil || string(original) != "untouched" {
					t.Fatalf("original external destination was modified: %q %v", original, err)
				}
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, payload) || item.Digest != digest {
				t.Fatalf("publication did not preserve verified content: %q %v", got, err)
			}
			fi, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			mode := os.FileMode(0600)
			if tc.preserve {
				mode = 0640
				if !fi.ModTime().Equal(mt) {
					t.Fatalf("mtime = %v want %v", fi.ModTime(), mt)
				}
			}
			if !observedModeMatches(fi.Mode(), mode) {
				t.Fatalf("mode = %o want %o", fi.Mode().Perm(), mode)
			}
		})
	}
}

func TestReceiveFailsIfExternalFolderDisappearsDuringBody(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps the open receive folder from being removed")
	}
	dir := canonicalTempDir(t)
	if err := os.Mkdir(filepath.Join(dir, ".partial"), 0700); err != nil {
		t.Fatal(err)
	}
	external := canonicalTempDir(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cert := []byte("folder removal fixture")
	fp := fingerprint(cert)
	id := strings.Repeat("e", 64) + "-0"
	payload := []byte("verified bytes")
	d := &daemon{dir: dir, root: root, inbound: make(chan struct{}, 4), active: map[string]struct{}{}, data: db{
		Peers:  map[string]Peer{"sender": {Name: "sender", Fingerprint: fp}},
		Config: DaemonConfig{Receiving: ReceivingSettings{DefaultDir: external, ConflictPolicy: "rename"}},
	}}
	cleanupFixtureStore(t, d)
	removed := false
	payloadReader := bytes.NewReader(payload)
	body := readerFunc(func(p []byte) (int, error) {
		if !removed {
			removed = true
			if err := os.Remove(external); err != nil {
				t.Fatal(err)
			}
		}
		return payloadReader.Read(p)
	})
	r := httptest.NewRequest("PUT", "https://local/peer/v1/"+id, body)
	r.ContentLength = int64(len(payload))
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
	r.Header.Set("X-File", hex.EncodeToString([]byte("sample.txt")))
	r.Header.Set("X-Kind", "file")
	r.Header.Set("X-Total", strconv.Itoa(len(payload)))
	r.Header.Set("X-SHA256", fingerprint(payload))
	r.Header.Set("X-Offset", "0")
	w := httptest.NewRecorder()
	d.receive(w, r)
	if w.Code != 507 || len(d.data.Inbox) != 0 {
		t.Fatalf("reported delivery to a removed folder: status=%d inbox=%+v", w.Code, d.data.Inbox)
	}
	if err := os.Mkdir(external, 0700); err != nil {
		t.Fatal(err)
	}
	probe := func(method string, offset int, body io.Reader) *httptest.ResponseRecorder {
		t.Helper()
		retry := httptest.NewRequest(method, "https://local/peer/v1/"+id, body)
		retry.ContentLength = int64(len(payload) - offset)
		retry.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
		retry.Header.Set("X-File", hex.EncodeToString([]byte("sample.txt")))
		retry.Header.Set("X-Kind", "file")
		retry.Header.Set("X-Total", strconv.Itoa(len(payload)))
		retry.Header.Set("X-SHA256", fingerprint(payload))
		retry.Header.Set("X-Offset", strconv.Itoa(offset))
		out := httptest.NewRecorder()
		d.receive(out, retry)
		return out
	}
	if out := probe("HEAD", 0, nil); out.Code != 200 || out.Header().Get("X-Offset") != strconv.Itoa(len(payload)) {
		t.Fatalf("retry did not retain verified resume point: %d %s", out.Code, out.Body)
	}
	if out := probe("PUT", len(payload), http.NoBody); out.Code != 201 || len(d.data.Inbox) != 1 {
		t.Fatalf("retry did not publish after folder returned: %d %s", out.Code, out.Body)
	}
	got, err := os.ReadFile(filepath.Join(external, "sample.txt"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("retry content %q, err %v", got, err)
	}
}

// Files saved to a chosen folder must not leave their staged copy behind: 64
// of them would stop everything else from arriving.
func TestReceiveIntoChosenFolderLeavesNothingStaged(t *testing.T) {
	dir, external := canonicalTempDir(t), canonicalTempDir(t)
	staged := filepath.Join(dir, ".partial")
	if err := os.Mkdir(staged, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cert := []byte("many files fixture")
	fp := fingerprint(cert)
	d := &daemon{dir: dir, root: root, inbound: make(chan struct{}, 4), active: map[string]struct{}{}, data: db{
		Peers:  map[string]Peer{"sender": {Name: "sender", Fingerprint: fp}},
		Config: DaemonConfig{Receiving: ReceivingSettings{DefaultDir: external, ConflictPolicy: "rename"}},
	}}
	cleanupFixtureStore(t, d)
	send := func(method, id, name string, total, offset int, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://local/peer/v1/"+id, strings.NewReader(body))
		r.ContentLength = int64(total - offset)
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
		r.Header.Set("X-File", hex.EncodeToString([]byte(name)))
		r.Header.Set("X-Kind", "file")
		r.Header.Set("X-Total", strconv.Itoa(total))
		r.Header.Set("X-SHA256", fingerprint([]byte("half and half")))
		if total != 13 {
			r.Header.Set("X-SHA256", fingerprint([]byte(name)))
		}
		r.Header.Set("X-Offset", strconv.Itoa(offset))
		w := httptest.NewRecorder()
		d.receive(w, r)
		return w
	}
	// What 1.0 left behind for files it had already received.
	for i := range 64 {
		key := fp + "-" + strings.Repeat("a", 64) + "-" + strconv.Itoa(i)
		d.data.Inbox = append(d.data.Inbox, Item{TransferKey: key, Name: "old", Path: filepath.Join(external, "old"+strconv.Itoa(i)), Kind: "file"})
		for _, name := range []string{key, key + ".digest"} {
			if err := os.WriteFile(filepath.Join(staged, name), []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A transfer that stopped halfway.
	half := strings.Repeat("b", 64) + "-0"
	r := send("PUT", half, "half.txt", 13, 0, "half a")
	if r.Code == 201 {
		t.Fatal("half a file was accepted")
	}
	for i := range 100 {
		name := "photo" + strconv.Itoa(i)
		if w := send("PUT", strings.Repeat("c", 64)+"-"+strconv.Itoa(i), name, len(name), 0, name); w.Code != 201 {
			t.Fatalf("file %d: %d %s", i, w.Code, w.Body)
		}
	}
	w := send("HEAD", half, "half.txt", 13, 0, "")
	if w.Code != 200 || w.Header().Get("X-Offset") != "6" {
		t.Fatalf("the unfinished transfer was lost: %d %q", w.Code, w.Header().Get("X-Offset"))
	}
	if w := send("PUT", half, "half.txt", 13, 6, "nd half"); w.Code != 201 {
		t.Fatalf("resume: %d %s", w.Code, w.Body)
	}
	if got, err := os.ReadFile(filepath.Join(external, "half.txt")); err != nil || string(got) != "half and half" {
		t.Fatalf("resumed file %q, %v", got, err)
	}
	if left, err := os.ReadDir(staged); err != nil || len(left) != 0 {
		t.Fatalf("%d staged files stayed behind, %v", len(left), err)
	}
	if got, err := os.ReadDir(external); err != nil || len(got) != 101 {
		t.Fatalf("%d files arrived, %v", len(got), err)
	}
}
