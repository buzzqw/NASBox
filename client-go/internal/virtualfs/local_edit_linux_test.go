//go:build linux

package virtualfs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Editors save with "write a temporary file, rename it over the original".
// A background download of the original that was already running must not
// land on top of the saved file.
func TestRenameOverFileBeingFetchedKeepsTheSavedVersion(t *testing.T) {
	requireFuseTest(t)
	backing := t.TempDir()
	started, release := make(chan struct{}), make(chan struct{})
	fsys, err := New([]Entry{{Path: "note.txt", Size: 5, MTimeNS: 1700000000000000000}},
		Options{BackingDir: backing, Fetch: func(rel string) error {
			close(started)
			<-release
			return os.WriteFile(filepath.Join(backing, rel), []byte("hello"), 0o644)
		}})
	if err != nil {
		t.Fatal(err)
	}
	mnt := filepath.Join(t.TempDir(), "mnt")
	handle, err := fsys.Mount(mnt)
	if err != nil {
		t.Skipf("FUSE non disponibile in questo ambiente: %v", err)
	}
	defer handle.Unmount()
	fetched := make(chan struct{})
	go func() { _, _ = fsys.EnsureCached("note.txt"); close(fetched) }()
	<-started
	if err := os.WriteFile(filepath.Join(mnt, "note.tmp"), []byte("saved by the editor"), 0o644); err != nil {
		t.Fatal(err)
	}
	renamed := make(chan error, 1)
	go func() { renamed <- os.Rename(filepath.Join(mnt, "note.tmp"), filepath.Join(mnt, "note.txt")) }()
	time.Sleep(150 * time.Millisecond)
	close(release)
	<-fetched
	if err := <-renamed; err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(backing, "note.txt")); string(data) != "saved by the editor" {
		t.Fatalf("salvataggio perso: %q", data)
	}
}

// The sequence that lost an edit on a real PC: overwrite, list, read.
func TestMountOverwriteThenListKeepsTheEdit(t *testing.T) {
	requireFuseTest(t)
	backing := t.TempDir()
	fetch := &fakeFetch{contents: map[string]string{"note.txt": "hello"}, calls: map[string]int{}}
	fsys, err := New([]Entry{{Path: "note.txt", Size: 5, MTimeNS: 1700000000000000000}},
		Options{BackingDir: backing, Fetch: fetch.fetch(backing)})
	if err != nil {
		t.Fatal(err)
	}
	mnt := filepath.Join(t.TempDir(), "mnt")
	handle, err := fsys.Mount(mnt)
	if err != nil {
		t.Skipf("FUSE non disponibile in questo ambiente: %v", err)
	}
	defer handle.Unmount()
	if err := os.WriteFile(filepath.Join(mnt, "note.txt"), []byte("a longer local edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadDir(mnt); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if data, _ := os.ReadFile(filepath.Join(mnt, "note.txt")); string(data) != "a longer local edit" {
		t.Fatalf("modifica persa dopo l'elenco: %q", data)
	}
}
