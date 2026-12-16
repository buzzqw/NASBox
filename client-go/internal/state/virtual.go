package state

import (
	"database/sql"
	"math"
	"strings"
	"time"
)

// Virtual-only registry (phase 3): files intentionally present only on
// the NAS on this PC. The sync engine treats a registered path absent
// from the backing tree as "present remotely, not materialized" instead
// of a local deletion; see engine.syncPass's virtual reconciliation.

// SetVirtualOnly records (or refreshes) the placeholder fingerprint.
func (s *Store) SetVirtualOnly(repository, path string, entry EntryState) error {
	_, err := s.db.Exec(`
		INSERT INTO virtual_only(repository, path, digest, size, mtime_ns, causal, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repository, path) DO UPDATE SET
			digest=excluded.digest, size=excluded.size, mtime_ns=excluded.mtime_ns,
			causal=excluded.causal, updated_at=excluded.updated_at
	`, repository, path, entry.Digest, entry.Size, entry.MTimeNS, entry.Causal,
		float64(time.Now().UnixNano())/1e9)
	return err
}

// DeleteVirtualOnly removes a path from the registry (materialized,
// unlinked through the mount, or dropped).
func (s *Store) DeleteVirtualOnly(repository, path string) error {
	_, err := s.db.Exec(`DELETE FROM virtual_only WHERE repository = ? AND path = ?`, repository, path)
	return err
}

// RecordVirtualObservation fixes the local observation of a placeholder
// to the remote fingerprint/causal, so the planner's UnchangedCausal
// check treats the synthesized local entry as untouched (no fake local
// edit, no conflict) when the remote side moved.
func (s *Store) RecordVirtualObservation(repository, path string, entry EntryState) error {
	_, err := s.db.Exec(`
		INSERT INTO local_observation(repository, path, digest, size, mtime_ns, causal, observed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repository, path) DO UPDATE SET
			digest=excluded.digest, size=excluded.size, mtime_ns=excluded.mtime_ns,
			causal=excluded.causal, observed_at=excluded.observed_at
	`, repository, path, entry.Digest, entry.Size, entry.MTimeNS, entry.Causal,
		float64(time.Now().UnixNano())/1e9)
	return err
}

// VirtualBaselineFor returns the recorded baseline of path when the path is
// currently tracked as a virtual-only placeholder or as an auto-materialized
// backing file. The watcher uses it to recognise the mount's own fetches:
// those writes land with the exact baseline fingerprint and metadata and must
// not wake a sync pass as if the user had edited the file.
func (s *Store) VirtualBaselineFor(repository, path string) (EntryState, bool, error) {
	row := s.db.QueryRow(`
		SELECT e.digest, e.size, e.mtime_ns, e.causal
		FROM entry e
		WHERE e.repository = ? AND e.path = ?
		  AND (
		    EXISTS (SELECT 1 FROM virtual_materialized m WHERE m.repository = e.repository AND m.path = e.path)
		    OR EXISTS (SELECT 1 FROM virtual_only v WHERE v.repository = e.repository AND v.path = e.path)
		  )
	`, repository, path)
	var digest, causal sql.NullString
	var size, mtimeNS sql.NullInt64
	if err := row.Scan(&digest, &size, &mtimeNS, &causal); err != nil {
		if err == sql.ErrNoRows {
			return EntryState{}, false, nil
		}
		return EntryState{}, false, err
	}
	entry := EntryState{}
	if digest.Valid {
		entry.Digest = digest.String
	}
	if causal.Valid {
		entry.Causal = causal.String
	}
	if size.Valid {
		entry.Size = size.Int64
	}
	if mtimeNS.Valid {
		entry.MTimeNS = mtimeNS.Int64
	}
	return entry, true, nil
}

// VirtualOnlySnapshot returns every registered placeholder fingerprint.
func (s *Store) VirtualOnlySnapshot(repository string) (map[string]EntryState, error) {
	rows, err := s.db.Query(`
		SELECT path, digest, size, mtime_ns, causal FROM virtual_only WHERE repository = ?
	`, repository)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]EntryState)
	for rows.Next() {
		var path string
		var digest, causal sql.NullString
		var size, mtimeNS sql.NullInt64
		if err := rows.Scan(&path, &digest, &size, &mtimeNS, &causal); err != nil {
			return nil, err
		}
		entry := EntryState{}
		if digest.Valid {
			entry.Digest = digest.String
		}
		if causal.Valid {
			entry.Causal = causal.String
		}
		if size.Valid {
			entry.Size = size.Int64
		}
		if mtimeNS.Valid {
			entry.MTimeNS = mtimeNS.Int64
		}
		result[path] = entry
	}
	return result, rows.Err()
}

// VirtualMaterializedRow is one auto-materialized file tracked for
// auto-eviction (opened through the virtual mount, not explicitly pinned).
type VirtualMaterializedRow struct {
	Path           string
	MaterializedAt time.Time
	LastAccessAt   time.Time
	Pinned         bool
	Modified       bool
	EvictAfter     time.Time
}

func timeToUnixSeconds(t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	return float64(t.UnixNano()) / 1e9
}

func unixSecondsToTime(value float64) time.Time {
	if value == 0 {
		return time.Time{}
	}
	sec := math.Floor(value)
	nsec := math.Round((value - sec) * 1e9)
	if nsec >= 1e9 {
		sec++
		nsec -= 1e9
	}
	return time.Unix(int64(sec), int64(nsec))
}

// MarkVirtualMaterialized records that path was materialized automatically
// (opened through the mount). An existing row keeps its pin, modified flag
// and eviction deadline: re-materializing after a fetch must not silently
// reset the user's choices or an in-progress resync timer.
func (s *Store) MarkVirtualMaterialized(repository, path string, when time.Time) error {
	stamp := timeToUnixSeconds(when)
	_, err := s.db.Exec(`
		INSERT INTO virtual_materialized(repository, path, materialized_at, last_access_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(repository, path) DO UPDATE SET
			materialized_at=excluded.materialized_at,
			last_access_at=excluded.last_access_at
	`, repository, path, stamp, stamp)
	return err
}

// TouchVirtualAccess updates the last-access timestamp of an existing
// materialized row only when when is newer than the stored one. It never
// inserts a row.
func (s *Store) TouchVirtualAccess(repository, path string, when time.Time) error {
	stamp := timeToUnixSeconds(when)
	_, err := s.db.Exec(`
		UPDATE virtual_materialized SET last_access_at = ?
		WHERE repository = ? AND path = ? AND last_access_at < ?
	`, stamp, repository, path, stamp)
	return err
}

// hasParentSegment reports whether path contains a ".." component. Names
// containing ".." as a substring (for example "report..pdf") are valid.
func hasParentSegment(path string) bool {
	path = strings.ReplaceAll(path, "\\", "/")
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func matchesVirtualTarget(path string, target string) bool {
	target = strings.Trim(strings.TrimSpace(target), "/")
	if target == "" || target == "." {
		return true
	}
	if hasParentSegment(target) {
		return false
	}
	return path == target || strings.HasPrefix(path, target+"/")
}

func matchesVirtualTargets(path string, targets []string) bool {
	for _, target := range targets {
		if matchesVirtualTarget(path, target) {
			return true
		}
	}
	return false
}

// SetVirtualPinned sets or clears the pinned flag on existing materialized
// rows matching the exact paths or the folder/file targets ("." = all).
func (s *Store) SetVirtualPinned(repository string, paths []string, targets []string, pinned bool, when time.Time) error {
	if len(paths) == 0 && len(targets) == 0 {
		return nil
	}
	pathSet := make(map[string]bool, len(paths))
	for _, p := range paths {
		pathSet[strings.Trim(p, "/")] = true
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`SELECT path FROM virtual_materialized WHERE repository = ?`, repository)
	if err != nil {
		return err
	}
	var matched []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			rows.Close()
			return err
		}
		if pathSet[path] || matchesVirtualTargets(path, targets) {
			matched = append(matched, path)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	flag := 0
	if pinned {
		flag = 1
	}
	for _, path := range matched {
		if _, err := tx.Exec(`
			UPDATE virtual_materialized SET pinned = ?
			WHERE repository = ? AND path = ?
		`, flag, repository, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PinVirtualPaths marks existing materialized rows under targets ("Keep on
// this PC") as pinned, so auto-eviction never removes them.
func (s *Store) PinVirtualPaths(repository string, targets []string, when time.Time) error {
	return s.SetVirtualPinned(repository, nil, targets, true, when)
}

// MarkVirtualModified records that a materialized file differs locally from
// its baseline: it must not be auto-evicted until a successful sync records a
// new baseline (and the grace timer starts again).
func (s *Store) MarkVirtualModified(repository string, paths []string, when time.Time) error {
	if len(paths) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`
		UPDATE virtual_materialized SET modified = 1, evict_after = 0
		WHERE repository = ? AND path = ?
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, path := range paths {
		if _, err := stmt.Exec(repository, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkVirtualSynced records that local changes for modified rows were synced
// successfully: they become eligible for auto-eviction after hours. A
// non-positive hours disables auto-eviction for those rows (evict_after=0).
func (s *Store) MarkVirtualSynced(repository string, paths []string, when time.Time, hours int) error {
	if len(paths) == 0 {
		return nil
	}
	evictAfter := 0.0
	if hours > 0 {
		evictAfter = timeToUnixSeconds(when.Add(time.Duration(hours) * time.Hour))
	}
	access := timeToUnixSeconds(when)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`
		UPDATE virtual_materialized
		SET modified = 0, evict_after = ?, last_access_at = ?
		WHERE repository = ? AND path = ? AND modified = 1
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, path := range paths {
		if _, err := stmt.Exec(evictAfter, access, repository, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// VirtualMaterializedSnapshot returns every tracked auto-materialized row for
// repository.
func (s *Store) VirtualMaterializedSnapshot(repository string) (map[string]VirtualMaterializedRow, error) {
	rows, err := s.db.Query(`
		SELECT path, materialized_at, last_access_at, pinned, modified, evict_after
		FROM virtual_materialized WHERE repository = ? ORDER BY path
	`, repository)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]VirtualMaterializedRow)
	for rows.Next() {
		var row VirtualMaterializedRow
		var materializedAt, lastAccessAt, evictAfter float64
		var pinned, modified int
		if err := rows.Scan(&row.Path, &materializedAt, &lastAccessAt, &pinned, &modified, &evictAfter); err != nil {
			return nil, err
		}
		row.MaterializedAt = unixSecondsToTime(materializedAt)
		row.LastAccessAt = unixSecondsToTime(lastAccessAt)
		row.Pinned = pinned != 0
		row.Modified = modified != 0
		row.EvictAfter = unixSecondsToTime(evictAfter)
		result[row.Path] = row
	}
	return result, rows.Err()
}

// VirtualAutoEvictCandidates returns the unpinned materialized rows whose
// eviction deadline is due, ordered by eviction deadline.
func (s *Store) VirtualAutoEvictCandidates(repository string, now time.Time) ([]string, error) {
	rows, err := s.db.Query(`
		SELECT path FROM virtual_materialized
		WHERE repository = ? AND pinned = 0 AND evict_after > 0 AND evict_after <= ?
		ORDER BY evict_after, path
	`, repository, timeToUnixSeconds(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		result = append(result, path)
	}
	return result, rows.Err()
}

// DeleteVirtualMaterialized removes one path from the auto-materialization
// registry (manual eviction, unlink through the mount, dropped path).
func (s *Store) DeleteVirtualMaterialized(repository, path string) error {
	_, err := s.db.Exec(`DELETE FROM virtual_materialized WHERE repository = ? AND path = ?`, repository, path)
	return err
}

// DeleteVirtualMaterializedPaths removes several paths from the
// auto-materialization registry in one transaction.
func (s *Store) DeleteVirtualMaterializedPaths(repository string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`DELETE FROM virtual_materialized WHERE repository = ? AND path = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, path := range paths {
		if _, err := stmt.Exec(repository, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteVirtualMaterializedPrefix removes the row for prefix itself and every
// row under it (folder cleanup). An empty or "." prefix clears the whole
// repository.
func (s *Store) DeleteVirtualMaterializedPrefix(repository, prefix string) error {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" || prefix == "." {
		_, err := s.db.Exec(`DELETE FROM virtual_materialized WHERE repository = ?`, repository)
		return err
	}
	if hasParentSegment(prefix) {
		return nil
	}
	childPrefix := prefix + "/"
	_, err := s.db.Exec(`
		DELETE FROM virtual_materialized
		WHERE repository = ? AND (path = ? OR substr(path, 1, length(?)) = ?)
	`, repository, prefix, childPrefix, childPrefix)
	return err
}

// RegisterVirtualPlaceholders records new placeholders in one transaction:
// registry row, sync baseline and local observation, all set to the remote
// fingerprint. A fresh virtual install registers the whole remote tree on
// its first pass, so row-by-row commits would cost minutes.
func (s *Store) RegisterVirtualPlaceholders(repository string, placeholders map[string]EntryState) error {
	if len(placeholders) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := float64(time.Now().UnixNano()) / 1e9
	statements := []string{
		`INSERT INTO virtual_only(repository, path, digest, size, mtime_ns, causal, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repository, path) DO UPDATE SET
			digest=excluded.digest, size=excluded.size, mtime_ns=excluded.mtime_ns,
			causal=excluded.causal, updated_at=excluded.updated_at`,
		`INSERT INTO entry(repository, path, digest, size, mtime_ns, causal, synced_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repository, path) DO UPDATE SET
			digest=excluded.digest, size=excluded.size, mtime_ns=excluded.mtime_ns,
			causal=excluded.causal, synced_at=excluded.synced_at`,
		`INSERT INTO local_observation(repository, path, digest, size, mtime_ns, causal, observed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repository, path) DO UPDATE SET
			digest=excluded.digest, size=excluded.size, mtime_ns=excluded.mtime_ns,
			causal=excluded.causal, observed_at=excluded.observed_at`,
	}
	prepared := make([]*sql.Stmt, 0, len(statements))
	for _, statement := range statements {
		stmt, err := tx.Prepare(statement)
		if err != nil {
			return err
		}
		defer stmt.Close()
		prepared = append(prepared, stmt)
	}
	for path, entry := range placeholders {
		for _, stmt := range prepared {
			if _, err := stmt.Exec(repository, path, entry.Digest, entry.Size, entry.MTimeNS, entry.Causal, now); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
