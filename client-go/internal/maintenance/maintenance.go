// Package maintenance removes client-side leftovers that no longer belong to
// a live process: stale download locks and pre-migration copies of the state
// database. It is best-effort, runs once per command and never fails the app.
package maintenance

import (
	"os"
	"path/filepath"
	"time"

	"nasbox-go/internal/diagnostics"
	"nasbox-go/internal/transfer"
)

const (
	// downloadLockMaxAge is older than any transfer worth resuming; the lock
	// file itself is empty and only survives a crash.
	downloadLockMaxAge = 7 * 24 * time.Hour
	// stateBackupMaxAge keeps the pre-upgrade copies of sync-state.sqlite3
	// (one per migration) for a month, then reclaims the space.
	stateBackupMaxAge = 30 * 24 * time.Hour
)

// Result counts what a maintenance run removed.
type Result struct {
	DownloadLocks int
	StateBackups  int
}

// Run prunes old artifacts in the shared XDG state directory.
func Run() Result {
	var result Result
	result.DownloadLocks, _ = transfer.PruneStaleDownloadLocks(downloadLockMaxAge)
	dir, err := diagnostics.DefaultDir()
	if err != nil {
		return result
	}
	matches, err := filepath.Glob(filepath.Join(dir, "sync-state.sqlite3.pre-*"))
	if err != nil {
		return result
	}
	cutoff := time.Now().Add(-stateBackupMaxAge)
	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(path); err == nil {
			result.StateBackups++
		}
	}
	return result
}
