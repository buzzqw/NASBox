package engine

import (
	"fmt"
	"os"
	"path/filepath"

	"nasbox-go/internal/classify"
	"nasbox-go/internal/config"
	"nasbox-go/internal/state"
)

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
