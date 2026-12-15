package virtualfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnMaterializedFiresAfterSuccessfulFetchOnly(t *testing.T) {
	cache := t.TempDir()
	fetch := &fakeFetch{contents: map[string]string{"docs/readme.txt": "hello"}, calls: map[string]int{}}
	var calls int
	var got Entry
	fsys, err := New([]Entry{
		{Path: "docs/readme.txt", Size: 5, MTimeNS: 1700000000000000000},
	}, Options{
		BackingDir:    cache,
		SeparateCache: true,
		Fetch:         fetch.fetch(cache),
		OnMaterialized: func(rel string, e Entry) {
			calls++
			got = e
			got.Path = rel
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.EnsureCached("docs/readme.txt"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || got.Path != "docs/readme.txt" || got.Size != 5 || got.Digest == "" {
		t.Fatalf("OnMaterialized first fetch: calls=%d entry=%+v", calls, got)
	}
	if _, err := fsys.EnsureCached("docs/readme.txt"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("OnMaterialized must not fire on cache hit: calls=%d", calls)
	}
	if info, err := os.Stat(filepath.Join(cache, "docs", "readme.txt")); err != nil || info.Size() != 5 {
		t.Fatalf("backing file: %v %v", info, err)
	}
}
