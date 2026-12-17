package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"nasbox-go/internal/config"
	"nasbox-go/internal/repository"
	"nasbox-go/internal/state"
)

func TestPrepareVirtualMountpoint(t *testing.T) {
	mountpoint := filepath.Join(t.TempDir(), "mnt")
	if err := prepareVirtualMountpoint(mountpoint); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mountpoint, virtualMountMarker)); err != nil {
		t.Fatalf("marker not created: %v", err)
	}
	// Idempotent on our own mountpoint.
	if err := prepareVirtualMountpoint(mountpoint); err != nil {
		t.Fatal(err)
	}
	// Refuses a non-empty foreign directory.
	other := filepath.Join(t.TempDir(), "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareVirtualMountpoint(other); err == nil {
		t.Fatal("non-empty foreign mountpoint must be refused")
	}
}

func TestVirtualSystemdUnit(t *testing.T) {
	unit := virtualSystemdUnit("/home/user/.local/bin/nasbox-go")
	for _, want := range []string{
		`ExecStart="/home/user/.local/bin/nasbox-go" mount`,
		"Restart=always",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("unit missing %q:\n%s", want, unit)
		}
	}
}

func TestVirtualSystemdUnitCustomConfigQuotingAndEscaping(t *testing.T) {
	unit := virtualSystemdUnitWithConfig(`/opt/my app/nasbox%go`, `/home/u/my config/client%$"q\x.json`)
	want := `ExecStart="/opt/my app/nasbox%%go" mount --config "/home/u/my config/client%%$$\"q\\x.json"`
	if !strings.Contains(unit, want) {
		t.Fatalf("unit missing quoted/escaped config command %q:\n%s", want, unit)
	}
	if got := virtualGUIRestartArgs("/tmp/custom client.json"); !reflect.DeepEqual(got, []string{"gui", "--config", "/tmp/custom client.json"}) {
		t.Fatalf("restart GUI args = %v", got)
	}
	if got := virtualGUIRestartArgs(""); !reflect.DeepEqual(got, []string{"gui"}) {
		t.Fatalf("default restart GUI args = %v", got)
	}
}

func TestDemigrateCoreRestoresPhysicalFolder(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	backing := filepath.Join(base, "virtual-backing")
	mountpoint := filepath.Join(base, "NASBox")
	if err := os.MkdirAll(backing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backing, "file.txt"), []byte("contenuto"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mountpoint, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mountpoint, ".nasbox-virtual-mount"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := repository.Initialize(backing, "repoXYZ"); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(base, "client.json")
	initial := map[string]any{
		"local_root": backing, "virtual_files": true,
		"virtual_mountpoint": mountpoint, "repository_id": "repoXYZ",
	}
	raw, _ := json.Marshal(initial)
	if err := os.WriteFile(cfgFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := demigrateCore(cfg, backing, mountpoint); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(mountpoint, "file.txt"))
	if err != nil || string(content) != "contenuto" {
		t.Fatalf("restored file: %q err=%v", content, err)
	}
	if _, err := os.Stat(backing); !os.IsNotExist(err) {
		t.Fatalf("backing must be gone (renamed), stat err=%v", err)
	}
	reloaded, err := config.LoadFrom(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.LocalRoot() != mountpoint || reloaded.Bool("virtual_files") {
		t.Fatalf("config after demigrate: root=%s virtual=%v", reloaded.LocalRoot(), reloaded.Bool("virtual_files"))
	}
	if err := repository.Bind(mountpoint, "repoXYZ"); err != nil {
		t.Fatalf("marker must bind to the restored root: %v", err)
	}
}

func TestAutoVirtualizeExistingConvertsPhysicalPC(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "state")
	t.Setenv("XDG_STATE_HOME", state)
	root := filepath.Join(base, "NASBox")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "a.txt"), []byte("ciao"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := repository.Initialize(root, "repoXYZ"); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(base, "client.json")
	raw, _ := json.Marshal(map[string]any{
		"local_root": root, "virtual_files": false, "repository_id": "repoXYZ",
	})
	if err := os.WriteFile(cfgFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	migrated, err := autoVirtualizeExisting(cfg)
	if err != nil || !migrated {
		t.Fatalf("autoVirtualizeExisting = %v, %v; want true, nil", migrated, err)
	}
	backing := filepath.Join(state, "sync-daemon", "virtual-backing")
	content, err := os.ReadFile(filepath.Join(backing, "docs", "a.txt"))
	if err != nil || string(content) != "ciao" {
		t.Fatalf("file not moved to backing: %q err=%v", content, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != virtualMountMarker {
		t.Fatalf("mountpoint must contain only the mount marker, got %v", entries)
	}
	reloaded, err := config.LoadFrom(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Bool("virtual_files") || reloaded.LocalRoot() != backing || reloaded.String("virtual_mountpoint") != root {
		t.Fatalf("config after migration: virtual=%v root=%s mount=%s",
			reloaded.Bool("virtual_files"), reloaded.LocalRoot(), reloaded.String("virtual_mountpoint"))
	}
	if err := repository.Validate(backing, "repoXYZ", true); err != nil {
		t.Fatalf("repository marker not rebound to backing: %v", err)
	}
	matches, _ := filepath.Glob(cfgFile + ".pre-virtual-*")
	if len(matches) == 0 {
		t.Fatal("config backup before migration missing")
	}
	again, err := autoVirtualizeExisting(reloaded)
	if err != nil || again {
		t.Fatalf("second autoVirtualizeExisting = %v, %v; want false, nil", again, err)
	}
}

func TestAutoVirtualizeExistingHonoursOptOutAndGhost(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	root := filepath.Join(base, "NASBox")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"virtual_legacy_physical", "mode"} {
		cfg := config.New("")
		cfg.Set("local_root", root, false)
		cfg.Set("repository_id", "repoXYZ", false)
		if key == "virtual_legacy_physical" {
			cfg.Set(key, true, false)
		} else {
			cfg.Set(key, "ghost", false)
		}
		migrated, err := autoVirtualizeExisting(cfg)
		if err != nil || migrated {
			t.Fatalf("%s: autoVirtualizeExisting = %v, %v; want false, nil", key, migrated, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("physical folder must be untouched: %v", err)
	}
}

func TestExpandEvictTargets(t *testing.T) {
	entries := map[string]state.EntryState{
		"a.txt":          {Digest: "d1"},
		"dir/b.txt":      {Digest: "d2"},
		"dir/sub/c.txt":  {Digest: "d3"},
		"dir2/d.txt":     {Digest: "d4"},
		"a..b.txt":       {Digest: "d5"},
		"ghost.txt":      {Digest: ""}, // tombstone: never evicted
		"untracked-note": {},           // no digest: skipped everywhere
	}
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"a.txt"}, []string{"a.txt"}},
		{[]string{"dir"}, []string{"dir/b.txt", "dir/sub/c.txt"}},
		{[]string{"."}, []string{"a..b.txt", "a.txt", "dir/b.txt", "dir/sub/c.txt", "dir2/d.txt"}},
		{[]string{"nope"}, nil},
		{[]string{"ghost.txt"}, nil},
		{[]string{"a.txt", "dir2"}, []string{"a.txt", "dir2/d.txt"}},
		{[]string{"../escape"}, nil},
		{[]string{"a..b.txt"}, []string{"a..b.txt"}},
	}
	for _, tc := range cases {
		got := expandEvictTargets(entries, tc.args)
		if len(got) != len(tc.want) || (len(got) > 0 && !reflect.DeepEqual(got, tc.want)) {
			t.Fatalf("expand(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
