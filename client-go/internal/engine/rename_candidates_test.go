package engine

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"nasbox-go/internal/classify"
	"nasbox-go/internal/state"
)

// Rename candidates must come only from the current scan: a stored identity
// row for a path that no longer exists must never be offered as a rename
// target (the NAS file would be moved to a nonexistent local path and the
// next pass would delete it).
func TestRenameCandidatesOnlyFromCurrentScan(t *testing.T) {
	local := map[string]localFile{
		"nuovo.txt": {Digest: "aaa", Size: 3},
	}
	stored := map[string]state.Identity{
		"nuovo.txt":    {Digest: "stale", Size: 999, CtimeNS: 42},
		"fantasma.txt": {Digest: "aaa", Size: 3},
	}
	candidates := renameCandidates(local, stored, nil)
	if _, ok := candidates["fantasma.txt"]; ok {
		t.Fatal("stale identity row for an absent path became a rename candidate")
	}
	got, ok := candidates["nuovo.txt"]
	if !ok || got.Digest != "aaa" || got.Size != 3 {
		t.Fatalf("scan values must win over stored ones: %+v", got)
	}
	if got.CtimeNS != 42 {
		t.Fatalf("stored ctime hint should be kept for scanned paths, got %d", got.CtimeNS)
	}
}

// Preview applies the same rule to the stored identity table: a row whose
// file has since been deleted must not produce a rename.
func TestPreviewIgnoresStaleIdentityRows(t *testing.T) {
	cfg, store, root := setupTest(t)
	digestOf := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return fmt.Sprintf("%x", sum)
	}
	d1 := digestOf("contenuto rinominato")
	d2 := digestOf("contenuto fantasma")
	for path, content := range map[string]string{
		"nuovo.txt":    "contenuto rinominato",
		"fantasma.txt": "contenuto fantasma",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordIdentities(cfg.LocalRepositoryID(), root, map[string]string{
		"nuovo.txt": d1, "fantasma.txt": d2,
	}); err != nil {
		t.Fatal(err)
	}
	// The ghost file disappears; its identity row stays behind, stale.
	if err := os.Remove(filepath.Join(root, "fantasma.txt")); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]classify.RemoteState{
		"vecchio.txt":  {Kind: "FILE", Digest: d1, Size: int64(len("contenuto rinominato"))},
		"vecchio2.txt": {Kind: "FILE", Digest: d2, Size: int64(len("contenuto fantasma"))},
	}
	report, err := Preview(cfg, store, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Renames) != 1 || report.Renames[0].Missing != "vecchio.txt" || report.Renames[0].Local != "nuovo.txt" {
		t.Fatalf("only the real rename may be reported: %+v", report.Renames)
	}
	found := false
	for _, path := range report.Unexplained {
		if path == "vecchio2.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("vecchio2.txt must stay unexplained (no existing local match): %+v", report.Unexplained)
	}
}
