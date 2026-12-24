package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Mixed sizes cover the direct small-file path, empty files and the resume
// probe, all sharing one job.
func TestFolderSendsInParallelWithExactBytes(t *testing.T) {
	a, b := startDaemonPair(t)
	src := canonicalTempDir(t)
	want := map[string][]byte{}
	for i := range 40 {
		size := []int{0, 17, 4096, directSendLimit, directSendLimit + 1, 300_000}[i%6]
		name := fmt.Sprintf("file-%02d.bin", i)
		want[name] = bytes.Repeat([]byte{byte(i + 1)}, size)
		if err := os.WriteFile(filepath.Join(src, name), want[name], 0600); err != nil {
			t.Fatal(err)
		}
	}
	var job Job
	raw := post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "file", "paths": []string{src}}, 202)
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		_, body := callControl(a, "GET", "/v1/queue", nil)
		var queue []Job
		if err := json.Unmarshal(body, &queue); err != nil {
			t.Fatal(err)
		}
		if len(queue) == 1 && queue[0].Status == "complete" {
			if len(queue[0].Results) != len(want) {
				t.Fatalf("%d results for %d files", len(queue[0].Results), len(want))
			}
			for i, r := range queue[0].Results {
				if r.Name != queue[0].Files[i].Name || r.Outcome == "" {
					t.Fatalf("result %d does not describe its file: %+v", i, r)
				}
			}
			break
		}
		if len(queue) == 1 && queue[0].Attempts > 0 || time.Now().After(deadline) {
			t.Fatalf("folder did not finish on the first attempt: %+v", queue)
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, body := callControl(b, "GET", "/v1/inbox", nil)
	var inbox []Item
	if err := json.Unmarshal(body, &inbox); err != nil {
		t.Fatal(err)
	}
	if len(inbox) != len(want) {
		t.Fatalf("received %d of %d files", len(inbox), len(want))
	}
	for _, item := range inbox {
		got, err := os.ReadFile(filepath.Join(b.dir, item.Path))
		if err != nil || !bytes.Equal(got, want[item.Name]) {
			t.Fatalf("%s arrived with different bytes: %v", item.Name, err)
		}
	}
}
