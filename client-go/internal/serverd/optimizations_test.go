package serverd

import (
	"os"
	"testing"
	"time"
)

func TestNextMaintenanceDelayAlignsWithScrubWindow(t *testing.T) {
	ctx := &Context{
		Config: map[string]string{"CHUNK_SCRUB_HOUR": "3", "CHUNK_SCRUB_WINDOW_HOURS": "5"},
		Now: func() time.Time {
			return time.Date(2026, 11, 29, 8, 19, 0, 0, time.Local)
		},
	}
	// A daemon started at 08:19 used to fire at 08:19/20:19 forever, never
	// entering the 03:00-07:59 window: GC and fsck were never executed.
	want := 18*time.Hour + 41*time.Minute
	if got := nextMaintenanceDelay(ctx, 12*time.Hour); got != want {
		t.Fatalf("primo passo tra %v, atteso %v", got, want)
	}
	ctx.Now = func() time.Time { return time.Date(2026, 11, 29, 2, 0, 0, 0, time.Local) }
	if got := nextMaintenanceDelay(ctx, 12*time.Hour); got != time.Hour {
		t.Fatalf("prima delle 03:00 il passo deve essere tra un'ora, ottengo %v", got)
	}
	ctx.Config["CHUNK_SCRUB_WINDOW_HOURS"] = "0"
	ctx.Now = func() time.Time { return time.Date(2026, 11, 29, 8, 19, 0, 0, time.Local) }
	if got := nextMaintenanceDelay(ctx, 12*time.Hour); got != 12*time.Hour {
		t.Fatalf("senza finestra resta la cadenza configurata: %v", got)
	}
}

func TestFsckRepairKeepsChunkReferencedBySnapshot(t *testing.T) {
	store, _ := NewChunkStore(t.TempDir())
	bad, _ := store.Put([]byte("da rovinare"))
	if err := os.WriteFile(store.objectPath(bad), []byte("rovinato"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := &Snapshot{ID: "s", Files: []SnapshotFile{{Path: "a", Chunks: []string{bad}}}}
	if err := store.SaveSnapshot(snap); err != nil {
		t.Fatal(err)
	}
	report, err := store.Fsck(true)
	if err != nil {
		t.Fatal(err)
	}
	if !fileExists(store.objectPath(bad)) {
		t.Fatal("un chunk corrotto ma referenziato da uno snapshot non va rimosso")
	}
	if report.Repaired != 0 {
		t.Fatalf("non si doveva riparare nulla: %+v", report)
	}
}

func TestLogRetentionPrunesOldRotatedLogs(t *testing.T) {
	ctx, _ := newWebTestContext(t, "")
	ctx.Config["LOG_RETENTION_DAYS"] = "7"
	p := ctx.paths()
	old := p.ServerLog + ".1"
	if err := os.WriteFile(old, []byte("vecchio log"), 0o600); err != nil {
		t.Fatal(err)
	}
	ageFile(t, old, 10*24*time.Hour)
	ctx.maintainStateFiles()
	if fileExists(old) {
		t.Fatal("il log ruotato più vecchio di LOG_RETENTION_DAYS va rimosso")
	}
}
