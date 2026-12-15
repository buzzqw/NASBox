package serverd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSnapshotRejectsTraversalIDs(t *testing.T) {
	store, err := NewChunkStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../../etc/passwd", "..", "1700000000-XYZ", "abc", "1700000000-000000000000000g", "/abs/path"} {
		if validSnapshotID(bad) {
			t.Fatalf("validSnapshotID(%q) must be false", bad)
		}
		if _, err := store.LoadSnapshot(bad); err == nil {
			t.Fatalf("LoadSnapshot(%q) must be rejected", bad)
		}
	}
	if !validSnapshotID("1700000000-0123456789abcdef") {
		t.Fatal("generated-format ID must be accepted")
	}
}

func TestChunkStoreOpenRejectsMalformedDigest(t *testing.T) {
	store, err := NewChunkStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// A corrupt snapshot/meta entry must be an error, not a slice panic.
	if _, _, err := store.Open("x"); err == nil {
		t.Fatal("Open with a 1-char digest must fail cleanly")
	}
	if store.Has("x") {
		t.Fatal("Has with a malformed digest must be false")
	}
}

func TestValidateRestoreDestRejectsSymlinkAncestor(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := validateRestoreDest(filepath.Join(link, "out.txt")); err == nil {
		t.Fatal("dest under a symlinked ancestor must be rejected")
	}
	if err := validateRestoreDest(filepath.Join(real, "out.txt")); err != nil {
		t.Fatalf("plain dest in a real dir must pass: %v", err)
	}
	if err := validateRestoreDest("relative/out.txt"); err == nil {
		t.Fatal("relative dest must be rejected")
	}
	if err := validateRestoreDest(real); err == nil {
		t.Fatal("dest that is an existing directory must be rejected")
	}
}

func TestIngestRejectsSymlinkAncestor(t *testing.T) {
	ctx, share := newTestContext(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("fuori share"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(share, "link")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := ingestFileChunks(ctx, "link/secret.txt", &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "MISS") {
		t.Fatalf("symlink-ancestor ingest must answer MISS, got %q", buf.String())
	}
	store, err := ctx.chunkStore()
	if err != nil {
		t.Fatal(err)
	}
	if objects, _, err := store.Stats(); err != nil || objects != 0 {
		t.Fatalf("nothing outside the share may be ingested: objects=%d err=%v", objects, err)
	}
}

func TestChunkQuotaIngress(t *testing.T) {
	store, err := NewChunkStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const limit = 1024
	current, err := chunkQuotaCurrent(store, limit)
	if err != nil || current != 0 {
		t.Fatalf("empty store under quota: current=%d err=%v", current, err)
	}
	if _, err := store.Put(make([]byte, limit+1)); err != nil {
		t.Fatal(err)
	}
	current, err = chunkQuotaCurrent(store, limit)
	if !strings.Contains(func() string {
		if err != nil {
			return err.Error()
		}
		return ""
	}(), "quota") || current < limit {
		t.Fatalf("over-quota store must be rejected: current=%d err=%v", current, err)
	}
	if chunkQuotaExceeded(current, 1, 0) {
		t.Fatal("limit 0 means unlimited")
	}
}
