package serverd

import (
	"path/filepath"
	"time"
)

// maintainDatabases keeps the SQLite state healthy without adding I/O spikes:
// PRAGMA optimize once a day, and a full VACUUM only when it is actually worth
// it, inside the nightly scrub window and at most once every 30 days.
func (c *Context) maintainDatabases() {
	p := c.paths()
	optimizeStamp := filepath.Join(p.Dir, "db-optimize.stamp")
	if stampOlderThan(optimizeStamp, 24*time.Hour) {
		err := c.withJournalLock(func() error {
			index, err := openMetadataIndex(p)
			if err != nil {
				return err
			}
			defer index.Close()
			return index.optimize()
		})
		if err != nil {
			c.logEvent("db_optimize_error", map[string]any{"error": err.Error()})
		} else {
			touchStamp(optimizeStamp)
		}
	}

	if !c.inScrubWindow() {
		return
	}
	vacuumStamp := filepath.Join(p.Dir, "db-vacuum.stamp")
	if !stampOlderThan(vacuumStamp, 30*24*time.Hour) {
		return
	}
	var pages, pageSize, free int64
	var reclaimed int64
	err := c.withJournalLock(func() error {
		index, err := openMetadataIndex(p)
		if err != nil {
			return err
		}
		defer index.Close()
		pages, pageSize, free, err = index.freelistStats()
		if err != nil {
			return err
		}
		// Small freelists are reused by later inserts: no need to rewrite
		// a ~74 MB file on a rotational disk for a few megabytes.
		if free < 2048 || pages == 0 || free*100/pages < 20 {
			return nil
		}
		reclaimed = free * pageSize
		_, err = withLowPriority(func() (any, error) {
			return nil, index.vacuum()
		}, int(parseConfigInt(c.Config["CHUNK_SCRUB_NICE"], 10)))
		return err
	})
	if err != nil {
		c.logEvent("db_vacuum_error", map[string]any{"error": err.Error()})
		return
	}
	// Do not consume the 30-day slot when there was nothing to reclaim:
	// a later pass may find a larger freelist.
	if reclaimed > 0 {
		touchStamp(vacuumStamp)
		c.logEvent("db_vacuum", map[string]any{"reclaimed_bytes": reclaimed})
	}
}
