package maintenance

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunPrunesOnlyOldStateBackups(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	stateDir := filepath.Join(base, "sync-daemon")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(stateDir, "sync-state.sqlite3.pre-go-20261124")
	fresh := filepath.Join(stateDir, "sync-state.sqlite3.pre-1.34.1")
	for _, path := range []string{old, fresh} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stamp := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(old, stamp, stamp); err != nil {
		t.Fatal(err)
	}

	result := Run()
	if result.StateBackups != 1 {
		t.Fatalf("rimosse %d copie, attesa 1", result.StateBackups)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("la copia vecchia deve sparire")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("la copia recente deve restare")
	}
}
