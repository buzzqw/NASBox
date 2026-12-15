package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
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
