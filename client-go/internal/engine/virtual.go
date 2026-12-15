package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"nasbox-go/internal/classify"
	"nasbox-go/internal/config"
	"nasbox-go/internal/state"
)

// ExpandEvictTargets resolves evict arguments (files, directories, ".")
// to the sorted set of tracked file paths they cover. Only entries with
// a digest (live files) are included; tombstones and untracked paths are
// skipped by construction.
func ExpandEvictTargets(entries map[string]state.EntryState, args []string) []string {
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

// EvictVirtualFiles makes tracked files online-only: each backing copy
// that still matches its baseline (size+mtime fast path, else digest) is
// removed and the placeholder registered; anything else (untracked,
// locally modified, unreadable) is left untouched and reported in
// failures keyed by path. The NAS copy is never touched.
func EvictVirtualFiles(cfg *config.Config, store *state.Store, targets []string) (done []string, failures map[string]string) {
	failures = map[string]string{}
	repository := cfg.LocalRepositoryID()
	root := cfg.LocalRoot()
	for _, rel := range targets {
		baseline, ok := func() (state.EntryState, bool) {
			entries, err := store.EntrySnapshot(repository)
			if err != nil {
				failures[rel] = err.Error()
				return state.EntryState{}, false
			}
			e, ok := entries[rel]
			return e, ok
		}()
		if _, failed := failures[rel]; failed {
			continue
		}
		if !ok || baseline.Digest == "" {
			failures[rel] = "non tracciato da questo PC"
			continue
		}
		backingFile := filepath.Join(root, filepath.FromSlash(rel))
		if info, err := os.Stat(backingFile); err == nil {
			if !info.Mode().IsRegular() {
				failures[rel] = "non e un file regolare"
				continue
			}
			unmodified := info.Size() == baseline.Size && info.ModTime().UnixNano() == baseline.MTimeNS
			if !unmodified {
				digest, err := hashFile(backingFile)
				if err != nil {
					failures[rel] = err.Error()
					continue
				}
				unmodified = digest == baseline.Digest
			}
			if !unmodified {
				failures[rel] = "modificato in locale e non sincronizzato: sincronizza prima"
				continue
			}
			if err := os.Remove(backingFile); err != nil {
				failures[rel] = err.Error()
				continue
			}
		}
		if err := store.SetVirtualOnly(repository, rel, baseline); err != nil {
			failures[rel] = err.Error()
			continue
		}
		done = append(done, rel)
	}
	return done, failures
}

// applyVirtualOnly reconciles the virtual-only registry with the current
// manifest and synthesizes local entries for placeholders, so the planner
// sees them as present-and-unchanged instead of locally deleted. It is a
// no-op unless virtual_files is enabled in the client config.
//
// Semantics per registered path:
//   - materialized in the backing tree: the real scan wins (local edits
//     upload normally) and the registry row is dropped;
//   - remote changed since the placeholder fingerprint: the placeholder
//     follows the remote — registry, baseline entry and local observation
//     are all refreshed to the remote fingerprint, so the synthesized
//     entry compares equal everywhere and nothing is downloaded;
//   - remote gone (deleted/tombstoned elsewhere): the registry row is
//     dropped and the normal deletion-adoption flow takes over;
//   - otherwise: a synthesized local entry with the placeholder
//     fingerprint is injected, making the file look present-and-unchanged.
func applyVirtualOnly(
	cfg *config.Config,
	store *state.Store,
	local map[string]localFile,
	entries map[string]state.EntryState,
	manifest map[string]classify.RemoteState,
) error {
	if !cfg.Bool("virtual_files") {
		return nil
	}
	repository := cfg.LocalRepositoryID()
	virtual, err := store.VirtualOnlySnapshot(repository)
	if err != nil {
		return err
	}
	for path, placeholder := range virtual {
		// Materialized means a real regular file in the backing tree
		// RIGHT NOW, verified by stat — never the local scan map, whose
		// incremental carryover can keep a just-evicted file "present"
		// for one pass and would wrongly drop the registry row, turning
		// the following pass into a propagated deletion.
		backingFile := filepath.Join(cfg.LocalRoot(), filepath.FromSlash(path))
		if info, err := os.Lstat(backingFile); err == nil && info.Mode().IsRegular() {
			if err := store.DeleteVirtualOnly(repository, path); err != nil {
				return fmt.Errorf("virtual: rimozione registro %s: %w", path, err)
			}
			continue
		}
		remoteState, ok := manifest[path]
		if !ok || remoteState.Kind != "FILE" {
			if err := store.DeleteVirtualOnly(repository, path); err != nil {
				return fmt.Errorf("virtual: rimozione registro %s: %w", path, err)
			}
			continue
		}
		if excluded(cfg, path) {
			continue
		}
		current := state.EntryState{
			Digest: remoteState.Digest, Size: remoteState.Size,
			MTimeNS: remoteState.MTimeNS, Causal: remoteState.Causal,
		}
		if placeholder != current {
			if err := store.SetVirtualOnly(repository, path, current); err != nil {
				return fmt.Errorf("virtual: aggiornamento registro %s: %w", path, err)
			}
			if err := store.RecordEntry(repository, path, current); err != nil {
				return fmt.Errorf("virtual: baseline %s non aggiornata: %w", path, err)
			}
			if err := store.RecordVirtualObservation(repository, path, current); err != nil {
				return fmt.Errorf("virtual: osservazione %s non aggiornata: %w", path, err)
			}
			entries[path] = current
			placeholder = current
		}
		local[path] = localFile{
			Digest: placeholder.Digest, Size: placeholder.Size, MTimeNS: placeholder.MTimeNS,
		}
	}
	return nil
}
