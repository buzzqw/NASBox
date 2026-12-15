package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"nasbox-go/internal/config"
	"nasbox-go/internal/engine"
	"nasbox-go/internal/ipc"
	"nasbox-go/internal/osx"
	"nasbox-go/internal/remote"
	"nasbox-go/internal/state"
	"nasbox-go/internal/transfer"
)

// sendIPC is a variable so tests can exercise routing decisions without a
// running GUI socket.
var sendIPC = ipc.Send

// startGUIWithCommands is a variable so tests can exercise custom-config
// launch routing without spawning a real GUI process.
var startGUIWithCommands = startGUIWithQueueConfig

// queuedCommand is one entry of the NASBOX_OPEN_QUEUE cold-start payload.
type queuedCommand struct {
	Command  string `json:"command"`
	Argument string `json:"argument"`
}

func encodeOpenQueue(commands []queuedCommand) string {
	data, err := json.Marshal(commands)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func decodeOpenQueue(raw string) []queuedCommand {
	var commands []queuedCommand
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &commands); err != nil {
		return nil
	}
	out := make([]queuedCommand, 0, len(commands))
	for _, item := range commands {
		item.Command = strings.TrimSpace(item.Command)
		if item.Command == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

// openQueueEnv builds the GUI child environment: the generic queue plus the
// legacy single-command variables for versions/rewind (an older UI only
// understands those). Existing NASBOX_OPEN_* entries are replaced.
func openQueueEnv(base []string, commands []queuedCommand) []string {
	env := make([]string, 0, len(base)+2)
	for _, entry := range base {
		if strings.HasPrefix(entry, "NASBOX_OPEN_QUEUE=") ||
			strings.HasPrefix(entry, "NASBOX_OPEN_VERSIONS=") ||
			strings.HasPrefix(entry, "NASBOX_OPEN_REWIND=") {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "NASBOX_OPEN_QUEUE="+encodeOpenQueue(commands))
	if len(commands) == 1 {
		switch commands[0].Command {
		case "versions":
			env = append(env, "NASBOX_OPEN_VERSIONS="+commands[0].Argument)
		case "rewind":
			env = append(env, "NASBOX_OPEN_REWIND="+commands[0].Argument)
		}
	}
	return env
}

// guiStartArgs builds the argv for a freshly started GUI. An explicit
// --config is forwarded so actions run against a custom configuration never
// launch the GUI on the default one.
func guiStartArgs(ghost bool, cfgPath string) []string {
	args := []string{"gui"}
	if ghost {
		args = append([]string{"-ghost"}, args...)
	}
	if cfgPath != "" {
		args = append(args, "--config", cfgPath)
	}
	return args
}

// startGUIWithQueueConfig starts a detached GUI with the pending
// file-manager commands queued in its environment and the given config path.
func startGUIWithQueueConfig(commands []queuedCommand, cfgPath string) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	start := exec.Command(binary, guiStartArgs(ghostFlag, cfgPath)...)
	start.Env = openQueueEnv(os.Environ(), commands)
	osx.Detach(start)
	if err := start.Start(); err != nil {
		return err
	}
	return nil
}

// startGUIWithQueue starts a detached GUI on the default configuration.
func startGUIWithQueue(commands []queuedCommand) error {
	return startGUIWithQueueConfig(commands, "")
}

// sameConfigPath compares two config paths after canonicalization.
func sameConfigPath(a, b string) bool {
	return canonicalConfigPath(a) == canonicalConfigPath(b)
}

func canonicalConfigPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return filepath.Clean(path)
}

// customConfigPath reports whether cfgPath explicitly selects a config file
// different from the default one (an IPC socket only belongs to the default
// GUI, so custom-config actions must not be routed to it).
func customConfigPath(cfgPath string) bool {
	if strings.TrimSpace(cfgPath) == "" {
		return false
	}
	return !sameConfigPath(cfgPath, config.DefaultPath())
}

// sendActionOrStartWithConfig routes an action to a running GUI only when it
// uses the default config, otherwise starts a GUI with --config. An IPC error
// reply is returned to the caller.
func sendActionOrStartWithConfig(command, argument, cfgPath string) error {
	if !customConfigPath(cfgPath) {
		reply, err := sendIPC(command, argument)
		if err == nil {
			if reply == "" || reply == "ok" {
				return nil
			}
			return errors.New(reply)
		}
	}
	return startGUIWithCommands([]queuedCommand{{Command: command, Argument: argument}}, cfgPath)
}

// sendActionOrStart routes an action to a running GUI, or starts one with the
// action queued. An IPC error reply is returned to the caller.
func sendActionOrStart(command, argument string) error {
	return sendActionOrStartWithConfig(command, argument, "")
}

// actionRoots lists the folders a file manager may report paths from: the
// virtual mountpoint first (in virtual-files mode user paths live under
// ~/NASBox) and the configured backing/local root as fallback.
func actionRoots(cfg *config.Config) []string {
	roots := []string{}
	add := func(candidate string) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return
		}
		for _, existing := range roots {
			if canonicalDir(existing) == canonicalDir(candidate) {
				return
			}
		}
		roots = append(roots, candidate)
	}
	if cfg.Bool("virtual_files") {
		add(cfg.String("virtual_mountpoint"))
	}
	add(cfg.LocalRoot())
	return roots
}

// validateRelativeActionPath checks a slash-separated synced path: no control
// characters, no "."/".." components and no internal directories.
func validateRelativeActionPath(relative string, allowRoot bool) error {
	if relative == "" {
		return fmt.Errorf("percorso vuoto")
	}
	if relative == "." {
		if allowRoot {
			return nil
		}
		return fmt.Errorf("seleziona un file o una cartella dentro la cartella NASBox")
	}
	if strings.HasPrefix(relative, "/") || filepath.IsAbs(relative) {
		return fmt.Errorf("percorso assoluto non valido")
	}
	for _, r := range relative {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("percorso con caratteri di controllo")
		}
	}
	for _, component := range strings.Split(filepath.ToSlash(relative), "/") {
		switch component {
		case "", ".", "..":
			return fmt.Errorf("percorso non valido")
		case ".sync-trash", ".sync-partial", ".nasbox-staging", ".~tmp~", ".nasbox-root", "@eaDir":
			return fmt.Errorf("percorso interno non consentito (%s)", component)
		}
	}
	return nil
}

// relativeActionPath maps one file-manager argument (absolute inside the
// NASBox folder or virtual mount, or an already relative synced path) to a
// normalized slash-separated synced path.
func relativeActionPath(cfg *config.Config, target string, allowRoot bool) (string, error) {
	if target == "" {
		return "", fmt.Errorf("percorso vuoto")
	}
	if filepath.IsAbs(target) {
		roots := actionRoots(cfg)
		if len(roots) == 0 {
			return "", fmt.Errorf("cartella NASBox non configurata")
		}
		for _, root := range roots {
			if canonicalDir(target) == canonicalDir(root) {
				if allowRoot {
					return ".", nil
				}
				return "", fmt.Errorf("%s: seleziona un file o una cartella dentro la cartella NASBox", target)
			}
			relative, err := relativeToRoot(root, target)
			if err != nil {
				continue
			}
			relative = filepath.ToSlash(relative)
			if err := validateRelativeActionPath(relative, false); err != nil {
				return "", fmt.Errorf("%s: %v", target, err)
			}
			return relative, nil
		}
		return "", fmt.Errorf("%s non e' dentro la cartella NASBox (%s)", target, roots[0])
	}
	for _, component := range strings.Split(filepath.ToSlash(target), "/") {
		if component == ".." {
			return "", fmt.Errorf("%s: percorso non valido", target)
		}
	}
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(target)))
	if cleaned == "." {
		if allowRoot {
			return ".", nil
		}
		return "", fmt.Errorf("%s: seleziona un file o una cartella dentro la cartella NASBox", target)
	}
	if strings.HasPrefix(cleaned, "../") || cleaned == ".." {
		return "", fmt.Errorf("%s: percorso non valido", target)
	}
	if err := validateRelativeActionPath(cleaned, allowRoot); err != nil {
		return "", fmt.Errorf("%s: %v", target, err)
	}
	return cleaned, nil
}

// parseActionPaths converts every argument, preserving order and collecting
// per-path errors so one bad selection does not hide the others.
func parseActionPaths(cfg *config.Config, raw []string, allowRoot bool) ([]string, []string) {
	valid := make([]string, 0, len(raw))
	errors := []string{}
	for _, target := range raw {
		relative, err := relativeActionPath(cfg, target, allowRoot)
		if err != nil {
			errors = append(errors, err.Error())
			continue
		}
		valid = append(valid, relative)
	}
	return valid, errors
}

// routeActionViaIPC sends one IPC command per path while the GUI answers.
// The paths not yet sent when the socket is unreachable are returned in
// pending for the local fallback.
func routeActionViaIPC(command string, relative []string) (accepted []string, failures []string, pending []string) {
	accepted = []string{}
	failures = []string{}
	for index, path := range relative {
		reply, err := sendIPC(command, path)
		if err != nil {
			return accepted, failures, append([]string(nil), relative[index:]...)
		}
		if reply == "" || reply == "ok" {
			accepted = append(accepted, path)
			continue
		}
		failures = append(failures, fmt.Sprintf("%s: %s", path, reply))
	}
	return accepted, failures, nil
}

// routeOrLocalAction routes through IPC only when using the default config;
// custom-config actions always run locally against their own state/remote.
func routeOrLocalAction(command, cfgPath string, relative []string) (accepted []string, failures []string, pending []string) {
	if customConfigPath(cfgPath) {
		return []string{}, []string{}, append([]string(nil), relative...)
	}
	return routeActionViaIPC(command, relative)
}

// openVersions is what file-manager menus call: "versions <path>...". The
// GUI shows the version history of the first valid path; all arguments are
// validated so out-of-root or internal paths are reported.
func openVersions(args []string) {
	cfgPath, raw := splitConfigFlag(args)
	if len(raw) == 0 {
		fmt.Fprintln(os.Stderr, "uso: nasbox versions <percorso> [...]")
		os.Exit(2)
	}
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		notifyActionErrors("versions", []string{err.Error()})
		os.Exit(1)
	}
	valid, failures := parseActionPaths(cfg, raw, false)
	if len(valid) == 0 {
		notifyActionErrors("versions", failures)
		os.Exit(1)
	}
	if err := sendActionOrStartWithConfig("versions", valid[0], cfgPath); err != nil {
		failures = append(failures, err.Error())
	}
	if len(failures) > 0 {
		notifyActionErrors("versions", failures)
		os.Exit(1)
	}
}

// revealCmd opens the Files browse pane on the selected path (its parent
// folder with the item selected, or the folder itself). Only the first valid
// path is revealed; all arguments are validated.
func revealCmd(args []string) {
	cfgPath, raw := splitConfigFlag(args)
	if len(raw) == 0 {
		fmt.Fprintln(os.Stderr, "uso: nasbox reveal <percorso> [...]")
		os.Exit(2)
	}
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		notifyActionErrors("reveal", []string{err.Error()})
		os.Exit(1)
	}
	valid, failures := parseActionPaths(cfg, raw, false)
	if len(valid) == 0 {
		notifyActionErrors("reveal", failures)
		os.Exit(1)
	}
	if err := sendActionOrStartWithConfig("reveal", valid[0], cfgPath); err != nil {
		failures = append(failures, err.Error())
	}
	if len(failures) > 0 {
		notifyActionErrors("reveal", failures)
		os.Exit(1)
	}
}

// pinLocalPaths downloads paths directly (GUI not running), records their
// baselines and marks matching materialized rows as pinned.
func pinLocalPaths(cfg *config.Config, relative []string) ([]string, map[string]string) {
	store, err := state.Open(cfg)
	if err != nil {
		failures := map[string]string{}
		for _, path := range relative {
			failures[path] = err.Error()
		}
		return nil, failures
	}
	defer store.Close()
	client := remote.New(cfg)
	backend := transfer.NewForConfig(cfg, client)
	return pinLocalPathsWithDownloader(cfg, store, relative, func(rel string) error {
		return transfer.DownloadRemotePath(client, backend, rel)
	})
}

// pinLocalPathsWithDownloader is the testable core of pinLocalPaths: the
// download loop goes through download (root targets expand to individual
// tracked live files and already-local files are skipped).
func pinLocalPathsWithDownloader(cfg *config.Config, store *state.Store, relative []string, download func(string) error) ([]string, map[string]string) {
	return engine.PinTargets(cfg, store, relative, download, time.Now())
}

// checkPinConfig enforces ghost/virtual-mode rules shared by pinCmd.
func checkPinConfig(cfg *config.Config) error {
	if cfg == nil {
		return errors.New("configurazione non disponibile")
	}
	if cfg.Ghost() {
		return errors.New("modalità ghost: il pin non è consentito")
	}
	if !cfg.Bool("virtual_files") {
		return errors.New("la modalità virtuale non è attiva su questo PC (esegui prima 'nasbox-go virtual-migrate')")
	}
	return nil
}

// checkEvictConfig enforces ghost/virtual-mode rules shared by virtualEvict.
func checkEvictConfig(cfg *config.Config) error {
	if cfg == nil {
		return errors.New("configurazione non disponibile")
	}
	if cfg.Ghost() {
		return errors.New("modalità ghost: evict non è consentito")
	}
	if !cfg.Bool("virtual_files") {
		return errors.New("virtual_files non attivo: esegui prima 'nasbox-go virtual-migrate'")
	}
	return nil
}

func clearVirtualOnly(store *state.Store, repository string, targets []string) error {
	for _, target := range targets {
		if err := store.DeleteVirtualOnly(repository, target); err != nil {
			return err
		}
	}
	return nil
}

// pinCmd: "nasbox pin <path>..." keeps files/folders on this PC. It routes
// through a running GUI (whose store/transfer worker is already active),
// otherwise downloads locally with the same store updates.
func pinCmd(args []string) {
	cfgPath, raw := splitConfigFlag(args)
	if len(raw) == 0 {
		fmt.Fprintln(os.Stderr, "uso: nasbox pin <percorso> [...]")
		os.Exit(2)
	}
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		notifyActionErrors("pin", []string{err.Error()})
		os.Exit(1)
	}
	if err := checkPinConfig(cfg); err != nil {
		notifyActionError("pin", err.Error())
		os.Exit(1)
	}
	valid, pathErrors := parseActionPaths(cfg, raw, true)
	failures := append([]string{}, pathErrors...)
	if len(valid) == 0 {
		notifyActionErrors("pin", failures)
		os.Exit(1)
	}
	accepted, ipcFailures, pending := routeOrLocalAction("pin", cfgPath, valid)
	failures = append(failures, ipcFailures...)
	done := accepted
	if len(pending) > 0 {
		localDone, localFailures := pinLocalPaths(cfg, pending)
		done = append(done, localDone...)
		for _, path := range pending {
			if reason, ok := localFailures[path]; ok {
				failures = append(failures, fmt.Sprintf("%s: %s", path, reason))
			}
		}
	}
	for _, path := range done {
		fmt.Printf("pin: %s\n", path)
	}
	if len(failures) > 0 {
		notifyActionErrors("pin", failures)
		os.Exit(1)
	}
}

// evictLocalPaths removes tracked local copies without the GUI: expands the
// arguments to tracked files, then delegates to engine.EvictVirtualFiles.
func evictLocalPaths(cfg *config.Config, relative []string) ([]string, map[string]string) {
	failures := map[string]string{}
	if len(relative) == 0 {
		return nil, failures
	}
	store, err := state.Open(cfg)
	if err != nil {
		for _, path := range relative {
			failures[path] = err.Error()
		}
		return nil, failures
	}
	defer store.Close()
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		for _, path := range relative {
			failures[path] = err.Error()
		}
		return nil, failures
	}
	targets := expandEvictTargets(entries, relative)
	if len(targets) == 0 {
		for _, path := range relative {
			failures[path] = "nessun file tracciato corrisponde agli argomenti"
		}
		return nil, failures
	}
	return engine.EvictVirtualFiles(cfg, store, targets)
}

// notifyActionError reports a file-manager action failure on stderr and via a
// desktop notification when a session display is available.
func notifyActionError(title, message string) {
	notifyActionErrors(title, []string{message})
}

func notifyActionErrors(title string, messages []string) {
	if len(messages) == 0 {
		return
	}
	for _, message := range messages {
		fmt.Fprintf(os.Stderr, "%s: %s\n", title, message)
	}
	sendDesktopNotification(title, strings.Join(messages, "\n"))
}

func sendDesktopNotification(title, message string) {
	if strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		return
	}
	candidates := []struct {
		tool string
		args []string
	}{
		{"notify-send", []string{"--app-name=NASBox", "--", title, message}},
		{"kdialog", []string{"--error=" + message, "--title=" + title}},
		{"zenity", []string{"--error", "--title=" + title, "--text=" + message}},
	}
	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate.tool)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = exec.CommandContext(ctx, path, candidate.args...).Run()
		cancel()
		if err == nil {
			return
		}
	}
}
