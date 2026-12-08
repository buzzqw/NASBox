package serverd

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneOldServerBackupsKeepsNewestAndPlainPrev(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "nasbox-server")
	if err := os.WriteFile(binary, []byte("current"), 0o755); err != nil {
		t.Fatal(err)
	}
	makePrev := func(name string, age time.Duration) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().Add(-age)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		return path
	}
	oldest := makePrev("nasbox-server.prev-3.39.4-20261129", 5*24*time.Hour)
	middle := makePrev("nasbox-server.prev-3.39.5-20261130", 3*24*time.Hour)
	newest := makePrev("nasbox-server.prev-3.39.6-20261201", time.Hour)
	plain := makePrev("nasbox-server.prev", time.Hour)

	pruneOldServerBackups(binary)

	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Fatal("il backup piu' vecchio deve sparire")
	}
	for _, path := range []string{middle, newest, plain} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("backup da tenere mancante: %s", path)
		}
	}
}
