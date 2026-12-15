//go:build linux

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAutoEvictSkipsOpenHandleThenRetriesLater(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	now := time.Now()
	t0 := now.Add(-48 * time.Hour)
	materializedBaseline(t, repo, store, "open.txt", "data", t0)
	touchTestFile(t, root, "open.txt", "data", t0)
	if err := store.MarkVirtualMaterialized(repo, "open.txt", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{"open.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"open.txt"}, t0, 24); err != nil {
		t.Fatal(err)
	}
	backing := filepath.Join(root, "open.txt")
	holder, err := os.Open(backing)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		t.Skipf("flock unsupported on this filesystem: %v", err)
	}
	done, skipped, failures := AutoEvictVirtualFiles(cfg, store, now)
	if len(done) != 0 {
		t.Fatalf("open file must not be evicted: done=%v failures=%v", done, failures)
	}
	if len(skipped) != 1 || skipped[0] != "open.txt" {
		t.Fatalf("open file must be skipped: %v", skipped)
	}
	if len(failures) != 0 {
		t.Fatalf("open handle must be skipped silently, failures=%v", failures)
	}
	if _, err := os.Stat(backing); err != nil {
		t.Fatalf("open backing must remain: %v", err)
	}
	if snapshot, _ := store.VirtualMaterializedSnapshot(repo); len(snapshot) != 1 {
		t.Fatalf("row must remain to retry later: %+v", snapshot)
	}

	// Manual evict reports the open-handle condition as a failure.
	manualDone, manualFailures := EvictVirtualFiles(cfg, store, []string{"open.txt"})
	if len(manualDone) != 0 || !strings.Contains(manualFailures["open.txt"], "file aperto") {
		t.Fatalf("manual evict must refuse open file: done=%v failures=%v", manualDone, manualFailures)
	}

	// Releasing the handle makes the next pass evict it.
	_ = syscall.Flock(int(holder.Fd()), syscall.LOCK_UN)
	_ = holder.Close()
	done, skipped, failures = AutoEvictVirtualFiles(cfg, store, now)
	if len(done) != 1 || done[0] != "open.txt" || len(skipped) != 0 || len(failures) != 0 {
		t.Fatalf("later pass must evict: done=%v skipped=%v failures=%v", done, skipped, failures)
	}
	if _, err := os.Stat(backing); !os.IsNotExist(err) {
		t.Fatalf("backing must be gone after retry: %v", err)
	}
}
