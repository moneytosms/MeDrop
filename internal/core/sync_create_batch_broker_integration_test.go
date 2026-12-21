//go:build linux && !android

package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestCreateBatchBrokerPairedCollisionStopsSuffix(t *testing.T) {
	sender, receiver := startDaemonPair(t)
	dir := canonicalTempDir(t)
	dirFD, err := openGuardedCreateDir(dir)
	if err != nil {
		t.Skipf("no guarded filesystem: %v", err)
	}
	probe, err := stageGuardedCreate(dirFD)
	dirFD.Close()
	if err != nil {
		t.Skipf("no anonymous staging: %v", err)
	}
	probe.Close()
	grant := addGrant(t, receiver, SyncGrant{Name: "broker-receive", Peer: "A", Root: dir})
	payload := []byte("reviewed create")
	sum := sha256.Sum256(payload)
	n := int64(len(payload))
	items := []localCreateBatchItem{}
	for _, name := range []string{"first.txt", "second.txt", "third.txt"} {
		items = append(items, localCreateBatchItem{Path: name, Size: &n, Digest: hex.EncodeToString(sum[:])})
	}
	q := localCreateBatchRequest{Peer: "B", Pin: receiver.status.Fingerprint, localCreateBatchPlan: localCreateBatchPlan{Grant: grant.Name, Revision: grant.Revision, Items: items}}
	wire, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	code, reply := callControl(sender, http.MethodPost, localPrepareCreateBatch, wire)
	if code != 200 {
		t.Fatalf("prepare: %d %s", code, reply)
	}
	var offer localCreateBatchOffer
	if json.Unmarshal(reply, &offer) != nil || !validReceivingFingerprint(offer.Token) || !validLocalBatchResultIDs(offer.IDs, 3) {
		t.Fatal("invalid offer")
	}
	apply := func(idx, want int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPut, "http://"+sender.addr+localApplyCreateBatch, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+sender.token)
		req.Header.Set(syncCreateTokenHeader, offer.Token)
		req.Header.Set(localBatchIndexHeader, strconv.Itoa(idx))
		res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("apply %d: %d %s", idx, res.StatusCode, b)
		}
	}
	apply(0, 201)
	if err := os.WriteFile(filepath.Join(dir, "second.txt"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	apply(1, 409)
	apply(2, 409)
	for name, want := range map[string]string{"first.txt": string(payload), "second.txt": "existing"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatalf("unexpected %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "third.txt")); !os.IsNotExist(err) {
		t.Fatalf("third item not unsent: %v", err)
	}
}
