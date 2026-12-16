package watch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatcherEmitsChangedPath(t *testing.T) {
	root := t.TempDir()
	w := New(root, 50*time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)
	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case path := <-w.Events():
		if path != "a.txt" {
			t.Fatalf("unexpected path %q", path)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event received")
	}
}

func TestWatcherIgnoresTimestampOnlyChanges(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := New(root, 50*time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)
	time.Sleep(100 * time.Millisecond)
	now := time.Now()
	if err := os.Chtimes(filepath.Join(root, "a.txt"), now, now); err != nil {
		t.Fatal(err)
	}
	select {
	case path := <-w.Events():
		t.Fatalf("timestamp-only change emitted %q", path)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestWatcherAddsWatchForNewDirectorySubtree(t *testing.T) {
	root := t.TempDir()
	w := New(root, 50*time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)
	time.Sleep(100 * time.Millisecond)
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// Wait for the directory event, then create a file inside it: it must be
	// seen because the new subtree was added without re-walking the root.
	deadline := time.After(3 * time.Second)
	for {
		select {
		case path := <-w.Events():
			if path == "sub" {
				goto write
			}
		case <-deadline:
			t.Fatal("no event for new directory")
		}
	}
write:
	if err := os.WriteFile(filepath.Join(sub, "f.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline = time.After(3 * time.Second)
	for {
		select {
		case path := <-w.Events():
			if path == "sub/f.txt" {
				return
			}
		case <-deadline:
			t.Fatal("no event for file inside new directory")
		}
	}
}
