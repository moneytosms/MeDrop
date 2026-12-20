package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPeerSyncExclusions(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	test := func(name, content string, ok bool) {
		t.Helper()
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := peerSyncExclusions(source, name, []string{"directory"})
		if !ok {
			if err == nil {
				t.Fatal("accepted an invalid ignore file")
			}
			return
		}
		if err != nil || !reflect.DeepEqual(got, []string{"directory", "*.tmp"}) {
			t.Fatalf("got %v, %v", got, err)
		}
	}
	test(filepath.Join(base, "ignore"), "# comment\n\n *.tmp\r\n", true)
	test(filepath.Join(base, "ignore"), "**/tmp", false)
	test(filepath.Join(source, "ignore"), "*.tmp", false)
}
