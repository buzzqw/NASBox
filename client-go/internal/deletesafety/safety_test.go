package deletesafety

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasbox-go/internal/config"
)

func TestCumulativeGuardAndConfirm(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := config.New("")
	cfg.Set("delete_enabled", true, false)
	cfg.Set("max_delete_files_per_window", float64(10), false)
	guard := New()
	if err := guard.Record(cfg, 6, "download"); err != nil {
		t.Fatal(err)
	}
	if err := guard.Check(cfg, 5, "download"); err == nil {
		t.Fatal("cumulative limit should block")
	}
	if _, err := guard.Confirm(cfg); err != nil {
		t.Fatal(err)
	}
	if err := guard.Check(cfg, 5, "download"); err != nil {
		t.Fatalf("confirmation should allow the batch: %v", err)
	}
	snapshot := guard.Snapshot(cfg)
	if snapshot.Used != 6 || snapshot.Limit != 10 || !snapshot.Confirmed {
		t.Fatalf("bad snapshot: %+v", snapshot)
	}
}

func TestCorruptStateFailsClosedAndConfirmQuarantines(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	cfg := config.New("")
	cfg.Set("delete_enabled", true, false)
	cfg.Set("max_delete_files_per_window", float64(10), false)
	guard := New()
	statePath := filepath.Join(base, "sync-daemon", "delete-safety.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("{corrotto"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Check must refuse (fail-closed), not silently restart from zero.
	err := guard.Check(cfg, 1, "sync")
	if err == nil {
		t.Fatal("corrupt state: Check must fail closed")
	}
	if _, ok := err.(*BlockedError); ok {
		t.Fatalf("corrupt state must surface as an error, not a plain block: %v", err)
	}
	// Record must refuse to overwrite the corrupt file.
	if err := guard.Record(cfg, 1, "sync"); err == nil {
		t.Fatal("corrupt state: Record must fail instead of overwriting")
	}
	if content, _ := os.ReadFile(statePath); string(content) != "{corrotto" {
		t.Fatalf("corrupt file must be preserved until Confirm, got %q", content)
	}
	if guard.IsConfirmed() {
		t.Fatal("corrupt state: no confirmation may be reported")
	}
	snapshot := guard.Snapshot(cfg)
	if snapshot.Remaining != 0 || snapshot.Used != snapshot.Limit {
		t.Fatalf("corrupt state snapshot must report the budget exhausted: %+v", snapshot)
	}
	// Confirm is the recovery path: quarantine the bad file, then proceed.
	if _, err := guard.Confirm(cfg); err != nil {
		t.Fatalf("Confirm should recover from corrupt state: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(statePath))
	if err != nil {
		t.Fatal(err)
	}
	quarantined := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "delete-safety.json.corrupt-") {
			quarantined = true
		}
	}
	if !quarantined {
		t.Fatal("corrupt state file must be quarantined, not overwritten")
	}
	if err := guard.Check(cfg, 50, "sync"); err != nil {
		t.Fatalf("after Confirm the explicit confirmation must allow the batch: %v", err)
	}
}

func TestTwoGuardsComposeViaDiskState(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := config.New("")
	cfg.Set("delete_enabled", true, false)
	cfg.Set("max_delete_files_per_window", float64(10), false)
	first, second := New(), New()
	if err := first.Record(cfg, 4, "sync"); err != nil {
		t.Fatal(err)
	}
	if err := second.Record(cfg, 4, "sync"); err != nil {
		t.Fatal(err)
	}
	// 4 + 4 + 3 = 11 > 10: the second guard's history must be visible to the first.
	if err := first.Check(cfg, 3, "sync"); err == nil {
		t.Fatal("combined history across instances must block the batch")
	}
}

func TestIsConfirmedFollowsConfirmationWindow(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := config.New("")
	guard := New()
	if guard.IsConfirmed() {
		t.Fatal("nessuna conferma all'inizio")
	}
	if _, err := guard.Confirm(cfg); err != nil {
		t.Fatal(err)
	}
	if !guard.IsConfirmed() {
		t.Fatal("conferma attiva dopo Confirm")
	}
}
