package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nasbox-go/internal/config"
)

func TestPruneTombstonesOnlyRemovesOldAbsentPaths(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	store, err := Open(config.New(""))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	root := t.TempDir()
	repo := "repo"
	now := time.Now()
	old := now.Add(-200 * 24 * time.Hour)

	_ = store.RecordEntry(repo, "live.txt", EntryState{Digest: "abc", Size: 3, MTimeNS: old.UnixNano()})
	_ = store.RecordEntry(repo, "old-gone.txt", EntryState{MTimeNS: old.UnixNano(), Causal: "dev:1"})
	_ = store.RecordEntry(repo, "recent-gone.txt", EntryState{MTimeNS: now.UnixNano(), Causal: "dev:2"})
	_ = store.RecordEntry(repo, "old-but-here.txt", EntryState{MTimeNS: old.UnixNano(), Causal: "dev:3"})
	if err := os.WriteFile(filepath.Join(root, "old-but-here.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	removed, err := store.PruneTombstones(repo, root, now.Add(-180*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("rimosse %d tombstone, attesa 1", removed)
	}
	entries, err := store.EntrySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := entries["old-gone.txt"]; ok {
		t.Fatal("tombstone vecchia e assente non rimossa")
	}
	for _, path := range []string{"live.txt", "recent-gone.txt", "old-but-here.txt"} {
		if _, ok := entries[path]; !ok {
			t.Fatalf("riga rimossa per errore: %s", path)
		}
	}
}
