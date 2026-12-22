package core

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncCreateReviewAbsentIsMetadataOnly(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, "sample.txt"), "sample")
	mustWriteFile(t, filepath.Join(dst, "keep.txt"), "unchanged")
	g := addGrant(t, b, SyncGrant{Name: "review", Peer: "A", Root: dst})
	q := syncCreateReviewRequest{Peer: "B", Pin: b.status.Fingerprint, Grant: g.Name, Source: src, Name: "sample.txt"}
	_, beforeA := callControl(a, "GET", "/v1/queue", nil)
	_, beforeB := callControl(b, "GET", "/v1/queue", nil)
	body := post(t, a, syncCreateReviewPath, q, 200)
	var got syncCreateReview
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &got) != nil || json.Unmarshal(body, &fields) != nil ||
		got.Peer != q.Peer || got.Pin != q.Pin || got.Name != q.Name || got.Size != 6 ||
		got.Grant != g.Name || got.Revision != g.Revision || got.Destination != "absent" ||
		got.SourceContentVerified || got.Observed.IsZero() || string(fields["source_content_verified"]) != "false" ||
		fields["token"] != nil || fields["source_sha256"] != nil || fields["source"] != nil {
		t.Fatalf("unexpected metadata-only review: %s", body)
	}
	if items, err := os.ReadDir(dst); err != nil || len(items) != 1 || items[0].Name() != "keep.txt" {
		t.Fatalf("destination changed: %v (%v)", items, err)
	}
	_, afterA := callControl(a, "GET", "/v1/queue", nil)
	_, afterB := callControl(b, "GET", "/v1/queue", nil)
	if !bytes.Equal(beforeA, afterA) || !bytes.Equal(beforeB, afterB) {
		t.Fatal("review modified queue")
	}
	if _, err := os.Stat(syncManifestPath(b.dir, g.Name)); !os.IsNotExist(err) {
		t.Fatalf("review created a manifest: %v", err)
	}
	for _, name := range []string{"nested/sample.txt", ".hidden", "missing.txt"} {
		bad := q
		bad.Name = name
		post(t, a, syncCreateReviewPath, bad, 400)
	}
	bad := q
	bad.Pin = strings.Repeat("0", 64)
	post(t, a, syncCreateReviewPath, bad, 409)
	bad = q
	bad.Pin = ""
	post(t, a, syncCreateReviewPath, bad, 400)
	bad = q
	bad.Grant = "not-configured"
	post(t, a, syncCreateReviewPath, bad, 409)
	if code, _ := callControl(a, "GET", syncCreateReviewPath, nil); code != 405 {
		t.Fatalf("GET should be unavailable: %d", code)
	}
	post(t, a, syncCreateReviewPath, map[string]any{
		"peer": q.Peer, "target_fingerprint": q.Pin, "grant": q.Grant,
		"source": q.Source, "relative_path": q.Name, "apply": true,
	}, 400)
	mustWriteFile(t, filepath.Join(dst, q.Name), "already here")
	post(t, a, syncCreateReviewPath, q, 409)
	if data, err := os.ReadFile(filepath.Join(dst, q.Name)); err != nil || string(data) != "already here" {
		t.Fatal("review changed existing file")
	}
}

func TestSyncCreateReviewAlternateNamePreservesOriginal(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, "original.txt"), "local bytes")
	mustWriteFile(t, filepath.Join(src, "copy.txt"), "decoy")
	mustWriteFile(t, filepath.Join(dst, "original.txt"), "remote bytes")
	g := addGrant(t, b, SyncGrant{Name: "review", Peer: "A", Root: dst})
	q := syncCreateReviewRequest{Peer: "B", Pin: b.status.Fingerprint, Grant: g.Name, Source: src, Name: "copy.txt", SourceName: "original.txt"}
	body := post(t, a, syncCreateReviewPath, q, 200)
	var got syncCreateReview
	if json.Unmarshal(body, &got) != nil || got.Name != q.Name || got.SourceName != q.SourceName ||
		got.Size != int64(len("local bytes")) || got.Revision != g.Revision || got.Destination != "absent" || got.SourceContentVerified {
		t.Fatalf("unexpected alternate-name observation: %s", body)
	}
	if _, err := os.Lstat(filepath.Join(dst, q.Name)); !os.IsNotExist(err) {
		t.Fatalf("review created a destination file: %v", err)
	}
	for _, badSource := range []string{"../original.txt", "nested/original.txt", ".hidden", "missing.txt", "copy.txt"} {
		bad := q
		bad.SourceName = badSource
		post(t, a, syncCreateReviewPath, bad, 400)
	}
	mustWriteFile(t, filepath.Join(dst, q.Name), "concurrent file")
	post(t, a, syncCreateReviewPath, q, 409)
	for name, want := range map[string]string{"original.txt": "remote bytes", "copy.txt": "concurrent file"} {
		if got, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(got) != want {
			t.Fatalf("review changed existing destination %s: %q %v", name, got, err)
		}
	}
}
