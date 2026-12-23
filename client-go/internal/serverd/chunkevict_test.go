package serverd

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

// seedLiveChunk stores one chunk plus the metadata of a live file made of it,
// both aged, and returns the file digest and the chunk digest.
func seedLiveChunk(t *testing.T, store *ChunkStore, fill byte, size int, age time.Duration) (string, string) {
	t.Helper()
	chunk, err := store.Put(bytes.Repeat([]byte{fill}, size))
	if err != nil {
		t.Fatal(err)
	}
	file := strings.Repeat(string(fill), 64)
	if err := store.SaveFileMeta(file, []string{chunk}); err != nil {
		t.Fatal(err)
	}
	ageFile(t, store.objectPath(chunk), age)
	ageFile(t, store.fileMetaPath(file), age)
	return file, chunk
}

// The bytes of a live file are in the share: under quota pressure its chunks
// are only a cache, and the least recently used ones must go.
func TestChunkGCQuotaEvictsOldestLiveFiles(t *testing.T) {
	store, err := NewChunkStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	live := map[string]bool{}
	files, chunks := []string{}, []string{}
	for index, fill := range []byte{'a', 'b', 'c', 'd'} {
		file, chunk := seedLiveChunk(t, store, fill, 100, time.Duration(40-index)*24*time.Hour)
		live[file] = true
		files, chunks = append(files, file), append(chunks, chunk)
	}
	report, err := store.GC(GCOptions{Live: live, Grace: 24 * time.Hour, MaxBytes: 225})
	if err != nil {
		t.Fatal(err)
	}
	if report.QuotaBlocked || report.BytesAfter != 200 {
		t.Fatalf("eviction sbagliata: %+v", report)
	}
	for index := range files {
		_, metaErr := os.Stat(store.fileMetaPath(files[index]))
		kept := index >= 2
		if store.Has(chunks[index]) != kept || (metaErr == nil) != kept {
			t.Errorf("file %d: chunk=%v meta=%v, atteso %v", index, store.Has(chunks[index]), metaErr == nil, kept)
		}
	}
}

func TestChunkGCEvictionKeepsSharedSnapshotAndRecentChunks(t *testing.T) {
	store, err := NewChunkStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldFile, shared := seedLiveChunk(t, store, 'a', 100, 40*24*time.Hour)
	snapFile, snapChunk := seedLiveChunk(t, store, 'b', 100, 39*24*time.Hour)
	recentFile, recentChunk := seedLiveChunk(t, store, 'c', 100, time.Minute)
	// The recent file reuses the oldest file's chunk.
	if err := store.SaveFileMeta(recentFile, []string{recentChunk, shared}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSnapshot(&Snapshot{ID: "1700000000-0000000000000001", Files: []SnapshotFile{{Path: "a", Chunks: []string{snapChunk}}}}); err != nil {
		t.Fatal(err)
	}
	live := map[string]bool{oldFile: true, snapFile: true, recentFile: true}
	report, err := store.GC(GCOptions{Live: live, Grace: 24 * time.Hour, MaxBytes: 100})
	if err != nil {
		t.Fatal(err)
	}
	for name, chunk := range map[string]string{"condiviso": shared, "snapshot": snapChunk, "recente": recentChunk} {
		if !store.Has(chunk) {
			t.Errorf("chunk %s rimosso", name)
		}
	}
	if !report.QuotaBlocked {
		t.Fatalf("la quota non è raggiungibile e va detto: %+v", report)
	}
}

func TestChunkGCDryRunDoesNotEvict(t *testing.T) {
	store, err := NewChunkStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file, chunk := seedLiveChunk(t, store, 'a', 100, 40*24*time.Hour)
	report, err := store.GC(GCOptions{Live: map[string]bool{file: true}, Grace: time.Hour, MaxBytes: 50, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.ObjectsRemoved != 1 || !store.Has(chunk) {
		t.Fatalf("dry-run: %+v, presente=%v", report, store.Has(chunk))
	}
}

// An upload that finds the store full must make room instead of failing until
// the nightly pass.
func TestChunkRoomEvictsBeforeRejecting(t *testing.T) {
	ctx, _ := newTestContext(t)
	ctx.Config["CHUNK_MAX_MB"] = "1"
	store, err := ctx.chunkStore()
	if err != nil {
		t.Fatal(err)
	}
	// Unpublished leftovers fill the store past the quota.
	filler, err := store.Put(make([]byte, 1024*1024))
	if err != nil {
		t.Fatal(err)
	}
	ageFile(t, store.objectPath(filler), 72*time.Hour)
	current, err := ctx.chunkRoom(store)
	if err != nil {
		t.Fatalf("store pieno di cache: l'upload va accettato: %v", err)
	}
	if current != 0 || store.Has(filler) {
		t.Fatalf("spazio non liberato: current=%d", current)
	}
}

func TestChunkGCBudgetLeavesRoomOnlyNearTheQuota(t *testing.T) {
	for _, test := range []struct{ current, limit, want int64 }{
		{50, 100, 100}, {90, 100, 100}, {91, 100, 75}, {200, 100, 75}, {500, 0, 0},
	} {
		if got := chunkGCBudget(test.current, test.limit); got != test.want {
			t.Errorf("uso %d su %d: obiettivo %d, atteso %d", test.current, test.limit, got, test.want)
		}
	}
}

// A nightly pass on a store full of live files must end below the quota.
func TestMaintainChunksEvictsLiveFilesNearQuota(t *testing.T) {
	ctx, share := newTestContext(t)
	ctx.Config["CHUNK_MAX_MB"] = "1"
	store, err := ctx.chunkStore()
	if err != nil {
		t.Fatal(err)
	}
	content := bytes.Repeat([]byte{'v'}, 1000*1024)
	digest, _ := store.Put(content)
	if err := os.WriteFile(share+"/vivo.bin", content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ctx.StateDir+"/transfer-journal.tsv", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	row := journalRowPUT(encodeField("vivo.bin"), digest, "1024000", "1700000000000000000", encodeField("pc"), journalNow(), "")
	if err := ctx.appendTransaction("test-vivo", "pc", []string{row}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveFileMeta(digest, []string{digest}); err != nil {
		t.Fatal(err)
	}
	ageFile(t, store.objectPath(digest), 72*time.Hour)
	ageFile(t, store.fileMetaPath(digest), 72*time.Hour)
	ctx.maintainChunks()
	if _, used, err := store.Stats(); err != nil || used != 0 {
		t.Fatalf("store ancora pieno: %d byte, err=%v", used, err)
	}
	if got, err := os.ReadFile(share + "/vivo.bin"); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("il file vivo non va toccato: %v", err)
	}
}
