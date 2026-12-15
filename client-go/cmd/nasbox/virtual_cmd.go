package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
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
	if oldRoot == "" {
		fmt.Fprintln(os.Stderr, "local_root non configurato")
		os.Exit(1)
	}
	if info, err := os.Stat(oldRoot); err != nil || !info.IsDir() {
		fmt.Fprintf(os.Stderr, "local_root non accessibile: %s\n", oldRoot)
		os.Exit(1)
	}
	repositoryID := cfg.RepositoryID()
	if repositoryID == "" {
		fmt.Fprintln(os.Stderr, "repository_id mancante: avvia una volta la GUI per completare il setup")
		os.Exit(1)
	}
	backing := *backingFlag
	if backing == "" {
		backing = filepath.Join(stateDir, "virtual-backing")
	}
	mountpoint := *mountpointFlag
	if mountpoint == "" {
		mountpoint = oldRoot
	}
	if entries, err := os.ReadDir(backing); err == nil && len(entries) > 0 {
		fmt.Fprintf(os.Stderr, "backing %s non vuota: migrazione gia fatta o residuo da rimuovere a mano\n", backing)
		os.Exit(1)
	}
	if mountpoint != oldRoot {
		if entries, err := os.ReadDir(mountpoint); err == nil && len(entries) > 0 {
			fmt.Fprintf(os.Stderr, "mountpoint %s non vuota: scegli una cartella vuota\n", mountpoint)
			os.Exit(1)
		}
	}
	// Canonical disjointness before anything moves: backing and
	// mountpoint must never overlap (mountpoint inside backing would
	// nest the FUSE tree inside the synced tree).
	if err := validateDisjointDirs(backing, mountpoint); err != nil {
		fmt.Fprintln(os.Stderr, "virtual-migrate:", err)
		os.Exit(1)
	}
	configFile := cfgPath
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
	if err := os.Rename(oldRoot, backing); err != nil {
		fmt.Fprintf(os.Stderr, "spostamento %s -> %s fallito: %v\n", oldRoot, backing, err)
		fmt.Fprintln(os.Stderr, "suggerimento: backing e root devono stare sullo stesso filesystem (sposta a mano e riprova)")
		os.Exit(1)
	}
	// Point of no return: from here, failures print recovery instructions.
	recoverMsg := fmt.Sprintf("RECUPERO: rinomina %s in %s e ripristina il backup %s", backing, oldRoot, configBackup)
	fail := func(err error) {
		fmt.Fprintln(os.Stderr, "migrazione interrotta:", err)
		fmt.Fprintln(os.Stderr, recoverMsg)
		os.Exit(1)
	}
	if err := os.MkdirAll(mountpoint, 0o755); err != nil {
		fail(err)
	}
	if err := prepareVirtualMountpoint(mountpoint); err != nil {
		fail(err)
	}
	if err := cfg.Set("local_root", backing, true); err != nil {
		fail(err)
	}
	if err := cfg.Set("virtual_files", true, true); err != nil {
		fail(err)
	}
	if err := cfg.Set("virtual_mountpoint", mountpoint, true); err != nil {
		fail(err)
	}
	if err := repository.RebindMovedRoot(backing, repositoryID); err != nil {
		fail(err)
	}
	fmt.Printf("Migrazione completata:\n  backing fisico: %s\n  cartella utente (mount): %s\n", backing, mountpoint)
	fmt.Println("Ora: avvia la GUI (il motore usera il backing) e poi: nasbox-go mount")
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

// virtualEvict makes tracked local files online-only: removes the backing
// copy and registers the placeholder, without touching the NAS copy. The
// engine then treats the file as present-remotely (no deletion, no
// re-download) until it is opened again.
func virtualEvict(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !cfg.Bool("virtual_files") {
		fmt.Fprintln(os.Stderr, "virtual_files non attivo: esegui prima 'nasbox-go virtual-migrate'")
		os.Exit(1)
	}
	// Bulk eviction must not race engine passes: a pass that snapshots
	// the backing tree mid-evict could read a just-removed backing file
	// (whose registry row is not in its snapshot yet) as a local
	// deletion and propagate it to the NAS. The GUI button path pauses
	// the runner instead; from the CLI, quit the GUI first.
	if _, err := ipc.Send("status", ""); err == nil {
		fmt.Fprintln(os.Stderr, "virtual-evict: GUI in esecuzione — chiudila prima (l'evict di massa deve avvenire a motore fermo)")
		os.Exit(1)
	}
	if len(rest) == 0 {
		fmt.Fprintln(os.Stderr, "uso: nasbox-go virtual-evict <percorso> [...]")
		os.Exit(2)
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	repositoryID := cfg.LocalRepositoryID()
	entries, err := store.EntrySnapshot(repositoryID)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Arguments expand to tracked files: a file path evicts itself, a
	// directory evicts every tracked file under it, "." evicts the whole
	// tree. Untracked local-only files are never touched (they may not
	// exist on the NAS at all).
	targets := expandEvictTargets(entries, rest)
	if len(targets) == 0 {
		fmt.Fprintln(os.Stderr, "virtual-evict: nessun file tracciato corrisponde agli argomenti")
		os.Exit(1)
	}
	done, failures := engine.EvictVirtualFiles(cfg, store, targets)
	for _, rel := range done {
		if len(targets) <= 50 {
			fmt.Printf("online-only: %s\n", rel)
		}
	}
	if len(targets) > 50 {
		fmt.Printf("online-only: %d file\n", len(done))
	}
	// Deterministic failure order for readable output.
	failedPaths := make([]string, 0, len(failures))
	for rel := range failures {
		failedPaths = append(failedPaths, rel)
	}
	sort.Strings(failedPaths)
	for _, rel := range failedPaths {
		fmt.Fprintf(os.Stderr, "virtual-evict: %s: %s\n", rel, failures[rel])
	}
	if len(failures) > 0 {
		os.Exit(1)
	}
}

// expandEvictTargets delegates to the engine implementation (kept as a
// thin wrapper for the existing tests).
func expandEvictTargets(entries map[string]state.EntryState, args []string) []string {
	return engine.ExpandEvictTargets(entries, args)
}

// virtualSystemdUnit is the user unit that keeps the mount alive across
// logins (same content as packaging/nasbox-virtual.service, with the
// running binary's absolute path baked in).
func virtualSystemdUnit(exe string) string {
	return fmt.Sprintf(`[Unit]
Description=NASBox virtual (online-only) mount
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s mount
Restart=on-failure
RestartSec=10
TimeoutStopSec=15s

[Install]
WantedBy=default.target
`, exe)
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
		home, _ := os.UserHomeDir()
		unitDir := filepath.Join(home, ".config", "systemd", "user")
		if err := os.MkdirAll(unitDir, 0o755); err == nil {
			unitPath := filepath.Join(unitDir, "nasbox-virtual.service")
			if err := os.WriteFile(unitPath, []byte(virtualSystemdUnit(exe)), 0o644); err == nil {
				_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
				if err := exec.Command("systemctl", "--user", "enable", "--now", "nasbox-virtual.service").Run(); err != nil {
					fmt.Fprintf(os.Stderr, "virtual-setup: avviso: systemctl enable --now: %v (avvia a mano con: nasbox-go mount)\n", err)
				} else {
					fmt.Println("virtual-setup: servizio nasbox-virtual attivo (avvio automatico al login)")
				}
			}
		}
	} else {
		fmt.Println("virtual-setup: systemd non disponibile su questo OS; avvia il mount con: nasbox-go mount")
	}
	if guiWasRunning {
		fmt.Println("virtual-setup: riavvio la GUI…")
		var cmd *exec.Cmd
		if setsidPath, lookErr := exec.LookPath("setsid"); lookErr == nil {
			cmd = exec.Command(setsidPath, exe, "gui")
		} else {
			cmd = exec.Command(exe, "gui")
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
