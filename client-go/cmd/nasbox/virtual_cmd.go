package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"nasbox-go/internal/config"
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
	configFile := cfgPath
	if configFile == "" {
		configFile = config.DefaultPath()
	}
	if err := os.Rename(oldRoot, backing); err != nil {
		fmt.Fprintf(os.Stderr, "spostamento %s -> %s fallito: %v\n", oldRoot, backing, err)
		fmt.Fprintln(os.Stderr, "suggerimento: backing e root devono stare sullo stesso filesystem (sposta a mano e riprova)")
		os.Exit(1)
	}
	// Point of no return: from here, failures print recovery instructions.
	recoverMsg := fmt.Sprintf("RECUPERO: rinomina %s in %s e ripristina il backup %s", backing, oldRoot, configFile+".pre-virtual-*")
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
	if content, err := os.ReadFile(configFile); err == nil {
		backup := configFile + ".pre-virtual-" + time.Now().Format("20060102-150405")
		_ = os.WriteFile(backup, content, 0o600)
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
	failed := 0
	for _, rel := range targets {
		baseline := entries[rel]
		backingFile := filepath.Join(cfg.LocalRoot(), filepath.FromSlash(rel))
		if info, err := os.Stat(backingFile); err == nil {
			if !info.Mode().IsRegular() {
				fmt.Fprintf(os.Stderr, "virtual-evict: %s non e un file regolare\n", rel)
				failed++
				continue
			}
			// Fast path: untouched materialized files keep the remote
			// size+mtime, so only a real mismatch needs the hash. This
			// keeps a whole-tree evict to stat-only speed.
			unmodified := info.Size() == baseline.Size && info.ModTime().UnixNano() == baseline.MTimeNS
			if !unmodified {
				digest, err := hashFileHex(backingFile)
				if err != nil {
					fmt.Fprintf(os.Stderr, "virtual-evict: %s: %v\n", rel, err)
					failed++
					continue
				}
				unmodified = digest == baseline.Digest
			}
			if !unmodified {
				fmt.Fprintf(os.Stderr, "virtual-evict: %s ha modifiche locali non sincronizzate (digest diverso): sincronizza prima\n", rel)
				failed++
				continue
			}
			if err := os.Remove(backingFile); err != nil {
				fmt.Fprintf(os.Stderr, "virtual-evict: %s: %v\n", rel, err)
				failed++
				continue
			}
		}
		if err := store.SetVirtualOnly(repositoryID, rel, baseline); err != nil {
			fmt.Fprintf(os.Stderr, "virtual-evict: %s: %v\n", rel, err)
			failed++
			continue
		}
		if len(targets) <= 50 {
			fmt.Printf("online-only: %s\n", rel)
		}
	}
	if len(targets) > 50 {
		fmt.Printf("online-only: %d file\n", len(targets)-failed)
	}
	if failed > 0 {
		os.Exit(1)
	}
}

// expandEvictTargets resolves evict arguments (files, directories, ".")
// to the sorted set of tracked file paths they cover. Only entries with
// a digest (live files) are included; tombstones and untracked paths are
// skipped by construction.
func expandEvictTargets(entries map[string]state.EntryState, args []string) []string {
	set := map[string]bool{}
	for _, arg := range args {
		rel := strings.Trim(arg, "/")
		if rel == "" || rel == "." {
			for p, e := range entries {
				if e.Digest != "" {
					set[p] = true
				}
			}
			continue
		}
		if strings.Contains(rel, "..") {
			continue
		}
		if e, ok := entries[rel]; ok && e.Digest != "" {
			set[rel] = true
			continue
		}
		prefix := rel + "/"
		for p, e := range entries {
			if e.Digest != "" && strings.HasPrefix(p, prefix) {
				set[p] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func hashFileHex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
