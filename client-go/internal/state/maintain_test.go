package state

import (
	"os"
	"path/filepath"
	"testing"

	"nasbox-go/internal/config"
)

func TestMaintainIsThrottledByStamps(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	store, err := Open(config.New(""))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	dir, _ := stateDirectory()
	optimize := filepath.Join(dir, "db-optimize.stamp")
	if _, err := os.Stat(optimize); err != nil {
		t.Fatalf("Prima apertura deve aggiornare le statistiche: %v", err)
	}
	// Un veto artificiale: la seconda chiamata nello stesso giorno non deve
	// riscrivere lo stamp, quindi la manutenzione resta economica.
	info, _ := os.Stat(optimize)
	store.Maintain()
	again, _ := os.Stat(optimize)
	if !again.ModTime().Equal(info.ModTime()) {
		t.Fatal("la manutenzione non è stata limitata dallo stamp giornaliero")
	}
	if _, err := os.Stat(filepath.Join(dir, "db-vacuum.stamp")); err == nil {
		t.Fatal("un DB appena creato non deve essere vacuumizzato")
	}
}
