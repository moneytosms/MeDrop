package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestFileOpenCollectorBuffersUntilReadyAndBatches(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "one.txt")
	second := filepath.Join(dir, "two.txt")
	third := filepath.Join(dir, "three.txt")
	for _, p := range []string{first, second, third} {
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var batches [][]string
	done := make(chan struct{}, 4)
	c := newFileOpenCollector(25*time.Millisecond, func(_ context.Context, paths []string) {
		mu.Lock()
		batches = append(batches, paths)
		mu.Unlock()
		done <- struct{}{}
	})
	defer c.stop()

	// Cold start: files arrive before OnStartup provides context.
	c.add(first)
	c.add(second)
	c.add(first)
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	if len(batches) != 0 {
		mu.Unlock()
		t.Fatalf("delivered before ready: %v", batches)
	}
	mu.Unlock()

	c.setReady(context.Background())
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cold-start batch")
	}

	// Already running: separate burst arrives later.
	c.add(third)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for second batch")
	}

	mu.Lock()
	defer mu.Unlock()
	want := [][]string{{first, second}, {third}}
	if !reflect.DeepEqual(batches, want) {
		t.Fatalf("batches = %v, want %v", batches, want)
	}
}

func TestFileOpenCollectorValidatesAndDrainsInitialSelection(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "valid.txt")
	if err := os.WriteFile(valid, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(valid, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	var delivered [][]string
	c := newFileOpenCollector(time.Hour, func(_ context.Context, paths []string) {
		delivered = append(delivered, paths)
	})
	defer c.stop()

	// Invalid item rejects the whole batch (same rule as --share-selection).
	c.add(valid)
	c.add(link)
	c.flush()
	if len(delivered) != 0 {
		t.Fatalf("expected invalid batch to be rejected, got %v", delivered)
	}

	// Valid cold-start file is drained directly into InitialShareSelection.
	a := &App{}
	a.fileOpens = newFileOpenCollector(time.Hour, a.deliverFileOpens)
	defer a.fileOpens.stop()
	a.handleFileOpen(valid)
	a.fileOpens.setReady(nil)

	if got := a.InitialShareSelection(); !reflect.DeepEqual(got, []string{valid}) {
		t.Fatalf("InitialShareSelection = %v, want [%s]", got, valid)
	}
	if !a.initialSelectionRead {
		t.Fatal("expected initialSelectionRead to be set")
	}
}
