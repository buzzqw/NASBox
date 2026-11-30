package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"nasbox-go/internal/config"
	"nasbox-go/internal/remote"
)

func TestAssembleLocalRejectsSymlinkTemporary(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	cfg := config.New("")
	cfg.Set("local_root", root, false)
	external := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(external, []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(root, ".victim.nasbox-chunks")
	if err := os.Symlink(external, temporary); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(nil)
	info := remote.FileChunks{Digest: hex.EncodeToString(sum[:]), Size: 0}
	if err := NewChunks(cfg, nil).assembleLocal(context.Background(), "victim", info, false, nil); err == nil {
		t.Fatal("expected symlink temporary to be refused")
	}
	got, err := os.ReadFile(external)
	if err != nil || string(got) != "safe" {
		t.Fatalf("external file changed: %q, %v", got, err)
	}
}

func TestSaveDownloadResumeDoesNotFollowSymlink(t *testing.T) {
	dir := t.TempDir()
	external := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(external, []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "file.resume")
	if err := os.Symlink(external, path); err != nil {
		t.Fatal(err)
	}
	if err := saveDownloadResume(path, downloadResume{Digest: "abc", Size: 3, Completed: 1, Bytes: 3}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(external)
	if err != nil || string(got) != "safe" {
		t.Fatalf("external file changed: %q, %v", got, err)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("resume path is not a regular file: %v, %v", info, err)
	}
}
