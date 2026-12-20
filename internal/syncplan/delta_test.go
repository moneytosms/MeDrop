package syncplan

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestWireShiftedDelta(t *testing.T) {
	ctx := context.Background()
	baseline := make([]byte, 3*DeltaBlockSize)
	rand.New(rand.NewSource(11)).Read(baseline)
	desired := append([]byte("new!"), baseline...)
	sig, e := SignBlocks(ctx, bytes.NewReader(baseline), int64(len(baseline)))
	if e != nil {
		t.Fatal(e)
	}
	var ops []DeltaOp
	stats, e := PlanDelta(ctx, bytes.NewReader(desired), sig, func(op DeltaOp) error { op.Data = bytes.Clone(op.Data); ops = append(ops, op); return nil })
	if e != nil || stats.LiteralBytes != 4 || stats.ReusedBytes != int64(len(baseline)) {
		t.Fatalf("%+v %v", stats, e)
	}
	var out bytes.Buffer
	i := 0
	built, e := RebuildDelta(ctx, &out, bytes.NewReader(baseline), int64(len(baseline)), int64(len(desired)), sha256.Sum256(desired), func() (DeltaOp, error) {
		if i == len(ops) {
			return DeltaOp{}, io.EOF
		}
		defer func() { i++ }()
		return ops[i], nil
	})
	if e != nil || built != stats || !bytes.Equal(out.Bytes(), desired) {
		t.Fatalf("%+v %v", built, e)
	}
	t.Logf("reused %d bytes, sent %d literal bytes", built.ReusedBytes, built.LiteralBytes)
}
func TestDeltaRejectsInvalidReferenceAndDigest(t *testing.T) {
	ctx := context.Background()
	for _, op := range []DeltaOp{{Reuse: true, Offset: 1}, {Reuse: true, Offset: DeltaBlockSize}, {Data: []byte("not declared data")}, {Data: []byte("a")}} {
		called := false
		if _, e := RebuildDelta(ctx, io.Discard, bytes.NewReader(make([]byte, DeltaBlockSize)), DeltaBlockSize, 1, [32]byte{}, func() (DeltaOp, error) {
			if called {
				return DeltaOp{}, io.EOF
			}
			called = true
			return op, nil
		}); e == nil {
			t.Fatalf("accepted %+v", op)
		}
	}
}
func TestManifestBuildAndPathValidation(t *testing.T) {
	d := t.TempDir()
	for n, data := range map[string]string{"a": "alpha", "z": "zeta", ".hidden": "ignore"} {
		if e := os.WriteFile(filepath.Join(d, n), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	root, e := os.OpenRoot(d)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	manifest, e := BuildManifest(context.Background(), root, Options{})
	if e != nil || len(manifest) != 2 || manifest[0].Path != "a" || manifest[0].SHA256 != sha256.Sum256([]byte("alpha")) {
		t.Fatalf("%+v %v", manifest, e)
	}
	if f, e := OpenManifestFile(root, "../a"); e == nil {
		f.Close()
		t.Fatal("accepted traversal")
	}
}
