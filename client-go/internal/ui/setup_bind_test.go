package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"nasbox-go/internal/config"
	"nasbox-go/internal/repository"
)

func TestBindSetupRepositoryWritesMarker(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	cfg := config.New("")
	_ = cfg.Set("local_root", root, false)
	_ = cfg.Set("repository_id", "repo-1", false)

	if err := repository.Validate(root, "repo-1", true); err == nil {
		t.Fatal("marker should be missing before the wizard binds it")
	}
	if err := bindSetupRepository(cfg); err != nil {
		t.Fatalf("bindSetupRepository: %v", err)
	}
	if err := repository.Validate(root, "repo-1", true); err != nil {
		t.Fatalf("marker not valid after setup: %v", err)
	}
}

func TestBindSetupRepositorySkipsWithoutRepositoryID(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	cfg := config.New("")
	_ = cfg.Set("local_root", t.TempDir(), false)

	if err := bindSetupRepository(cfg); err != nil {
		t.Fatalf("bindSetupRepository: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "sync-daemon", "repository-marker.json")); !os.IsNotExist(err) {
		t.Fatalf("marker written without a repository ID: %v", err)
	}
}

func TestBindSetupRepositoryRefusesForeignMarker(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	if err := repository.Initialize(root, "other-repo"); err != nil {
		t.Fatal(err)
	}
	cfg := config.New("")
	_ = cfg.Set("local_root", root, false)
	_ = cfg.Set("repository_id", "repo-1", false)

	if err := bindSetupRepository(cfg); err == nil {
		t.Fatal("a marker of another repository must not be re-associated")
	}
}

func TestPrepareVirtualSetupCreatesFolders(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "NASBox")
	backing := filepath.Join(base, "state", "virtual-backing")
	if err := prepareVirtualSetup(root, backing); err != nil {
		t.Fatalf("prepareVirtualSetup: %v", err)
	}
	for _, dir := range []string{root, backing} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("%s not created: %v", dir, err)
		}
	}
}

// An existing physical folder must be moved into the backing, leaving the
// chosen path as an empty mountpoint: virtual is the only mode, so picking a
// folder that already has files cannot silently lose them.
func TestPrepareVirtualSetupMovesExistingFilesToBacking(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "NASBox")
	backing := filepath.Join(base, "state", "virtual-backing")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareVirtualSetup(root, backing); err != nil {
		t.Fatalf("prepareVirtualSetup: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(backing, "docs", "a.txt"))
	if err != nil || string(content) != "hello" {
		t.Fatalf("file not moved to backing: %q err=%v", content, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("mountpoint must be empty after moving files: %v err=%v", entries, err)
	}
}

func TestPrepareVirtualSetupRefusesBackingWithData(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "NASBox")
	backing := filepath.Join(base, "state", "virtual-backing")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backing, "old.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareVirtualSetup(root, backing); err == nil {
		t.Fatal("a non-empty backing must be refused")
	}
	// The original folder must be untouched on refusal.
	if content, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(content) != "local" {
		t.Fatalf("local folder modified on refusal: %q err=%v", content, err)
	}
}

func TestStartVirtualServiceRunsCLI(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd service is Linux-only")
	}
	var got [][]string
	previous := runVirtualService
	runVirtualService = func(exe string, args ...string) error {
		got = append(got, args)
		return nil
	}
	defer func() { runVirtualService = previous }()

	startVirtualService(config.New(""))
	custom := filepath.Join(t.TempDir(), "client.json")
	startVirtualService(config.New(custom))

	if len(got) != 2 || len(got[0]) != 1 || got[0][0] != "virtual-service" {
		t.Fatalf("default config must run plain virtual-service, got %v", got)
	}
	if len(got[1]) != 3 || got[1][1] != "--config" || got[1][2] != custom {
		t.Fatalf("custom config must be forwarded, got %v", got[1])
	}
}
