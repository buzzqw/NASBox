package virtualfs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func digestOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// After a mount from the saved index the first NAS snapshot may be hours
// newer. It must not remove local copies: the sync engine updates them, as it
// does when the mount starts online.
func TestRebaseKeepsMaterializedFiles(t *testing.T) {
	backing := t.TempDir()
	local := filepath.Join(backing, "a.txt")
	if err := os.WriteFile(local, []byte("prima"), 0o600); err != nil {
		t.Fatal(err)
	}
	fsys, err := New([]Entry{{Path: "a.txt", Digest: digestOf("prima"), Size: 5}},
		Options{BackingDir: backing, Fetch: func(string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	next := []Entry{{Path: "a.txt", Digest: digestOf("dopo!"), Size: 5}, {Path: "b.txt", Digest: digestOf("b"), Size: 1}}
	if err := fsys.Rebase(next); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(local); err != nil {
		t.Fatalf("copia locale rimossa: %v", err)
	}
	if entry, ok := fsys.Meta("b.txt"); !ok || entry.Size != 1 {
		t.Fatal("indice non aggiornato")
	}
}

func TestFetchErrnoTellsOfflineFromFailure(t *testing.T) {
	if got := fetchErrno(fmt.Errorf("download a.txt: %w", ErrOffline)); got != syscall.ENETUNREACH {
		t.Fatalf("NAS offline: errno %v, atteso ENETUNREACH", got)
	}
	if got := fetchErrno(fmt.Errorf("altro")); got != syscall.EIO {
		t.Fatalf("errore generico: errno %v, atteso EIO", got)
	}
}
