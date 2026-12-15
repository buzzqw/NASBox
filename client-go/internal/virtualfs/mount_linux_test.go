//go:build linux

package virtualfs

import (
	"os"
	"path/filepath"
	"testing"
)

// End-to-end: listing/stat must not fetch; reading a file fetches once.
func TestMountReadOnlyFetchOnOpen(t *testing.T) {
	fetch := &fakeFetch{
		contents: map[string]string{"docs/readme.txt": "hello", "root.txt": "abc"},
		calls:    map[string]int{},
	}
	cache := t.TempDir()
	fsys, err := New([]Entry{
		{Path: "docs/readme.txt", Size: 5, MTimeNS: 1700000000000000000},
		{Path: "root.txt", Size: 3, MTimeNS: 1700000000000000000},
	}, cache, 0, fetch.fetch(cache))
	if err != nil {
		t.Fatal(err)
	}
	mnt := filepath.Join(t.TempDir(), "mnt")
	handle, err := fsys.Mount(mnt)
	if err != nil {
		t.Skipf("FUSE non disponibile in questo ambiente: %v", err)
	}
	defer handle.Unmount()

	entries, err := os.ReadDir(mnt)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("root entries: %v", entries)
	}
	info, err := os.Stat(filepath.Join(mnt, "docs", "readme.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 5 || info.IsDir() {
		t.Fatalf("stat: size=%d dir=%v", info.Size(), info.IsDir())
	}
	fetch.mu.Lock()
	callsAfterStat := len(fetch.calls)
	fetch.mu.Unlock()
	if callsAfterStat != 0 {
		t.Fatalf("listing/stat must not fetch, got calls=%v", fetch.calls)
	}
	content, err := os.ReadFile(filepath.Join(mnt, "docs", "readme.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "hello" {
		t.Fatalf("content: %q", content)
	}
	if _, err := os.ReadFile(filepath.Join(mnt, "docs", "readme.txt")); err != nil {
		t.Fatal(err)
	}
	fetch.mu.Lock()
	got := fetch.calls["docs/readme.txt"]
	fetch.mu.Unlock()
	if got != 1 {
		t.Fatalf("second read must hit cache: calls=%d", got)
	}
	// Read-only: writes are refused by the kernel (ro mount).
	if err := os.WriteFile(filepath.Join(mnt, "root.txt"), []byte("xx"), 0o644); err == nil {
		t.Fatal("write on the read-only mount must fail")
	}
}
