package serverd

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	snap := &Snapshot{ID: "1700000000-0000000000000003", Files: []SnapshotFile{{Path: "a", Chunks: []string{bad}}}}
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

func TestPutWithDigestSkipsSecondHash(t *testing.T) {
	store, _ := NewChunkStore(t.TempDir())
	data := []byte("chunk di prova")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	first, err := store.PutWithDigest(digest, data)
	if err != nil || !first {
		t.Fatalf("primo put: nuovo=%v err=%v", first, err)
	}
	second, err := store.PutWithDigest(digest, data)
	if err != nil || second {
		t.Fatalf("secondo put: nuovo=%v err=%v", second, err)
	}
	if _, err := store.PutWithDigest("..", data); err == nil {
		t.Fatal("un digest non valido non deve diventare un percorso")
	}
}

func TestLiveDigestsReadFromIndex(t *testing.T) {
	ctx, _ := newWebTestContext(t, "")
	digest := strings.Repeat("a", 64)
	putRow(ctx, t, "file.txt", digest)
	live, err := ctx.liveDigests()
	if err != nil || !live[digest] {
		t.Fatalf("digest vivo non trovato: %v (%v)", live, err)
	}
}

func TestLiveDigestsMatchRenderedManifest(t *testing.T) {
	ctx, _ := newWebTestContext(t, "")
	for _, path := range []string{"a.txt", "cartella/b.txt"} {
		putRow(ctx, t, path, strings.Repeat("c", 64))
	}
	rows, err := ctx.renderManifest()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, row := range rows {
		fields := strings.Split(row, "\t")
		if len(fields) > 1 && isDigest(fields[1]) {
			want[fields[1]] = true
		}
	}
	got, err := ctx.liveDigests()
	if err != nil || len(got) != len(want) {
		t.Fatalf("digest dall'indice %v, dal manifesto %v (%v)", got, want, err)
	}
	for digest := range want {
		if !got[digest] {
			t.Fatalf("digest %s mancante dalla query SQL", digest)
		}
	}
}

func TestFileStatesParallelHashing(t *testing.T) {
	ctx, share := newWebTestContext(t, "")
	ctx.Config["FILE_STATES_PARALLELISM"] = "4"
	dir := filepath.Join(share, "a", "b")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := []string{}
	for index := 0; index < 12; index++ {
		relative := fmt.Sprintf("a/b/f%d.txt", index)
		if err := os.WriteFile(filepath.Join(share, relative), []byte("contenuto"), 0o600); err != nil {
			t.Fatal(err)
		}
		want = append(want, relative)
	}
	var out bytes.Buffer
	if err := ctx.fileStates("FILE_STATES_V2", want, &out); err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(out.String(), "\x00")
	if len(fields) < 2+len(want)*6 || fields[0] != "FILE_STATES_V2" {
		t.Fatalf("output inatteso: %q", out.String())
	}
	if fields[1] != fmt.Sprint(len(want)) {
		t.Fatalf("conteggio = %q", fields[1])
	}
	for index := range want {
		base := 2 + index*6
		if fields[base] != want[index] || fields[base+1] != "FILE" || !digest64.MatchString(fields[base+2]) {
			t.Fatalf("riga %d errata: %v", index, fields[base:base+6])
		}
	}
}

func TestDatabaseMaintenanceStamp(t *testing.T) {
	ctx, _ := newWebTestContext(t, "")
	ctx.Config["CHUNK_SCRUB_WINDOW_HOURS"] = "0"
	ctx.maintainDatabases()
	stamp := filepath.Join(ctx.paths().Dir, "db-optimize.stamp")
	if _, err := os.Stat(stamp); err != nil {
		t.Fatalf("la manutenzione deve aggiornare le statistiche una volta al giorno: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ctx.paths().Dir, "db-vacuum.stamp")); err == nil {
		t.Fatal("un DB appena creato non deve essere vacuumizzato")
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
