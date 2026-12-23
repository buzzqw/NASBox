package virtualfs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const tombMTime = int64(1700000000000000000)

func tombstoneFS(t *testing.T, fetch func(backing string) FetchFunc) *FS {
	t.Helper()
	backing := t.TempDir()
	fsys, err := New([]Entry{{Path: "note.txt", Size: 3, Digest: "old", MTimeNS: tombMTime}},
		Options{BackingDir: backing, Fetch: fetch(backing)})
	if err != nil {
		t.Fatal(err)
	}
	return fsys
}

func noFetch(string) FetchFunc { return func(string) error { return os.ErrInvalid } }

// A file edited on another PC and deleted here right after: the index still
// has to receive the edit when the deletion happens. That late version is not
// a re-creation, and showing it again made the next listing download it and
// the sync engine upload the deleted file as new.
func TestDeletedFileStaysDeletedWhenItsLastEditArrivesLate(t *testing.T) {
	fsys := tombstoneFS(t, noFetch)
	fsys.MarkDeleted("note.txt")
	late := []Entry{{Path: "note.txt", Size: 9, Digest: "edited", MTimeNS: tombMTime + 1}}
	if err := fsys.Refresh(late); err != nil {
		t.Fatal(err)
	}
	if names := fsys.Children("."); len(names) != 0 {
		t.Fatalf("il file eliminato è riapparso: %v", names)
	}
	// Once the NAS confirms the deletion a new file with that name is shown.
	if err := fsys.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if err := fsys.Refresh(late); err != nil {
		t.Fatal(err)
	}
	if names := fsys.Children("."); len(names) != 1 {
		t.Fatalf("il file ricreato altrove non compare: %v", names)
	}
}

// If the deletion never reaches the NAS (refused, or the other PC's edit won)
// the newer version must not stay hidden forever.
func TestNewerVersionReappearsWhenTheDeletionIsNotConfirmed(t *testing.T) {
	old := tombstoneGrace
	tombstoneGrace = 30 * time.Millisecond
	defer func() { tombstoneGrace = old }()
	fsys := tombstoneFS(t, noFetch)
	fsys.MarkDeleted("note.txt")
	if err := fsys.Refresh([]Entry{{Path: "note.txt", Size: 9, Digest: "edited", MTimeNS: tombMTime + 1}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if names := fsys.Children("."); len(names) != 1 {
		t.Fatalf("versione più recente nascosta: %v", names)
	}
}

// The sync engine may restore the newer version by writing it in the synced
// folder: real bytes on this PC are always visible.
func TestFileRestoredByTheEngineIsVisibleAtOnce(t *testing.T) {
	fsys := tombstoneFS(t, noFetch)
	fsys.MarkDeleted("note.txt")
	if err := os.WriteFile(fsys.BackingPath("note.txt"), []byte("restored"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fsys.IsDeleted("note.txt") || len(fsys.Children(".")) != 1 {
		t.Fatal("file presente sul PC ma nascosto")
	}
}

// A background download that finishes after the deletion must not bring the
// file back.
func TestDownloadEndingAfterDeletionDoesNotRestoreTheFile(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	fsys := tombstoneFS(t, func(backing string) FetchFunc {
		return func(rel string) error {
			close(started)
			<-release
			return os.WriteFile(filepath.Join(backing, rel), []byte("abc"), 0o644)
		}
	})
	materialized := false
	fsys.onMaterialized = func(string, Entry) { materialized = true }
	done := make(chan error, 1)
	go func() { _, err := fsys.EnsureCached("note.txt"); done <- err }()
	<-started
	fsys.MarkDeleted("note.txt")
	close(release)
	if err := <-done; err == nil {
		t.Error("il download di un file eliminato deve fallire")
	}
	if _, err := os.Stat(fsys.BackingPath("note.txt")); !os.IsNotExist(err) || materialized {
		t.Fatalf("file eliminato riportato dal download: %v, registrato=%v", err, materialized)
	}
}
