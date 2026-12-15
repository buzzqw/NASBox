//go:build linux

package virtualfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpenFiresOnAccessAndFlockProtectsBacking(t *testing.T) {
	backing := t.TempDir()
	fetch := &fakeFetch{contents: map[string]string{"root.txt": "abc"}, calls: map[string]int{}}
	materialized := 0
	accesses := 0
	var lastAccess string
	fsys, err := New([]Entry{
		{Path: "root.txt", Size: 3, MTimeNS: 1700000000000000000},
	}, Options{
		BackingDir: backing,
		Fetch:      fetch.fetch(backing),
		OnMaterialized: func(rel string, e Entry) {
			materialized++
		},
		OnAccess: func(rel string) {
			accesses++
			lastAccess = rel
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	node := &vnode{fs: fsys, rel: "root.txt"}
	ctx := context.Background()

	// Virtual-only open: materialize (OnMaterialized) then serve (OnAccess).
	handle, _, errno := node.Open(ctx, syscall.O_RDONLY)
	if errno != 0 {
		t.Fatalf("first open failed: %v", errno)
	}
	if materialized != 1 || accesses != 1 || lastAccess != "root.txt" {
		t.Fatalf("first open hooks: materialized=%d accesses=%d last=%q", materialized, accesses, lastAccess)
	}
	// The open handle holds a shared flock, so an exclusive non-blocking
	// lock from the engine must fail with EWOULDBLOCK.
	check, err := os.Open(fsys.BackingPath("root.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(check.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		_ = syscall.Flock(int(check.Fd()), syscall.LOCK_UN)
		t.Fatal("open handle must hold a shared flock")
	} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("unexpected flock error: %v", err)
	}
	_ = check.Close()
	if fh, ok := handle.(*fileHandle); ok {
		_ = fh.Release(ctx)
	} else {
		t.Fatal("unexpected handle type")
	}
	// After release the exclusive lock succeeds.
	check, err = os.Open(fsys.BackingPath("root.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(check.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("lock must be released after close: %v", err)
	}
	_ = syscall.Flock(int(check.Fd()), syscall.LOCK_UN)
	_ = check.Close()

	// Already-materialized open: no new materialization, OnAccess still fires.
	handle, _, errno = node.Open(ctx, syscall.O_RDONLY)
	if errno != 0 {
		t.Fatalf("second open failed: %v", errno)
	}
	if materialized != 1 || accesses != 2 {
		t.Fatalf("already-materialized open hooks: materialized=%d accesses=%d", materialized, accesses)
	}
	if fh, ok := handle.(*fileHandle); ok {
		_ = fh.Release(ctx)
	}

	// Write open also fires OnAccess.
	handle, _, errno = node.Open(ctx, syscall.O_WRONLY)
	if errno != 0 {
		t.Fatalf("write open failed: %v", errno)
	}
	if accesses != 3 {
		t.Fatalf("write open must fire OnAccess: accesses=%d", accesses)
	}
	if fh, ok := handle.(*fileHandle); ok {
		_ = fh.Release(ctx)
	}
}

func TestRenameFiresOnRenameHookWithSourceAndDestination(t *testing.T) {
	backing := t.TempDir()
	if err := os.WriteFile(filepath.Join(backing, "old.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var gotSrc, gotDst string
	calls := 0
	fsys, err := New([]Entry{
		{Path: "old.txt", Digest: "d", Size: 1, MTimeNS: 1700000000000000000},
	}, Options{
		BackingDir: backing,
		Fetch:      func(string) error { return errors.New("unexpected fetch") },
		OnRename: func(srcRel, dstRel string) {
			calls++
			gotSrc, gotDst = srcRel, dstRel
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	node := &vnode{fs: fsys, rel: "."}
	dstParent := &vnode{fs: fsys, rel: "."}
	if errno := node.Rename(context.Background(), "old.txt", dstParent, "new.txt", 0); errno != 0 {
		t.Fatalf("rename failed: %v", errno)
	}
	if calls != 1 || gotSrc != "old.txt" || gotDst != "new.txt" {
		t.Fatalf("OnRename calls=%d src=%q dst=%q", calls, gotSrc, gotDst)
	}
	if _, err := os.Stat(filepath.Join(backing, "new.txt")); err != nil {
		t.Fatalf("renamed backing missing: %v", err)
	}
}
