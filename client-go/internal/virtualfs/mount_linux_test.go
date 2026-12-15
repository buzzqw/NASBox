//go:build linux

package virtualfs

import (
	"os"
	"path/filepath"
	"testing"
)

// requireFuseTest gates the real-mount tests: CI runners typically lack
// usable FUSE privileges (mount succeeds via the helper but operations
// hang), so these run only when explicitly opted in.
func requireFuseTest(t *testing.T) {
	t.Helper()
	if os.Getenv("NASBOX_TEST_FUSE") == "" {
		t.Skip("test FUSE opt-in: imposta NASBOX_TEST_FUSE=1 per eseguirlo")
	}
}

// End-to-end: listing/stat must not fetch; reading a file fetches once.
func TestMountReadOnlyFetchOnOpen(t *testing.T) {
	requireFuseTest(t)
	fetch := &fakeFetch{
		contents: map[string]string{"docs/readme.txt": "hello", "root.txt": "abc"},
		calls:    map[string]int{},
	}
	cache := t.TempDir()
	fsys, err := New([]Entry{
		{Path: "docs/readme.txt", Size: 5, MTimeNS: 1700000000000000000},
		{Path: "root.txt", Size: 3, MTimeNS: 1700000000000000000},
	}, Options{BackingDir: cache, SeparateCache: true, ReadOnly: true, Fetch: fetch.fetch(cache)})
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

// Read-write mount over a backing directory (the real synced folder in
// production): creates/writes land in the backing tree, virtual-only
// files materialize on open, rename/unlink/truncate work through FUSE.
func TestMountReadWriteBackingSync(t *testing.T) {
	requireFuseTest(t)
	backing := t.TempDir()
	fetch := &fakeFetch{
		contents: map[string]string{
			"docs/readme.txt": "hello",
			"gone.txt":        "gone-data",
			"del.txt":         "delete-me",
			"root.txt":        "abc",
		},
		calls: map[string]int{},
	}
	var unlinked []string
	fsys, err := New([]Entry{
		{Path: "docs/readme.txt", Size: 5, MTimeNS: 1700000000000000000},
		{Path: "gone.txt", Size: 9, MTimeNS: 1700000000000000000},
		{Path: "del.txt", Size: 9, MTimeNS: 1700000000000000000},
		{Path: "root.txt", Size: 3, MTimeNS: 1700000000000000000},
	}, Options{BackingDir: backing, Fetch: fetch.fetch(backing), OnUnlink: func(rel string) {
		unlinked = append(unlinked, rel)
	}})
	if err != nil {
		t.Fatal(err)
	}
	mnt := filepath.Join(t.TempDir(), "mnt")
	handle, err := fsys.Mount(mnt)
	if err != nil {
		t.Skipf("FUSE non disponibile in questo ambiente: %v", err)
	}
	defer handle.Unmount()

	// Create a new directory + file through the mount: lands in backing.
	if err := os.Mkdir(filepath.Join(mnt, "newdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mnt, "newdir", "file.txt"), []byte("nuovo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(backing, "newdir", "file.txt")); err != nil || string(content) != "nuovo" {
		t.Fatalf("backing file: %q err=%v", content, err)
	}
	// Read a virtual-only file (materializes), then append through mount.
	if content, err := os.ReadFile(filepath.Join(mnt, "docs", "readme.txt")); err != nil || string(content) != "hello" {
		t.Fatalf("virtual read: %q err=%v", content, err)
	}
	f, err := os.OpenFile(filepath.Join(mnt, "docs", "readme.txt"), os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() // before the deferred Unmount (LIFO)
	if _, err := f.WriteString("!"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(backing, "docs", "readme.txt")); err != nil || string(content) != "hello!" {
		t.Fatalf("backing after append: %q err=%v", content, err)
	}
	// Truncate through the mount.
	if err := os.Truncate(filepath.Join(mnt, "docs", "readme.txt"), 2); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(backing, "docs", "readme.txt")); err != nil || info.Size() != 2 {
		t.Fatalf("backing after truncate: size err=%v info=%v", err, info)
	}
	// Rename a virtual-only file: materializes then renames in backing.
	if err := os.Rename(filepath.Join(mnt, "gone.txt"), filepath.Join(mnt, "renamed.txt")); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(backing, "renamed.txt")); err != nil || string(content) != "gone-data" {
		t.Fatalf("renamed backing: %q err=%v", content, err)
	}
	if _, err := os.Stat(filepath.Join(mnt, "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("gone.txt must disappear from the mount, stat err=%v", err)
	}
	// Unlink a virtual-only file: gone from listing and backing.
	if err := os.Remove(filepath.Join(mnt, "del.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(backing, "del.txt")); !os.IsNotExist(err) {
		t.Fatalf("del.txt backing must be gone, stat err=%v", err)
	}
	entries, err := os.ReadDir(mnt)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == "del.txt" || e.Name() == "gone.txt" {
			t.Fatalf("deleted/renamed file reappeared in listing: %v", e.Name())
		}
	}
	// Engine-integrated unlink: no materialization fetch for del.txt, and
	// the OnUnlink hook fired exactly once with its path.
	if len(unlinked) != 1 || unlinked[0] != "del.txt" {
		t.Fatalf("OnUnlink calls: %v", unlinked)
	}
	fetch.mu.Lock()
	delFetches := fetch.calls["del.txt"]
	fetch.mu.Unlock()
	if delFetches != 0 {
		t.Fatalf("virtual-only unlink must not fetch, got %d fetches", delFetches)
	}
}
