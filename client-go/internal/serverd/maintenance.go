package serverd

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type trashVersion struct {
	path      string
	size      int64
	createdAt time.Time
}

// trashVersionTime prefers the timestamp encoded in the history suffix. Rename
// preserves the original file mtime, so using modTime would delete a backup
// immediately when the source file itself was old.
func trashVersionTime(path string, modTime time.Time) time.Time {
	match := historySuffix.FindStringSubmatch(filepath.Base(path))
	if match == nil {
		return modTime
	}
	stamp, err := time.ParseInLocation("2006-01-02--15-04-05", match[1], time.UTC)
	if err != nil {
		return modTime
	}
	if match[3] != "" {
		micros, err := strconv.Atoi(match[3])
		if err == nil {
			stamp = stamp.Add(time.Duration(micros) * time.Microsecond)
		}
	}
	return stamp
}

// cmdRunOnce esegue il passo di manutenzione essenziale: quota dello storico,
// registro dell'ultimo passo e report di utilizzo. Le rotazioni dei log e la
// pulizia dei temporanei arrivano nella milestone 3.
// maintainStateFiles esegue la manutenzione limitata al piccolo stato del
// demone: rotazione di log/eventi e rimozione dei temporanei vecchi.
func (c *Context) maintainStateFiles() {
	p := c.paths()
	for _, item := range []struct {
		path  string
		limit int64
	}{
		{p.Events, parseConfigInt(c.Config["EVENTS_MAX_BYTES"], 5242880)},
		{p.ServerLog, parseConfigInt(c.Config["LOG_MAX_BYTES"], 5242880)},
	} {
		info, err := os.Stat(item.path)
		if err == nil && info.Size() > item.limit && item.limit > 0 {
			_ = os.Rename(item.path, item.path+".1")
		}
	}
	// LOG_RETENTION_DAYS was documented but never applied: the size rotation
	// above renames to ".1" and nothing ever removed that file.
	logDays := parseConfigInt(c.Config["LOG_RETENTION_DAYS"], 30)
	if logDays > 0 {
		cutoff := c.now().Add(-time.Duration(logDays) * 24 * time.Hour)
		for _, path := range []string{p.Events + ".1", p.ServerLog + ".1"} {
			if info, err := os.Stat(path); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(path)
			}
		}
	}
	hours := parseConfigInt(c.Config["STATE_TEMP_MAX_AGE_HOURS"], 24)
	if hours <= 0 {
		return
	}
	cutoff := time.Now().Add(-time.Duration(hours) * time.Hour)
	entries, err := os.ReadDir(p.Dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !temporaryStateEntry(name) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		full := filepath.Join(p.Dir, name)
		if entry.IsDir() {
			// A delta render directory may belong to a process that is still
			// alive but has not finished. Never delete it while its PID exists.
			if pid := temporaryEntryPID(name); pid > 0 && processAlive(pid) {
				continue
			}
			_ = os.RemoveAll(full)
			continue
		}
		if pid := temporaryEntryPID(name); pid > 0 && processAlive(pid) {
			continue
		}
		_ = os.Remove(full)
	}
}

// temporaryStateEntry reports whether a state-directory entry is a disposable
// intermediate left behind by a mutation or by a manifest render.
func temporaryStateEntry(name string) bool {
	return strings.Contains(name, ".rollback.") ||
		strings.HasPrefix(name, "prune-files.") || strings.HasPrefix(name, "prune-dirs.") ||
		strings.HasPrefix(name, "prune-staging.") || strings.HasPrefix(name, "fs-want.") ||
		strings.HasPrefix(name, "fs-match.") || strings.HasPrefix(name, "manifest.tsv.tmp.") ||
		strings.HasPrefix(name, "manifest.tsv.sweep.") || strings.HasPrefix(name, "transfer-journal.tsv.append.") ||
		strings.HasPrefix(name, "transfer-journal.tsv.delete.") ||
		strings.HasPrefix(name, "transfer-journal.tsv.rollback.") || strings.HasPrefix(name, "restore-manifest.") ||
		strings.HasPrefix(name, ".manifest-delta.") || strings.HasPrefix(name, metadataDBName+".")
}

// temporaryEntryPID extracts the PID from names shaped "<prefix><pid>.<suffix>"
// (for example .manifest-delta.2855.XmoN9V). Names without a PID return 0.
func temporaryEntryPID(name string) int {
	idx := strings.Index(name, ".manifest-delta.")
	if idx < 0 {
		return 0
	}
	rest := name[idx+len(".manifest-delta."):]
	dot := strings.Index(rest, ".")
	if dot <= 0 {
		return 0
	}
	pid, err := strconv.Atoi(rest[:dot])
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func parseConfigInt(raw string, fallback int64) int64 {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return fallback
	}
	value, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return fallback
	}
	return value
}

func cmdRunOnce(ctx *Context) error {
	p := ctx.paths()
	// A pass may consult the manifest three times (chunk GC, orphan audit,
	// phantom audit). Render it at most once: on a 98k-file share each render
	// costs a full SQLite scan, an 11 MB string build and a journal lock.
	var rows []string
	var rowsErr error
	rowsReady := false
	ctx.passManifest = func() ([]string, error) {
		if !rowsReady {
			rows, rowsErr = ctx.renderManifest()
			rowsReady = true
		}
		return rows, rowsErr
	}
	defer func() { ctx.passManifest = nil }()

	trash := filepath.Join(ctx.ShareRoot, ".sync-trash")
	versions := []trashVersion{}
	_ = filepath.Walk(trash, func(path string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			versions = append(versions, trashVersion{path: path, size: info.Size(), createdAt: trashVersionTime(path, info.ModTime())})
		}
		return nil
	})
	used := int64(0)
	for _, version := range versions {
		used += version.size
	}
	limitMB, _ := strconv.ParseInt(strings.Fields(value(ctx.Config, "TRASH_MAX_MB", "0"))[0], 10, 64)
	keepDays, _ := strconv.ParseInt(strings.Fields(value(ctx.Config, "TRASH_MIN_KEEP_DAYS", "7"))[0], 10, 64)
	retentionDays, _ := strconv.ParseInt(strings.Fields(value(ctx.Config, "RETENTION_DAYS", "30"))[0], 10, 64)
	if retentionDays > 0 {
		cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour)
		kept := versions[:0]
		for _, version := range versions {
			if version.createdAt.Before(cutoff) {
				_ = os.Remove(version.path)
				used -= version.size
				continue
			}
			kept = append(kept, version)
		}
		versions = kept
	}
	if limitMB > 0 {
		sort.Slice(versions, func(i, j int) bool { return versions[i].createdAt.Before(versions[j].createdAt) })
		limit := limitMB * 1024 * 1024
		now := time.Now()
		for _, version := range versions {
			if used <= limit {
				break
			}
			if now.Sub(version.createdAt) < time.Duration(keepDays)*24*time.Hour {
				continue
			}
			if err := os.Remove(version.path); err != nil {
				continue
			}
			used -= version.size
		}
	}
	ctx.maintainStateFiles()
	ctx.maintainDatabases()
	ctx.maintainChunks()
	ctx.backupState()
	// The drift audit walks the whole share and Lstats ~98k manifest rows:
	// once a day is enough, even though the daemon wakes every 12 hours.
	auditHours := parseConfigInt(ctx.Config["AUDIT_INTERVAL_HOURS"], 24)
	auditStamp := filepath.Join(p.Dir, "audit.stamp")
	if auditHours <= 0 || stampOlderThan(auditStamp, time.Duration(auditHours)*time.Hour) {
		ctx.maintainAudit()
		touchStamp(auditStamp)
	}
	ctx.maintainNotifications()
	now := strconv.FormatInt(time.Now().Unix(), 10)
	if err := os.WriteFile(p.LastRun, []byte(now+"\n"), 0o600); err != nil {
		return err
	}
	files := 0
	for _, version := range versions {
		if _, err := os.Stat(version.path); err == nil {
			files++
		}
	}
	return os.WriteFile(p.TrashUsage, []byte(strconv.FormatInt(used, 10)+" "+strconv.Itoa(files)+" "+now+"\n"), 0o600)
}
