package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"nasbox-go/internal/config"
	"nasbox-go/internal/engine"
	"nasbox-go/internal/filelock"
	"nasbox-go/internal/ipc"
	"nasbox-go/internal/repository"
	"nasbox-go/internal/state"
)

// virtualMigrate switches this PC to phase-3 virtual-files mode: the
// physical synced folder becomes the hidden backing directory (renamed,
// same filesystem), config local_root points at the backing, and the
// user's folder path becomes the FUSE mountpoint. The GUI must be stopped
// first; the mount must not be running. Reversible by hand: stop the
// service, rename the backing back, restore the config backup, disable
// virtual_files.
func virtualMigrate(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if cfg.Bool("virtual_files") {
		fmt.Fprintln(os.Stderr, "virtual_files gia attivo su questo PC")
		os.Exit(1)
	}
	flags := flag.NewFlagSet("virtual-migrate", flag.ContinueOnError)
	backingFlag := flags.String("backing-dir", "", "backing nascosto (default: stato/virtual-backing)")
	mountpointFlag := flags.String("mountpoint", "", "cartella utente da montare (default: local_root attuale)")
	if err := flags.Parse(rest); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if _, err := ipc.Send("status", ""); err == nil {
		fmt.Fprintln(os.Stderr, "GUI in esecuzione: chiudila prima della migrazione")
		os.Exit(1)
	}
	stateDir := virtualStateDir()
	lockFile, err := os.OpenFile(filepath.Join(stateDir, "virtual-mount.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer lockFile.Close()
	if err := filelock.Lock(lockFile, true, true); err != nil {
		fmt.Fprintln(os.Stderr, "mount virtuale attivo: smontalo prima della migrazione (nasbox-go unmount)")
		os.Exit(1)
	}
	defer filelock.Unlock(lockFile)

	oldRoot := cfg.LocalRoot()
	backing := *backingFlag
	if backing == "" {
		backing = filepath.Join(stateDir, "virtual-backing")
	}
	mountpoint := *mountpointFlag
	if mountpoint == "" {
		mountpoint = oldRoot
	}
	if err := migrateVirtualLayout(cfg, oldRoot, backing, mountpoint); err != nil {
		fmt.Fprintln(os.Stderr, "virtual-migrate:", err)
		os.Exit(1)
	}
	fmt.Printf("Migrazione completata:\n  backing fisico: %s\n  cartella utente (mount): %s\n", backing, mountpoint)
	fmt.Println("Ora: avvia la GUI (il motore usera il backing) e poi: nasbox-go mount")
}

// migrateVirtualLayout performs the layout switch itself (assumes the caller
// already quiesced GUI and mount): the physical synced folder is renamed to
// the hidden backing directory, the original path becomes the FUSE mountpoint
// and the config is rewritten to virtual-files mode. It backs up the config
// before the rename and reports the recovery steps if a later step fails.
func migrateVirtualLayout(cfg *config.Config, oldRoot, backing, mountpoint string) error {
	if oldRoot == "" {
		return fmt.Errorf("local_root non configurato")
	}
	if info, err := os.Stat(oldRoot); err != nil || !info.IsDir() {
		return fmt.Errorf("local_root non accessibile: %s", oldRoot)
	}
	repositoryID := cfg.RepositoryID()
	if repositoryID == "" {
		return fmt.Errorf("repository_id mancante: avvia una volta la GUI per completare il setup")
	}
	if entries, err := os.ReadDir(backing); err == nil && len(entries) > 0 {
		return fmt.Errorf("backing %s non vuota: migrazione gia fatta o residuo da rimuovere a mano", backing)
	}
	if mountpoint != oldRoot {
		if entries, err := os.ReadDir(mountpoint); err == nil && len(entries) > 0 {
			return fmt.Errorf("mountpoint %s non vuota: scegli una cartella vuota", mountpoint)
		}
	}
	// Canonical disjointness before anything moves: backing and
	// mountpoint must never overlap (mountpoint inside backing would
	// nest the FUSE tree inside the synced tree).
	if err := validateDisjointDirs(backing, mountpoint); err != nil {
		return err
	}
	configFile := cfg.Path
	if configFile == "" {
		configFile = config.DefaultPath()
	}
	// Backup BEFORE the rename: the recovery message below this point
	// must always reference a backup that actually exists.
	configBackup := ""
	if content, err := os.ReadFile(configFile); err == nil {
		configBackup = configFile + ".pre-virtual-" + time.Now().Format("20060102-150405")
		_ = os.WriteFile(configBackup, content, 0o600)
	}
	if err := os.MkdirAll(filepath.Dir(backing), 0o700); err != nil {
		return err
	}
	// The backing may exist as an empty directory (created by a previous
	// failed setup): remove it so the rename can replace the path cleanly.
	if info, err := os.Stat(backing); err == nil && info.IsDir() {
		_ = os.Remove(backing)
	}
	if err := os.Rename(oldRoot, backing); err != nil {
		return fmt.Errorf("spostamento %s -> %s fallito: %w (backing e root devono stare sullo stesso filesystem)", oldRoot, backing, err)
	}
	// Point of no return: from here, failures print recovery instructions.
	recoverMsg := fmt.Sprintf("RECUPERO: rinomina %s in %s e ripristina il backup %s", backing, oldRoot, configBackup)
	fail := func(err error) error {
		return fmt.Errorf("migrazione interrotta: %w\n%s", err, recoverMsg)
	}
	if err := os.MkdirAll(mountpoint, 0o755); err != nil {
		return fail(err)
	}
	if err := prepareVirtualMountpoint(mountpoint); err != nil {
		return fail(err)
	}
	if err := cfg.Set("local_root", backing, true); err != nil {
		return fail(err)
	}
	if err := cfg.Set("virtual_files", true, true); err != nil {
		return fail(err)
	}
	if err := cfg.Set("virtual_mountpoint", mountpoint, true); err != nil {
		return fail(err)
	}
	if err := cfg.Set("virtual_legacy_physical", false, true); err != nil {
		return fail(err)
	}
	if err := repository.RebindMovedRoot(backing, repositoryID); err != nil {
		return fail(err)
	}
	return nil
}

// autoVirtualizeExisting converts a legacy physical installation to the
// virtual-folder layout at GUI startup. Virtual mode is the client's only
// mode, so an old config (virtual_files=false) is migrated once: the folder
// becomes the mountpoint and its files move to the hidden backing. It is
// deliberately conservative: it does nothing when the folder is missing
// (unmounted volume), the config was never bootstrapped, a virtual mount is
// running, or the user explicitly opted out with virtual-demigrate
// (virtual_legacy_physical). On failure the physical folder is left untouched
// so the app keeps working.
func autoVirtualizeExisting(cfg *config.Config) (bool, error) {
	if cfg == nil || runtime.GOOS != "linux" || cfg.Ghost() || cfg.Bool("virtual_files") || cfg.Bool("virtual_legacy_physical") {
		return false, nil
	}
	oldRoot := cfg.LocalRoot()
	if oldRoot == "" || cfg.RepositoryID() == "" {
		return false, nil
	}
	if info, err := os.Stat(oldRoot); err != nil || !info.IsDir() {
		return false, nil
	}
	stateDir := virtualStateDir()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return false, err
	}
	lockFile, err := os.OpenFile(filepath.Join(stateDir, "virtual-mount.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	defer lockFile.Close()
	if err := filelock.Lock(lockFile, true, true); err != nil {
		return false, fmt.Errorf("mount virtuale attivo")
	}
	defer filelock.Unlock(lockFile)
	backing := filepath.Join(stateDir, "virtual-backing")
	if err := migrateVirtualLayout(cfg, oldRoot, backing, oldRoot); err != nil {
		return false, err
	}
	return true, nil
}

// demigrateCore performs the layout reversal itself (assumes the caller
// already quiesced GUI and mount): empty the mountpoint, rename the
// backing tree back to the user folder, rewrite the config to physical
// mode and rebind the repository marker to the restored path.
func demigrateCore(cfg *config.Config, backing, mountpoint string) error {
	if err := validateDisjointDirs(backing, mountpoint); err != nil {
		return err
	}
	entries, err := os.ReadDir(mountpoint)
	if err != nil {
		return fmt.Errorf("mountpoint non accessibile: %w", err)
	}
	for _, entry := range entries {
		if entry.Name() != virtualMountMarker {
			return fmt.Errorf("mountpoint %s non vuoto oltre al marker: contenuto inatteso (%s)", mountpoint, entry.Name())
		}
	}
	if info, err := os.Stat(backing); err != nil || !info.IsDir() {
		return fmt.Errorf("backing %s non trovata", backing)
	}
	_ = os.Remove(filepath.Join(mountpoint, virtualMountMarker))
	if err := os.Remove(mountpoint); err != nil {
		return fmt.Errorf("rimozione mountpoint: %w", err)
	}
	if err := os.Rename(backing, mountpoint); err != nil {
		return fmt.Errorf("spostamento %s -> %s fallito: %w", backing, mountpoint, err)
	}
	recover := func(err error) error {
		return fmt.Errorf("%w — RECUPERO: rinomina %s in %s e ripristina il backup in %s", err, mountpoint, backing, config.DefaultPath()+".pre-demigrate-*")
	}
	if err := cfg.Set("local_root", mountpoint, true); err != nil {
		return recover(err)
	}
	if err := cfg.Set("virtual_files", false, true); err != nil {
		return recover(err)
	}
	if err := cfg.Set("virtual_mountpoint", "", true); err != nil {
		return recover(err)
	}
	// Legacy escape hatch: keep the automatic startup conversion from
	// switching this PC back to virtual after an explicit demigrate.
	if err := cfg.Set("virtual_legacy_physical", true, true); err != nil {
		return recover(err)
	}
	if err := repository.RebindMovedRoot(mountpoint, cfg.RepositoryID()); err != nil {
		return recover(err)
	}
	return nil
}

// virtualDemigrate returns a virtual-files PC to the physical layout:
// stop the mount service, rename the hidden backing tree back to the
// user folder, and repoint the config at it. Requires the GUI closed
// and the mount stopped (it stops the systemd unit itself when present).
func virtualDemigrate(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !cfg.Bool("virtual_files") {
		fmt.Fprintln(os.Stderr, "virtual_files non attivo su questo PC: niente da de-virtualizzare")
		os.Exit(1)
	}
	flags := flag.NewFlagSet("virtual-demigrate", flag.ContinueOnError)
	backingFlag := flags.String("backing-dir", "", "backing da ripristinare (default: local_root configurato)")
	mountpointFlag := flags.String("mountpoint", "", "cartella utente (default: virtual_mountpoint configurato)")
	if err := flags.Parse(rest); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if _, err := ipc.Send("status", ""); err == nil {
		fmt.Fprintln(os.Stderr, "GUI in esecuzione: chiudila prima della de-virtualizzazione")
		os.Exit(1)
	}
	// Stop the mount keeper first so its lock is free and nothing serves
	// the mountpoint while we swap the directories underneath it.
	if runtime.GOOS == "linux" {
		_ = exec.Command("systemctl", "--user", "stop", "nasbox-virtual.service").Run()
	}
	stateDir := virtualStateDir()
	lockFile, err := os.OpenFile(filepath.Join(stateDir, "virtual-mount.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer lockFile.Close()
	if err := filelock.Lock(lockFile, true, true); err != nil {
		fmt.Fprintln(os.Stderr, "mount virtuale ancora attivo: fermalo prima (systemctl --user stop nasbox-virtual.service)")
		os.Exit(1)
	}
	defer filelock.Unlock(lockFile)

	backing := *backingFlag
	if backing == "" {
		backing = cfg.LocalRoot()
	}
	mountpoint := *mountpointFlag
	if mountpoint == "" {
		mountpoint = cfg.String("virtual_mountpoint")
	}
	if mountpoint == "" {
		fmt.Fprintln(os.Stderr, "virtual_mountpoint non configurato: usa --mountpoint")
		os.Exit(1)
	}
	configFile := cfgPath
	if configFile == "" {
		configFile = config.DefaultPath()
	}
	if content, err := os.ReadFile(configFile); err == nil {
		_ = os.WriteFile(configFile+".pre-demigrate-"+time.Now().Format("20060102-150405"), content, 0o600)
	}
	if err := demigrateCore(cfg, backing, mountpoint); err != nil {
		fmt.Fprintln(os.Stderr, "virtual-demigrate:", err)
		os.Exit(1)
	}
	if runtime.GOOS == "linux" {
		_ = exec.Command("systemctl", "--user", "disable", "nasbox-virtual.service").Run()
	}
	fmt.Printf("De-virtualizzazione completata: %s e di nuovo la cartella fisica sincronizzata.\n", mountpoint)
	fmt.Println("Avvia la GUI: il motore ripartira dalla cartella fisica.")
}

// virtualEvict makes tracked local files online-only ("solo online"): the
// GUI-routed path schedules the eviction inside the running app (store and
// engine locks held there); with no GUI it falls back to the local engine.
// The legacy command name "virtual-evict" is kept as an alias of "evict".
func virtualEvict(args []string) {
	cfgPath, raw := splitConfigFlag(args)
	if len(raw) == 0 {
		fmt.Fprintln(os.Stderr, "uso: nasbox evict <percorso> [...]")
		os.Exit(2)
	}
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		notifyActionErrors("evict", []string{err.Error()})
		os.Exit(1)
	}
	if err := checkEvictConfig(cfg); err != nil {
		notifyActionError("evict", err.Error())
		os.Exit(1)
	}
	valid, pathErrors := parseActionPaths(cfg, raw, true)
	failures := append([]string{}, pathErrors...)
	if len(valid) == 0 {
		notifyActionErrors("evict", failures)
		os.Exit(1)
	}
	accepted, ipcFailures, pending := routeOrLocalAction("evict", cfgPath, valid)
	failures = append(failures, ipcFailures...)
	done := accepted
	if len(pending) > 0 {
		localDone, localFailures := evictLocalPaths(cfg, pending)
		done = append(done, localDone...)
		for _, path := range pending {
			if reason, ok := localFailures[path]; ok {
				failures = append(failures, fmt.Sprintf("%s: %s", path, reason))
			}
		}
	}
	if len(done) <= 50 {
		for _, rel := range done {
			fmt.Printf("online-only: %s\n", rel)
		}
	} else {
		fmt.Printf("online-only: %d file\n", len(done))
	}
	if len(failures) > 0 {
		notifyActionErrors("evict", failures)
		os.Exit(1)
	}
}

// expandEvictTargets delegates to the engine implementation (kept as a
// thin wrapper for the existing tests).
func expandEvictTargets(entries map[string]state.EntryState, args []string) []string {
	return engine.ExpandEvictTargets(entries, args)
}

// systemdQuoteArg quotes one ExecStart argument and escapes systemd
// specifier (%) and environment ($) expansion plus backslash/double-quote.
func systemdQuoteArg(value string) string {
	value = strings.ReplaceAll(value, "%", "%%")
	value = strings.ReplaceAll(value, "$", "$$")
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return `"` + value + `"`
}

// systemdExecStart builds the ExecStart command line for the mount unit,
// adding --config when a custom config file is in use.
func systemdExecStart(exe, cfgPath string) string {
	parts := []string{systemdQuoteArg(exe), "mount"}
	if cfgPath != "" {
		parts = append(parts, "--config", systemdQuoteArg(cfgPath))
	}
	return strings.Join(parts, " ")
}

// virtualSystemdUnit is the user unit that keeps the mount alive across
// logins (same content as packaging/nasbox-virtual.service, with the
// running binary's absolute path baked in).
func virtualSystemdUnit(exe string) string {
	return virtualSystemdUnitWithConfig(exe, "")
}

// virtualSystemdUnitWithConfig is virtualSystemdUnit with an optional custom
// config path forwarded to the mount process.
func virtualSystemdUnitWithConfig(exe, cfgPath string) string {
	return fmt.Sprintf(`[Unit]
Description=NASBox virtual (online-only) mount
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=always
RestartSec=10
TimeoutStopSec=15s

[Install]
WantedBy=default.target
`, systemdExecStart(exe, cfgPath))
}

// installVirtualService writes the systemd user unit that keeps the mount
// alive and enables it now. Shared by virtual-setup and by virtual-service,
// which the first-run wizard runs when the virtual folder is chosen.
func installVirtualService(exe, cfgPath string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		return err
	}
	unitPath := filepath.Join(unitDir, "nasbox-virtual.service")
	if err := os.WriteFile(unitPath, []byte(virtualSystemdUnitWithConfig(exe, cfgPath)), 0o644); err != nil {
		return err
	}
	_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	if err := exec.Command("systemctl", "--user", "enable", "--now", "nasbox-virtual.service").Run(); err != nil {
		return fmt.Errorf("systemctl enable --now: %w", err)
	}
	// The unit may already be active from an earlier layout or binary:
	// restart it so the new unit/env is picked up. Best effort.
	_ = exec.Command("systemctl", "--user", "try-restart", "nasbox-virtual.service").Run()
	return nil
}

// virtualService installs and starts the mount service on a PC already in
// virtual mode, without touching the GUI or the folder layout.
func virtualService(args []string) {
	cfgPath, _ := splitConfigFlag(args)
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !cfg.Bool("virtual_files") || cfg.String("virtual_mountpoint") == "" {
		fmt.Fprintln(os.Stderr, "virtual-service: questo PC non usa la cartella virtuale")
		os.Exit(1)
	}
	if runtime.GOOS != "linux" {
		fmt.Println("virtual-service: systemd non disponibile su questo OS; avvia il mount con: nasbox-go mount")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := installVirtualService(exe, cfgPath); err != nil {
		fmt.Fprintln(os.Stderr, "virtual-service:", err, "(avvia a mano con: nasbox-go mount)")
		os.Exit(1)
	}
	fmt.Println("virtual-service: servizio nasbox-virtual attivo (avvio automatico al login)")
}

// virtualGUIRestartArgs builds the argv used to relaunch the GUI after
// virtual-setup, forwarding a custom --config when one was given.
func virtualGUIRestartArgs(cfgPath string) []string {
	args := []string{"gui"}
	if cfgPath != "" {
		args = append(args, "--config", cfgPath)
	}
	return args
}

// virtualSetup is the one-shot path to a virtual-files PC: quit the GUI
// cleanly (IPC), run the migration, install+enable the systemd user unit
// that keeps the mount alive, and restart the GUI detached. Safe to run
// again on an already-virtual PC (migration step is skipped; the unit is
// refreshed and the mount restarted).
func virtualSetup(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	flags := flag.NewFlagSet("virtual-setup", flag.ContinueOnError)
	backingFlag := flags.String("backing-dir", "", "backing nascosto (default: stato/virtual-backing)")
	mountpointFlag := flags.String("mountpoint", "", "cartella utente da montare (default: local_root attuale)")
	if err := flags.Parse(rest); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	run := func(name string, argv ...string) error {
		cmd := exec.Command(name, argv...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if cfgPath != "" {
			cmd.Args = append(cmd.Args, "--config", cfgPath)
		}
		return cmd.Run()
	}
	guiWasRunning := false
	if _, err := ipc.Send("status", ""); err == nil {
		guiWasRunning = true
		fmt.Println("virtual-setup: chiudo la GUI per la migrazione…")
		_, _ = ipc.Send("quit", "")
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := ipc.Send("status", ""); err != nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if _, err := ipc.Send("status", ""); err == nil {
			fmt.Fprintln(os.Stderr, "virtual-setup: la GUI non si e chiusa; chiudila a mano e riprova")
			os.Exit(1)
		}
	}
	if !cfg.Bool("virtual_files") {
		migrateArgs := []string{}
		if *backingFlag != "" {
			migrateArgs = append(migrateArgs, "--backing-dir", *backingFlag)
		}
		if *mountpointFlag != "" {
			migrateArgs = append(migrateArgs, "--mountpoint", *mountpointFlag)
		}
		if err := run(exe, append([]string{"virtual-migrate"}, migrateArgs...)...); err != nil {
			fmt.Fprintln(os.Stderr, "virtual-setup: migrazione fallita:", err)
			os.Exit(1)
		}
		// Reload config: the migration rewrote local_root/virtual_files.
		cfg, err = loadConfigFrom(cfgPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if runtime.GOOS == "linux" {
		if err := installVirtualService(exe, cfgPath); err != nil {
			fmt.Fprintf(os.Stderr, "virtual-setup: avviso: %v (avvia a mano con: nasbox-go mount)\n", err)
		} else {
			fmt.Println("virtual-setup: servizio nasbox-virtual attivo (avvio automatico al login)")
		}
	} else {
		fmt.Println("virtual-setup: systemd non disponibile su questo OS; avvia il mount con: nasbox-go mount")
	}
	if guiWasRunning {
		fmt.Println("virtual-setup: riavvio la GUI…")
		guiArgs := virtualGUIRestartArgs(cfgPath)
		var cmd *exec.Cmd
		if setsidPath, lookErr := exec.LookPath("setsid"); lookErr == nil {
			cmd = exec.Command(setsidPath, append([]string{exe}, guiArgs...)...)
		} else {
			cmd = exec.Command(exe, guiArgs...)
		}
		cmd.Stdout = nil
		cmd.Stderr = nil
		cmd.Stdin = nil
		if err := cmd.Start(); err == nil {
			_ = cmd.Process.Release()
		} else {
			fmt.Fprintf(os.Stderr, "virtual-setup: avviso: riavvio GUI: %v\n", err)
		}
	}
	fmt.Println("virtual-setup: completato. La cartella utente e ora il mount virtuale; usa 'nasbox-go virtual-evict <cartella>' per liberare spazio.")
}
