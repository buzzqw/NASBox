package virtualfs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newReadWriteFS(t *testing.T, fetch *fakeFetch) *FS {
	t.Helper()
	backing := t.TempDir()
	fsys, err := New([]Entry{
		{Path: "docs/readme.txt", Size: 5, MTimeNS: 1700000000000000000},
		{Path: "docs/other.txt", Size: 5, MTimeNS: 1700000000000000000},
	}, Options{BackingDir: backing, Fetch: fetch.fetch(backing)})
	if err != nil {
		t.Fatal(err)
	}
	return fsys
}

// In the read-write mount the backing is the synced folder: a file whose size
// differs from the index is an edit waiting for upload, never a stale cache.
// Listing the folder used to download the NAS copy over it.
func TestListingFolderKeepsUnsyncedEdit(t *testing.T) {
	fetch := &fakeFetch{
		contents: map[string]string{"docs/readme.txt": "hello", "docs/other.txt": "other"},
		calls:    map[string]int{},
	}
	fsys := newReadWriteFS(t, fetch)
	local := fsys.BackingPath("docs/readme.txt")
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("edited here, not uploaded yet"), 0o644); err != nil {
		t.Fatal(err)
	}
	fsys.PrefetchDir("docs")
	// The online-only sibling is still prefetched: once it is here the
	// background work of this listing has run.
	deadline := time.Now().Add(3 * time.Second)
	for !fsys.Materialized("docs/other.txt") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if data, err := os.ReadFile(local); err != nil || string(data) != "edited here, not uploaded yet" {
		t.Fatalf("modifica locale persa: %q %v", data, err)
	}
	if !fsys.Materialized("docs/other.txt") {
		t.Fatal("il file solo online non è stato precaricato")
	}
}

func TestEnsureCachedKeepsUnsyncedEdit(t *testing.T) {
	fetch := &fakeFetch{contents: map[string]string{"docs/readme.txt": "hello"}, calls: map[string]int{}}
	fsys := newReadWriteFS(t, fetch)
	local := fsys.BackingPath("docs/readme.txt")
	_ = os.MkdirAll(filepath.Dir(local), 0o755)
	if err := os.WriteFile(local, nil, 0o644); err != nil { // truncated by an editor
		t.Fatal(err)
	}
	if _, err := fsys.EnsureCached("docs/readme.txt"); err != nil {
		t.Fatal(err)
	}
	if fetch.calls["docs/readme.txt"] != 0 {
		t.Fatal("un file locale è stato riscaricato sopra la modifica")
	}
}
