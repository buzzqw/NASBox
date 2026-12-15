package state

import (
	"database/sql"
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
