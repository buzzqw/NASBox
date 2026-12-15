package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasbox-go/internal/config"
	"nasbox-go/internal/state"
)

func TestActionRootsUsesVirtualMountpointFirst(t *testing.T) {
	base := t.TempDir()
	backing := filepath.Join(base, "backing")
	mount := filepath.Join(base, "NASBox")
	if err := os.MkdirAll(filepath.Join(backing, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mount, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.New("")
	_ = cfg.Set("local_root", backing, false)
	_ = cfg.Set("virtual_files", true, false)
	_ = cfg.Set("virtual_mountpoint", mount, false)
	roots := actionRoots(cfg)
	if len(roots) != 2 || roots[0] != mount || roots[1] != backing {
		t.Fatalf("roots = %v", roots)
	}
	for _, folder := range []string{mount, backing} {
		got, err := relativeActionPath(cfg, filepath.Join(folder, "docs", "a b.txt"), false)
		if err != nil || got != "docs/a b.txt" {
			t.Fatalf("relativeActionPath(%s) = %q, %v", folder, got, err)
		}
	}
	// Physical mode only has local_root.
	_ = cfg.Set("virtual_files", false, false)
	if roots := actionRoots(cfg); len(roots) != 1 || roots[0] != backing {
		t.Fatalf("physical roots = %v", roots)
	}
}

func TestParseActionPathsMultiArgsAndConfigPlacement(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	absPath := filepath.Join(root, "dir", "a b.txt")
	if err := os.WriteFile(absPath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.New("")
	_ = cfg.Set("local_root", root, false)

	cfgPath, rest := splitConfigFlag([]string{absPath, "--config", "/tmp/custom.json", "dir/relative.txt"})
	if cfgPath != "/tmp/custom.json" || len(rest) != 2 || rest[0] != absPath || rest[1] != "dir/relative.txt" {
		t.Fatalf("splitConfigFlag: %q %v", cfgPath, rest)
	}
	valid, failures := parseActionPaths(cfg, []string{
		absPath,
		"dir/relative.txt",
		filepath.Join(t.TempDir(), "outside.txt"),
		".sync-trash/secret",
		".",
		"bad\nname",
	}, false)
	if len(valid) != 2 || valid[0] != "dir/a b.txt" || valid[1] != "dir/relative.txt" {
		t.Fatalf("valid = %v", valid)
	}
	if len(failures) != 4 {
		t.Fatalf("failures = %v", failures)
	}
	joined := strings.Join(failures, "\n")
	for _, want := range []string{"non e' dentro", "interno", "caratteri di controllo"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("failures missing %q: %s", want, joined)
		}
	}
	// The root itself is allowed only for evict (allowRoot true).
	valid, failures = parseActionPaths(cfg, []string{root}, true)
	if len(valid) != 1 || valid[0] != "." || len(failures) != 0 {
		t.Fatalf("allowRoot: %v %v", valid, failures)
	}
	// Parent traversal is always refused, even if it would clean to a path.
	if _, err := relativeActionPath(cfg, "dir/../other.txt", false); err == nil {
		t.Fatal(".. component must be refused")
	}
}

func TestRouteActionViaIPC(t *testing.T) {
	old := sendIPC
	t.Cleanup(func() { sendIPC = old })

	sendIPC = func(command, argument string) (string, error) {
		if command != "pin" {
			t.Fatalf("command = %q", command)
		}
		switch argument {
		case "a.txt":
			return "ok", nil
		case "b.txt":
			return "percorso non valido", nil
		default:
			return "", errors.New("not running")
		}
	}
	accepted, failures, pending := routeActionViaIPC("pin", []string{"a.txt", "b.txt"})
	if len(accepted) != 1 || accepted[0] != "a.txt" || len(failures) != 1 || !strings.Contains(failures[0], "b.txt") || len(pending) != 0 {
		t.Fatalf("accepted=%v failures=%v pending=%v", accepted, failures, pending)
	}
	accepted, failures, pending = routeActionViaIPC("pin", []string{"a.txt", "c.txt", "d.txt"})
	if len(accepted) != 1 || len(failures) != 0 || len(pending) != 2 || pending[0] != "c.txt" || pending[1] != "d.txt" {
		t.Fatalf("fallback accepted=%v failures=%v pending=%v", accepted, failures, pending)
	}
}

func TestOpenQueuePayloadAndLegacyCompatibility(t *testing.T) {
	commands := []queuedCommand{{Command: "pin", Argument: "a.txt"}, {Command: "reveal", Argument: "b.txt"}}
	env := openQueueEnv([]string{
		"HOME=/home/u",
		"NASBOX_OPEN_QUEUE=stale",
		"NASBOX_OPEN_VERSIONS=old",
		"NASBOX_OPEN_REWIND=old",
	}, commands)
	values := map[string]string{}
	for _, entry := range env {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	if values["HOME"] != "/home/u" {
		t.Fatalf("HOME lost: %v", env)
	}
	if values["NASBOX_OPEN_VERSIONS"] != "" || values["NASBOX_OPEN_REWIND"] != "" {
		t.Fatalf("stale legacy vars must be removed: %v", values)
	}
	decoded := decodeOpenQueue(values["NASBOX_OPEN_QUEUE"])
	if len(decoded) != 2 || decoded[0] != commands[0] || decoded[1] != commands[1] {
		t.Fatalf("decoded = %v", decoded)
	}
	single := openQueueEnv(nil, []queuedCommand{{Command: "versions", Argument: "docs/a.txt"}})
	joined := strings.Join(single, "\n")
	if !strings.Contains(joined, `NASBOX_OPEN_VERSIONS=docs/a.txt`) || !strings.Contains(joined, `NASBOX_OPEN_QUEUE=`) {
		t.Fatalf("single versions env = %v", single)
	}
	single = openQueueEnv(nil, []queuedCommand{{Command: "rewind", Argument: "docs/a.txt"}})
	if !strings.Contains(strings.Join(single, "\n"), `NASBOX_OPEN_REWIND=docs/a.txt`) {
		t.Fatalf("single rewind env = %v", single)
	}
	if got := decodeOpenQueue("not json"); len(got) != 0 {
		t.Fatalf("malformed queue = %v", got)
	}
}

func TestNotifyActionErrorFakeNotifiers(t *testing.T) {
	binDir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out.txt")
	script := "#!/bin/sh\n{\n  for a in \"$@\"; do echo \"$a\"; done\n} > \"$NOTIFY_OUT\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "notify-send"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("DISPLAY", ":99")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("NOTIFY_OUT", out)
	notifyActionError("pin", "file non trovato")
	content, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("notify-send not invoked: %v", err)
	}
	text := string(content)
	for _, want := range []string{"--app-name=NASBox", "--", "pin", "file non trovato"} {
		if !strings.Contains(text, want) {
			t.Fatalf("notification missing %q: %q", want, text)
		}
	}

	// Without notify-send the next candidate (kdialog) is used.
	if err := os.Remove(filepath.Join(binDir, "notify-send")); err != nil {
		t.Fatal(err)
	}
	kdialog := "#!/bin/sh\n{\n  echo kdialog\n  for a in \"$@\"; do echo \"$a\"; done\n} > \"$NOTIFY_OUT\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "kdialog"), []byte(kdialog), 0o755); err != nil {
		t.Fatal(err)
	}
	notifyActionErrors("evict", []string{"a.txt: occupato", "b.txt: modificato"})
	content, err = os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text = string(content)
	if !strings.Contains(text, "kdialog") || !strings.Contains(text, "a.txt: occupato") || !strings.Contains(text, "b.txt: modificato") {
		t.Fatalf("kdialog notification = %q", text)
	}
}

func TestPinCleanupAndPinRegistryStoreUpdates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	cfg := config.New("")
	_ = cfg.Set("local_root", filepath.Join(dir, "root"), false)
	_ = cfg.Set("repository_id", "repo-test", false)
	store, err := state.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := cfg.LocalRepositoryID()
	entry := state.EntryState{Digest: "d1", Size: 4, MTimeNS: 123}
	if err := store.SetVirtualOnly(repo, "a.txt", entry); err != nil {
		t.Fatal(err)
	}
	if err := clearVirtualOnly(store, repo, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapshot["a.txt"]; ok {
		t.Fatalf("virtual_only row not cleared: %v", snapshot)
	}
	now := time.Now()
	if err := store.MarkVirtualMaterialized(repo, "a.txt", now); err != nil {
		t.Fatal(err)
	}
	if err := store.PinVirtualPaths(repo, []string{"a.txt"}, now); err != nil {
		t.Fatal(err)
	}
	rows, err := store.VirtualMaterializedSnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if row, ok := rows["a.txt"]; !ok || !row.Pinned {
		t.Fatalf("materialized row not pinned: %+v", rows)
	}
}

func TestEvictLocalPathsReportsUntrackedSelection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	cfg := config.New("")
	_ = cfg.Set("local_root", filepath.Join(dir, "root"), false)
	_ = cfg.Set("repository_id", "repo-evict", false)
	done, failures := evictLocalPaths(cfg, []string{"missing.txt"})
	if len(done) != 0 || !strings.Contains(failures["missing.txt"], "nessun file tracciato") {
		t.Fatalf("done=%v failures=%v", done, failures)
	}
}

func TestGhostRejectsPinAndEvictAllowsReveal(t *testing.T) {
	for _, command := range []string{"pin", "evict", "virtual-evict", "virtual-setup"} {
		if ghostCommandAllowed(command) {
			t.Errorf("%s must be refused in ghost mode", command)
		}
	}
	for _, command := range []string{"reveal", "versions", "rewind"} {
		if !ghostCommandAllowed(command) {
			t.Errorf("%s must remain allowed in ghost mode", command)
		}
	}
}

func TestPinAndEvictConfigRejectGhostMode(t *testing.T) {
	cfg := config.New("")
	_ = cfg.Set("virtual_files", true, false)
	if err := checkPinConfig(cfg); err != nil {
		t.Fatalf("normal virtual config must allow pin: %v", err)
	}
	if err := checkEvictConfig(cfg); err != nil {
		t.Fatalf("normal virtual config must allow evict: %v", err)
	}
	_ = cfg.Set("mode", "ghost", false)
	if err := checkPinConfig(cfg); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("ghost pin must be refused, got %v", err)
	}
	if err := checkEvictConfig(cfg); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("ghost evict must be refused, got %v", err)
	}
	cfg.Set("mode", "normal", false)
	cfg.Set("virtual_files", false, false)
	if err := checkPinConfig(cfg); err == nil || !strings.Contains(err.Error(), "virtuale") {
		t.Fatalf("pin without virtual_files must be refused, got %v", err)
	}
	if err := checkEvictConfig(cfg); err == nil || !strings.Contains(err.Error(), "virtual_files") {
		t.Fatalf("evict without virtual_files must be refused, got %v", err)
	}
}

func TestCustomConfigRoutingNeverUsesDefaultIPC(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "xdg"))
	custom := filepath.Join(t.TempDir(), "custom.json")
	oldSend := sendIPC
	t.Cleanup(func() { sendIPC = oldSend })
	sendIPC = func(command, argument string) (string, error) {
		t.Fatalf("IPC must not be used for custom config: %s %s", command, argument)
		return "", errors.New("unexpected")
	}
	accepted, failures, pending := routeOrLocalAction("pin", custom, []string{"."})
	if len(accepted) != 0 || len(failures) != 0 || len(pending) != 1 || pending[0] != "." {
		t.Fatalf("custom config must run locally: accepted=%v failures=%v pending=%v", accepted, failures, pending)
	}
	oldStart := startGUIWithCommands
	t.Cleanup(func() { startGUIWithCommands = oldStart })
	var startedCfg string
	var startedCommands []queuedCommand
	startGUIWithCommands = func(commands []queuedCommand, cfgPath string) error {
		startedCommands = commands
		startedCfg = cfgPath
		return nil
	}
	if err := sendActionOrStartWithConfig("versions", "a.txt", custom); err != nil {
		t.Fatal(err)
	}
	if startedCfg != custom || len(startedCommands) != 1 || startedCommands[0].Argument != "a.txt" {
		t.Fatalf("custom GUI launch wrong: cfg=%q commands=%+v", startedCfg, startedCommands)
	}
	args := guiStartArgs(false, custom)
	if len(args) != 3 || args[0] != "gui" || args[1] != "--config" || args[2] != custom {
		t.Fatalf("guiStartArgs = %v", args)
	}
	ghostArgs := guiStartArgs(true, custom)
	if len(ghostArgs) != 4 || ghostArgs[0] != "-ghost" || ghostArgs[1] != "gui" || ghostArgs[2] != "--config" || ghostArgs[3] != custom {
		t.Fatalf("ghost guiStartArgs = %v", ghostArgs)
	}
}

func TestPinLocalPathsWithDownloaderRootExpandsTrackedFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	root := filepath.Join(dir, "root")
	cfg := config.New("")
	_ = cfg.Set("local_root", root, false)
	_ = cfg.Set("repository_id", "repo-pin-root", false)
	_ = cfg.Set("virtual_files", true, false)
	store, err := state.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := cfg.LocalRepositoryID()
	old := state.EntryState{Digest: "old", Size: 3, MTimeNS: 123, Causal: "dev-a:1"}
	for _, rel := range []string{"a.txt", "dir/b.txt"} {
		if err := store.RecordEntry(repo, rel, old); err != nil {
			t.Fatal(err)
		}
		if err := store.SetVirtualOnly(repo, rel, old); err != nil {
			t.Fatal(err)
		}
	}
	var downloaded []string
	done, failures := pinLocalPathsWithDownloader(cfg, store, []string{"."}, func(rel string) error {
		downloaded = append(downloaded, rel)
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, []byte("data"), 0o600)
	})
	if len(failures) != 0 || len(done) != 1 || done[0] != "." {
		t.Fatalf("done=%v failures=%v", done, failures)
	}
	if len(downloaded) != 2 || downloaded[0] != "a.txt" || downloaded[1] != "dir/b.txt" {
		t.Fatalf("downloaded = %v", downloaded)
	}
	entries, _ := store.EntrySnapshot(repo)
	if entries["a.txt"].Digest == "old" || entries["a.txt"].Size != 4 || entries["dir/b.txt"].Digest == "old" {
		t.Fatalf("baselines not recorded: %+v", entries)
	}
	rows, _ := store.VirtualMaterializedSnapshot(repo)
	if !rows["a.txt"].Pinned || !rows["dir/b.txt"].Pinned {
		t.Fatalf("rows not pinned: %+v", rows)
	}
	virtual, _ := store.VirtualOnlySnapshot(repo)
	if len(virtual) != 0 {
		t.Fatalf("virtual_only not cleared: %+v", virtual)
	}
}
