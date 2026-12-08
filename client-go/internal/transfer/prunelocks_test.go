package transfer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nasbox-go/internal/filelock"
)

func TestPruneStaleDownloadLocksRemovesOnlyOldUnlocked(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	lockDir := filepath.Join(base, "sync-daemon", "download-locks")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, age time.Duration) string {
		path := filepath.Join(lockDir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().Add(-age)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stale := write("stale.lock", 10*24*time.Hour)
	fresh := write("fresh.lock", time.Hour)
	held := write("held.lock", 10*24*time.Hour)

	file, err := os.OpenFile(held, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := filelock.Lock(file, true, true); err != nil {
		t.Skipf("flock non disponibile: %v", err)
	}

	removed, err := PruneStaleDownloadLocks(7 * 24 * time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("rimossi %d lock, atteso 1", removed)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("il lock vecchio e non tenuto deve sparire")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("il lock recente deve restare")
	}
	if _, err := os.Stat(held); err != nil {
		t.Fatal("il lock tenuto da un processo vivo deve restare")
	}
}
