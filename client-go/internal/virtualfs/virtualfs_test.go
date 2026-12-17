package virtualfs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

type fakeFetch struct {
	mu       sync.Mutex
	contents map[string]string
	calls    map[string]int
}

func (f *fakeFetch) fetch(cacheDir string) FetchFunc {
	return func(rel string) error {
		f.mu.Lock()
		f.calls[rel]++
		content, ok := f.contents[rel]
		f.mu.Unlock()
		if !ok {
			return fmt.Errorf("contenuto sconosciuto: %s", rel)
		}
		dst := filepath.Join(cacheDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, []byte(content), 0o644)
	}
}

func newTestFS(t *testing.T, fetch *fakeFetch, maxCache int64) *FS {
	t.Helper()
	cache := t.TempDir()
	entries := []Entry{
		{Path: "docs/readme.txt", Size: 5, MTimeNS: 1700000000000000000},
		{Path: "docs/nested/deep.txt", Size: 4, MTimeNS: 1700000000000000000},
		{Path: "root.txt", Size: 3, MTimeNS: 1700000000000000000},
	}
	fsys, err := New(entries, Options{BackingDir: cache, MaxCacheBytes: maxCache, SeparateCache: true, Fetch: fetch.fetch(cache)})
	if err != nil {
		t.Fatal(err)
	}
	return fsys
}

func TestIndexImplicitDirsAndChildren(t *testing.T) {
	fsys := newTestFS(t, &fakeFetch{contents: map[string]string{}, calls: map[string]int{}}, 0)
	if got := fsys.Children("."); len(got) != 2 || got[0] != "docs" || got[1] != "root.txt" {
		t.Fatalf("root children: %v", got)
	}
	if got := fsys.Children("docs"); len(got) != 2 || got[0] != "nested" || got[1] != "readme.txt" {
		t.Fatalf("docs children: %v", got)
	}
	entry, ok := fsys.Meta("docs/nested/deep.txt")
	if !ok || entry.Size != 4 {
		t.Fatalf("deep.txt meta: %+v ok=%v", entry, ok)
	}
	if _, ok := fsys.Meta("docs/nested"); !ok {
		t.Fatalf("implicit dir docs/nested must exist in the index")
	}
}

func TestEnsureCachedFetchesOnce(t *testing.T) {
	fetch := &fakeFetch{contents: map[string]string{"docs/readme.txt": "hello"}, calls: map[string]int{}}
	fsys := newTestFS(t, fetch, 0)
	for i := 0; i < 3; i++ {
		p, err := fsys.EnsureCached("docs/readme.txt")
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(p)
		if err != nil || string(content) != "hello" {
			t.Fatalf("cached content: %q %v", content, err)
		}
	}
	if fetch.calls["docs/readme.txt"] != 1 {
		t.Fatalf("fetch calls = %d, want 1", fetch.calls["docs/readme.txt"])
	}
}

// Accessing an already materialized file must not rewrite backing metadata:
// utimensat changes ctime and wakes the sync watcher on every open/read.
func TestEnsureCachedDoesNotTouchBackingMetadata(t *testing.T) {
	fetch := &fakeFetch{contents: map[string]string{"docs/readme.txt": "hello"}, calls: map[string]int{}}
	fsys := newTestFS(t, fetch, 0)
	if _, err := fsys.EnsureCached("docs/readme.txt"); err != nil {
		t.Fatal(err)
	}
	path := fsys.BackingPath("docs/readme.txt")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := fsys.EnsureCached("docs/readme.txt"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("mtime changed: before=%v after=%v", before.ModTime(), after.ModTime())
	}
	if before.Sys().(*syscall.Stat_t).Ctim != after.Sys().(*syscall.Stat_t).Ctim {
		t.Fatalf("ctime changed: before=%v after=%v (touch wrote timestamps)", before.Sys(), after.Sys())
	}
}

func TestEnsureCachedAcceptsChangedRemoteContent(t *testing.T) {
	// Index says 3 bytes, the NAS now has 7: a successful fetch is
	// trusted (the backend verified it) and the index entry is refreshed
	// instead of failing every open with EIO.
	fetch := &fakeFetch{contents: map[string]string{"root.txt": "changed"}, calls: map[string]int{}}
	fsys := newTestFS(t, fetch, 0)
	p, err := fsys.EnsureCached("root.txt")
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(p)
	if err != nil || string(content) != "changed" {
		t.Fatalf("content: %q err=%v", content, err)
	}
	if entry, _ := fsys.Meta("root.txt"); entry.Size != 7 {
		t.Fatalf("index size must be refreshed to 7, got %d", entry.Size)
	}
	// Second open is a cache hit with the refreshed size (no refetch).
	if _, err := fsys.EnsureCached("root.txt"); err != nil {
		t.Fatal(err)
	}
	if fetch.calls["root.txt"] != 1 {
		t.Fatalf("calls=%d, want 1", fetch.calls["root.txt"])
	}
}

func TestEnsureCachedRefetchesOnSizeMismatch(t *testing.T) {
	fetch := &fakeFetch{contents: map[string]string{"root.txt": "abc"}, calls: map[string]int{}}
	fsys := newTestFS(t, fetch, 0)
	p, err := fsys.EnsureCached("root.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("corrotto!"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.EnsureCached("root.txt"); err != nil {
		t.Fatal(err)
	}
	if fetch.calls["root.txt"] != 2 {
		t.Fatalf("size mismatch must refetch: calls=%d", fetch.calls["root.txt"])
	}
}

func TestEvictionOldestFirstSkipsOpen(t *testing.T) {
	contents := map[string]string{
		"a.txt": "aaaa", "b.txt": "bbbb", "c.txt": "cccc",
	}
	// Sizes in the index must match contents for EnsureCached validation:
	// build a dedicated FS instead of the shared fixture.
	cache := t.TempDir()
	fetch := &fakeFetch{contents: contents, calls: map[string]int{}}
	fsys, err := New([]Entry{
		{Path: "a.txt", Size: 4}, {Path: "b.txt", Size: 4}, {Path: "c.txt", Size: 4},
	}, Options{BackingDir: cache, MaxCacheBytes: 8, SeparateCache: true, Fetch: fetch.fetch(cache)}) // cap = 2 files
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	setAccess := func(rel string, ago time.Duration) {
		fsys.mu.Lock()
		fsys.lastAccess[rel] = now.Add(-ago)
		fsys.mu.Unlock()
	}
	if _, err := fsys.EnsureCached("a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.EnsureCached("b.txt"); err != nil {
		t.Fatal(err)
	}
	setAccess("a.txt", 0)         // a accessed most recently
	setAccess("b.txt", time.Hour) // b is oldest
	fsys.MarkOpen("b.txt")        // ...but open: eviction must skip it
	if _, err := fsys.EnsureCached("c.txt"); err != nil {
		t.Fatal(err)
	}
	// Cap exceeded (3 files > 8 bytes): b is open, so a (next oldest) goes.
	if _, err := os.Stat(fsys.CachePath("a.txt")); !os.IsNotExist(err) {
		t.Fatalf("a.txt should have been evicted, stat err=%v", err)
	}
	if _, err := os.Stat(fsys.CachePath("b.txt")); err != nil {
		t.Fatalf("open b.txt must survive eviction: %v", err)
	}
	if _, err := os.Stat(fsys.CachePath("c.txt")); err != nil {
		t.Fatalf("fresh c.txt must be cached: %v", err)
	}
}

// A slow fetch must not block the caller (a FUSE Open) forever: the
// bounded call times out, the background fetch still lands in the
// cache, and the next call succeeds immediately.
func TestEnsureCachedBoundedTimeout(t *testing.T) {
	cache := t.TempDir()
	fsys, err := New(
		[]Entry{{Path: "docs/readme.txt", Size: 5, MTimeNS: 1700000000000000000}},
		Options{BackingDir: cache, SeparateCache: true, Fetch: func(rel string) error {
			time.Sleep(400 * time.Millisecond)
			dst := filepath.Join(cache, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			return os.WriteFile(dst, []byte("hello"), 0o644)
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.EnsureCachedBounded("docs/readme.txt", 30*time.Millisecond); !errors.Is(err, ErrFetchTimeout) {
		t.Fatalf("atteso ErrFetchTimeout, ottenuto %v", err)
	}
	// The background fetch completes and is shared via the per-file lock.
	deadline := time.Now().Add(5 * time.Second)
	for {
		path, err := fsys.EnsureCachedBounded("docs/readme.txt", 2*time.Second)
		if err == nil {
			if path == "" {
				t.Fatal("percorso vuoto dopo fetch completato")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fetch in background mai completato: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestPrefetchDirFetchesOnlineOnlyChildren(t *testing.T) {
	fetch := &fakeFetch{contents: map[string]string{
		"docs/readme.txt":       "hello",
		"docs/nested/deep.txt":  "deep",
		"docs/nested/other.txt": "other",
		"root.txt":              "root",
	}, calls: map[string]int{}}
	cache := t.TempDir()
	fsys, err := New([]Entry{
		{Path: "docs/readme.txt", Size: 5, MTimeNS: 1700000000000000000},
		{Path: "docs/big.iso", Size: 2 << 20, MTimeNS: 1700000000000000000},
		{Path: "docs/nested/deep.txt", Size: 4, MTimeNS: 1700000000000000000},
		{Path: "docs/nested/other.txt", Size: 5, MTimeNS: 1700000000000000000},
		{Path: "root.txt", Size: 4, MTimeNS: 1700000000000000000},
	}, Options{BackingDir: cache, SeparateCache: true, Fetch: fetch.fetch(cache)})
	if err != nil {
		t.Fatal(err)
	}
	fsys.PrefetchDir("docs")
	deadline := time.Now().Add(5 * time.Second)
	for {
		fetch.mu.Lock()
		done := fetch.calls["docs/readme.txt"] >= 1
		fetch.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("prefetch non ha scaricato docs/readme.txt (chiamate: %v)", fetch.calls)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Only direct children: the nested files and the root file stay cold.
	// Large files are never prefetched: opening a folder of media must not
	// start massive background downloads.
	fetch.mu.Lock()
	defer fetch.mu.Unlock()
	if fetch.calls["docs/nested/deep.txt"] != 0 || fetch.calls["root.txt"] != 0 {
		t.Fatalf("prefetch deve limitarsi ai figli diretti: %v", fetch.calls)
	}
	if fetch.calls["docs/big.iso"] != 0 {
		t.Fatalf("prefetch non deve scaricare file grandi: %v", fetch.calls)
	}
}

func TestNewRejectsBadPaths(t *testing.T) {
	for _, bad := range []string{"", ".", "/abs", "../x", "a/../b", "a//b", "a\\b"} {
		if _, err := New([]Entry{{Path: bad}}, Options{BackingDir: t.TempDir(), Fetch: func(string) error { return nil }}); err == nil {
			t.Fatalf("path %q must be rejected", bad)
		}
	}
}

// A single directory with many entries must index quickly (addChild used a
// linear duplicate scan, quadratic in the directory size) and keep the
// children sorted and de-duplicated.
func TestLoadIndexLargeDirectory(t *testing.T) {
	const n = 40000
	entries := make([]Entry, 0, n+1)
	for i := 0; i < n; i++ {
		entries = append(entries, Entry{Path: fmt.Sprintf("big/f%06d.txt", i), Size: 1})
	}
	entries = append(entries, Entry{Path: "big/f000000.txt", Size: 1}) // duplicate
	start := time.Now()
	f, err := New(entries, Options{BackingDir: t.TempDir(), Fetch: func(string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("indicizzazione troppo lenta: %v", d)
	}
	got := f.IndexChildren("big")
	if len(got) != n || got[0] != "f000000.txt" || got[n-1] != fmt.Sprintf("f%06d.txt", n-1) {
		t.Fatalf("figli: len=%d", len(got))
	}
}

func TestNotifyIndexChanges(t *testing.T) {
	oldIdx := map[string]meta{
		".":      {isDir: true},
		"gone":   {digest: "a", size: 1},
		"same":   {digest: "b", size: 2},
		"edited": {digest: "c", size: 3},
	}
	newIdx := map[string]meta{
		".":      {isDir: true},
		"same":   {digest: "b", size: 2},
		"edited": {digest: "d", size: 3},
		"fresh":  {digest: "e", size: 4},
	}
	got := map[string]bool{}
	notifyIndexChanges(func(rel string, removed bool) { got[rel] = removed }, oldIdx, newIdx)
	want := map[string]bool{"gone": true, "edited": false, "fresh": false}
	if len(got) != len(want) {
		t.Fatalf("notifiche %v, attese %v", got, want)
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Fatalf("notifiche %v, attese %v", got, want)
		}
	}
}
