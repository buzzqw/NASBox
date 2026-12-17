package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasbox-go/internal/classify"
	"nasbox-go/internal/config"
	"nasbox-go/internal/state"
)

// Typed backing-file errors. EvictVirtualFiles exposes failures as strings
// for the CLI/IPC, but internal callers (AutoEvictVirtualFiles) compare the
// exact sentinel messages instead of matching arbitrary substrings.
var (
	// errBackingBusy reports a backing file held open by another process (the
	// mount takes a shared flock while serving an open handle).
	errBackingBusy       = errors.New("file aperto da un programma")
	errBackingMissing    = errors.New("file locale assente")
	errBackingModified   = errors.New("modificato in locale e non sincronizzato: sincronizza prima")
	errBackingNotRegular = errors.New("non e un file regolare")
	errBackingNotTracked = errors.New("non tracciato da questo PC")
	errBackingChanged    = errors.New("file cambiato durante l'operazione")
)

const defaultVirtualAutoEvictHours = 24

// virtualAutoEvictHours reads virtual_auto_evict_hours defensively: a
// missing key falls back to 24 (older config files / tests), while an
// explicit zero or negative value disables auto-eviction.
func virtualAutoEvictHours(cfg *config.Config) int {
	if cfg == nil {
		return defaultVirtualAutoEvictHours
	}
	switch value := cfg.Get("virtual_auto_evict_hours").(type) {
	case nil:
		return defaultVirtualAutoEvictHours
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case json.Number:
		if n, err := value.Int64(); err == nil {
			return int(n)
		}
		if f, err := value.Float64(); err == nil {
			return int(f)
		}
		return defaultVirtualAutoEvictHours
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			return n
		}
		return defaultVirtualAutoEvictHours
	default:
		return defaultVirtualAutoEvictHours
	}
}

// hasParentComponent reports whether path contains a ".." path segment.
// Substrings inside a file name (for example "report..pdf") are valid names.
func hasParentComponent(path string) bool {
	path = strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// hashOpenFile hashes the whole content of an already-open file without
// closing it; the offset is reset to the beginning first.
func hashOpenFile(file *os.File) (string, int64, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", 0, err
	}
	hasher := sha256.New()
	size, err := io.Copy(hasher, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hasher.Sum(nil)), size, nil
}

// hashBackingFileStable computes size/mtime/digest of a backing file from the
// same open descriptor and rejects a file that changed while being read.
func hashBackingFileStable(path string) (digest string, size, mtimeNS int64, err error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", 0, 0, fmt.Errorf("%w: %s", errBackingMissing, path)
		}
		return "", 0, 0, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return "", 0, 0, err
	}
	if !before.Mode().IsRegular() {
		return "", 0, 0, errBackingNotRegular
	}
	digest, size, err = hashOpenFile(file)
	if err != nil {
		return "", 0, 0, err
	}
	after, err := file.Stat()
	if err != nil {
		return "", 0, 0, err
	}
	if after.Size() != before.Size() || after.ModTime().UnixNano() != before.ModTime().UnixNano() {
		return "", 0, 0, fmt.Errorf("%w: %s", errBackingChanged, path)
	}
	return digest, size, after.ModTime().UnixNano(), nil
}

// RecordMaterializedBaseline hashes the backing copy of rel and records its
// baseline (digest, size, mtime) in the state store, preserving the existing
// causal when one is already known. It does not clear virtual_only or touch
// the materialized/pin rows; registry helpers do that under virtualPassMu.
func RecordMaterializedBaseline(cfg *config.Config, store *state.Store, rel string) (state.EntryState, error) {
	if cfg == nil || store == nil {
		return state.EntryState{}, errors.New("stato locale non disponibile")
	}
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel == "" || rel == "." || hasParentComponent(rel) {
		return state.EntryState{}, fmt.Errorf("percorso non valido: %s", rel)
	}
	backing := filepath.Join(cfg.LocalRoot(), filepath.FromSlash(rel))
	digest, size, mtimeNS, err := hashBackingFileStable(backing)
	if err != nil {
		return state.EntryState{}, err
	}
	repository := cfg.LocalRepositoryID()
	entries, err := store.EntrySnapshot(repository)
	if err != nil {
		return state.EntryState{}, err
	}
	causal := entries[rel].Causal
	if causal == "" {
		if virtual, snapErr := store.VirtualOnlySnapshot(repository); snapErr == nil {
			if placeholder, ok := virtual[rel]; ok {
				causal = placeholder.Causal
			}
		}
	}
	entry := state.EntryState{Digest: digest, Size: size, MTimeNS: mtimeNS, Causal: causal}
	if err := store.RecordEntry(repository, rel, entry); err != nil {
		return state.EntryState{}, err
	}
	return entry, nil
}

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
		if hasParentComponent(rel) {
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

// ExcludedPath reports whether the sync engine would exclude path
// (user patterns, system rules, internal names). The FUSE layer uses it
// to refuse mutations under excluded trees, whose backing changes the
// engine would never propagate (see mount_linux.go guards).
func ExcludedPath(cfg *config.Config, path string) bool {
	return excluded(cfg, path)
}

// virtualPassMu serializes registry-sensitive engine work within this
// process: a sync pass holds it from applyVirtualOnly to the end of the
// pass, eviction holds it for the whole batch. Without it, an evict
// landing between a pass's registry snapshot and its scan/planning
// could make a just-evicted file read as a local deletion. Cross-process
// (CLI evict vs running GUI) the CLI refuses to run with the GUI up, and
// the mount process touches the registry only inside FUSE operations a
// user drives explicitly.
var virtualPassMu sync.Mutex

// EvictVirtualFiles makes tracked files online-only: each backing copy
// that still matches its baseline (size+mtime fast path, else digest) is
// removed and the placeholder registered; anything else (untracked,
// locally modified, unreadable) is left untouched and reported in
// failures keyed by path. The NAS copy is never touched.
//
// A path whose backing file is already missing is only a success no-op when
// it is already registered as a virtual-only placeholder; otherwise it is
// reported as errBackingMissing and never resurrected as a placeholder.
//
// Two-phase under virtualPassMu: verify + register everything first,
// then remove backing files. A crash between phases leaves backing
// files with registry rows (the next pass drops the rows as
// materialized) — never a missing file without a placeholder.
func EvictVirtualFiles(cfg *config.Config, store *state.Store, targets []string) (done []string, failures map[string]string) {
	failures = map[string]string{}
	if cfg == nil || store == nil {
		for _, rel := range targets {
			failures[rel] = "stato locale non disponibile"
		}
		return nil, failures
	}
	virtualPassMu.Lock()
	defer virtualPassMu.Unlock()
	repository := cfg.LocalRepositoryID()
	root := cfg.LocalRoot()
	entries, err := store.EntrySnapshot(repository)
	if err != nil {
		for _, rel := range targets {
			failures[rel] = err.Error()
		}
		return nil, failures
	}
	virtualOnly, err := store.VirtualOnlySnapshot(repository)
	if err != nil {
		for _, rel := range targets {
			failures[rel] = err.Error()
		}
		return nil, failures
	}
	type pending struct {
		rel      string
		baseline state.EntryState
		backing  string
		lock     *os.File
		info     os.FileInfo
	}
	closeLock := func(p *pending) {
		if p.lock != nil {
			_ = p.lock.Close()
			p.lock = nil
		}
	}
	var ready []pending
	var noOps []string
	markMissing := func(rel string) {
		if _, already := virtualOnly[rel]; already {
			noOps = append(noOps, rel)
			return
		}
		failures[rel] = errBackingMissing.Error()
	}
	for _, rel := range targets {
		baseline, ok := entries[rel]
		if !ok || baseline.Digest == "" {
			failures[rel] = errBackingNotTracked.Error()
			continue
		}
		backingFile := filepath.Join(root, filepath.FromSlash(rel))
		info, statErr := os.Lstat(backingFile)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				markMissing(rel)
			} else {
				failures[rel] = statErr.Error()
			}
			continue
		}
		if !info.Mode().IsRegular() {
			failures[rel] = errBackingNotRegular.Error()
			continue
		}
		// Skip files currently open by the mount or another process.
		lock, lockErr := lockBackingForEvict(backingFile)
		if lockErr != nil {
			if os.IsNotExist(lockErr) {
				markMissing(rel)
			} else if errors.Is(lockErr, errBackingBusy) {
				failures[rel] = errBackingBusy.Error()
			} else {
				failures[rel] = lockErr.Error()
			}
			continue
		}
		// Re-stat under the lock: the fd and the path must still describe
		// the same regular file (defends against rename-replace races).
		var verified os.FileInfo
		if lock != nil {
			fdInfo, fdErr := lock.Stat()
			if fdErr != nil {
				_ = lock.Close()
				failures[rel] = fdErr.Error()
				continue
			}
			if !fdInfo.Mode().IsRegular() {
				_ = lock.Close()
				failures[rel] = errBackingNotRegular.Error()
				continue
			}
			current, curErr := os.Lstat(backingFile)
			if curErr != nil {
				_ = lock.Close()
				if os.IsNotExist(curErr) {
					markMissing(rel)
				} else {
					failures[rel] = curErr.Error()
				}
				continue
			}
			if !current.Mode().IsRegular() {
				_ = lock.Close()
				failures[rel] = errBackingNotRegular.Error()
				continue
			}
			if !os.SameFile(current, fdInfo) {
				_ = lock.Close()
				failures[rel] = errBackingChanged.Error()
				continue
			}
			info = fdInfo
			verified = fdInfo
		} else {
			current, curErr := os.Lstat(backingFile)
			if curErr != nil {
				if os.IsNotExist(curErr) {
					markMissing(rel)
				} else {
					failures[rel] = curErr.Error()
				}
				continue
			}
			if !current.Mode().IsRegular() {
				failures[rel] = errBackingNotRegular.Error()
				continue
			}
			info = current
			verified = current
		}
		unmodified := info.Size() == baseline.Size && info.ModTime().UnixNano() == baseline.MTimeNS
		if !unmodified {
			var digest string
			var hashErr error
			if lock != nil {
				var size int64
				digest, size, hashErr = hashOpenFile(lock)
				if hashErr == nil && size != info.Size() {
					hashErr = errBackingChanged
				}
			} else {
				digest, hashErr = hashFile(backingFile)
			}
			if hashErr != nil {
				if lock != nil {
					_ = lock.Close()
				}
				failures[rel] = hashErr.Error()
				continue
			}
			unmodified = digest == baseline.Digest
		}
		if !unmodified {
			if lock != nil {
				_ = lock.Close()
			}
			failures[rel] = errBackingModified.Error()
			continue
		}
		ready = append(ready, pending{rel: rel, baseline: baseline, backing: backingFile, lock: lock, info: verified})
	}
	registered := make(map[string]bool, len(ready))
	for i := range ready {
		p := &ready[i]
		if err := store.SetVirtualOnly(repository, p.rel, p.baseline); err != nil {
			failures[p.rel] = err.Error()
			closeLock(p)
			continue
		}
		registered[p.rel] = true
	}
	var evicted []string
	for i := range ready {
		p := &ready[i]
		if !registered[p.rel] {
			closeLock(p)
			continue
		}
		if p.info != nil {
			current, statErr := os.Lstat(p.backing)
			if statErr == nil {
				if !current.Mode().IsRegular() || !os.SameFile(current, p.info) {
					failures[p.rel] = errBackingChanged.Error()
					closeLock(p)
					continue
				}
			} else if !os.IsNotExist(statErr) {
				failures[p.rel] = statErr.Error()
				closeLock(p)
				continue
			}
			// Missing now means it vanished after registration: the
			// placeholder already makes it online-only.
		}
		if err := os.Remove(p.backing); err != nil && !os.IsNotExist(err) {
			failures[p.rel] = err.Error()
		} else {
			evicted = append(evicted, p.rel)
		}
		closeLock(p)
	}
	done = append(append([]string{}, evicted...), noOps...)
	cleanup := append(append([]string{}, evicted...), noOps...)
	if len(cleanup) > 0 {
		if err := store.DeleteVirtualMaterializedPaths(repository, cleanup); err != nil {
			for _, rel := range cleanup {
				failures[rel] = err.Error()
			}
		}
	}
	return done, failures
}

// AutoEvictVirtualFiles evicts auto-materialized files whose post-sync grace
// period expired. Unmodified files, pinned files and files with unsynced
// local edits are never candidates (see state.MarkVirtualModified/MarkVirtualSynced).
// Missing backing files are skipped without creating a virtual-only row
// (evicting a deleted file must not resurrect it as a placeholder) and
// their stale materialized tracking row is dropped. Files currently open
// are skipped silently to be retried on a later pass.
func AutoEvictVirtualFiles(cfg *config.Config, store *state.Store, now time.Time) (done []string, skipped []string, failures map[string]string) {
	failures = map[string]string{}
	if cfg == nil || store == nil || !cfg.Bool("virtual_files") || cfg.Ghost() {
		return nil, nil, failures
	}
	if virtualAutoEvictHours(cfg) <= 0 {
		return nil, nil, failures
	}
	repository := cfg.LocalRepositoryID()
	root := cfg.LocalRoot()
	candidates, err := store.VirtualAutoEvictCandidates(repository, now)
	if err != nil {
		failures[""] = err.Error()
		return nil, nil, failures
	}
	eligible := make([]string, 0, len(candidates))
	var staleRows []string
	for _, rel := range candidates {
		backingFile := filepath.Join(root, filepath.FromSlash(rel))
		info, statErr := os.Lstat(backingFile)
		if statErr != nil || !info.Mode().IsRegular() {
			skipped = append(skipped, rel)
			staleRows = append(staleRows, rel)
			continue
		}
		eligible = append(eligible, rel)
	}
	if len(staleRows) > 0 {
		if err := store.DeleteVirtualMaterializedPaths(repository, staleRows); err != nil {
			for _, rel := range staleRows {
				failures[rel] = err.Error()
			}
		}
	}
	if len(eligible) == 0 {
		return nil, skipped, failures
	}
	done, evictFailures := EvictVirtualFiles(cfg, store, eligible)
	var modifiedAgain []string
	var missingRows []string
	for rel, message := range evictFailures {
		switch message {
		case errBackingBusy.Error():
			// Open handle: skip silently and retry on a later pass. The
			// row keeps its due deadline, so the next pass tries again.
			skipped = append(skipped, rel)
		case errBackingMissing.Error():
			// The file vanished between the pre-filter and the locked
			// evictor: skip silently and drop the stale tracking row.
			skipped = append(skipped, rel)
			missingRows = append(missingRows, rel)
		case errBackingModified.Error():
			// The backing diverged again after being marked synced: restart
			// the modified state so a new sync must run before eviction.
			modifiedAgain = append(modifiedAgain, rel)
			failures[rel] = message
		default:
			failures[rel] = message
		}
	}
	if len(missingRows) > 0 {
		if err := store.DeleteVirtualMaterializedPaths(repository, missingRows); err != nil {
			for _, rel := range missingRows {
				failures[rel] = err.Error()
			}
		}
	}
	if len(modifiedAgain) > 0 {
		if err := store.MarkVirtualModified(repository, modifiedAgain, now); err != nil {
			for _, rel := range modifiedAgain {
				failures[rel] = err.Error()
			}
		}
	}
	sort.Strings(skipped)
	return done, skipped, failures
}

// ExpandPinTargets resolves pin arguments to individual file paths. Root
// ("", ".") expands to every tracked live file; folders expand to their
// tracked live files; untracked paths are returned as-is so the downloader
// can still fetch a remote-only path.
func ExpandPinTargets(entries map[string]state.EntryState, args []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0)
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, arg := range args {
		rel := strings.Trim(strings.TrimSpace(arg), "/")
		if rel == "" || rel == "." {
			for p, e := range entries {
				if e.Digest != "" {
					add(p)
				}
			}
			continue
		}
		if hasParentComponent(rel) {
			continue
		}
		expanded := ExpandEvictTargets(entries, []string{rel})
		if len(expanded) > 0 {
			for _, p := range expanded {
				add(p)
			}
			continue
		}
		add(rel)
	}
	sort.Strings(out)
	return out
}

// PinVirtualFiles records the downloaded baseline, tracks and pins the
// materialized rows and clears the virtual-only placeholders for the given
// individual backing files. All registry mutations happen under
// virtualPassMu so they cannot race a sync pass holding the same lock.
func PinVirtualFiles(cfg *config.Config, store *state.Store, targets []string, now time.Time) (pinned []string, failures map[string]string) {
	failures = map[string]string{}
	if cfg == nil || store == nil {
		for _, rel := range targets {
			failures[rel] = "stato locale non disponibile"
		}
		return nil, failures
	}
	virtualPassMu.Lock()
	defer virtualPassMu.Unlock()
	repository := cfg.LocalRepositoryID()
	root := cfg.LocalRoot()
	valid := make([]string, 0, len(targets))
	for _, target := range targets {
		rel := strings.Trim(strings.TrimSpace(target), "/")
		if rel == "" || rel == "." || hasParentComponent(rel) {
			failures[target] = "percorso non valido"
			continue
		}
		backing := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(backing)
		if err != nil {
			failures[rel] = err.Error()
			continue
		}
		if !info.Mode().IsRegular() {
			failures[rel] = errBackingNotRegular.Error()
			continue
		}
		// Baseline first: the placeholder must never be cleared without a
		// matching entry row, or the next pass would read the absent
		// virtual-only row as a local deletion.
		if _, err := RecordMaterializedBaseline(cfg, store, rel); err != nil {
			failures[rel] = err.Error()
			continue
		}
		if err := store.MarkVirtualMaterialized(repository, rel, now); err != nil {
			failures[rel] = err.Error()
			continue
		}
		valid = append(valid, rel)
	}
	if len(valid) == 0 {
		return nil, failures
	}
	if err := store.PinVirtualPaths(repository, valid, now); err != nil {
		for _, rel := range valid {
			failures[rel] = err.Error()
		}
		return nil, failures
	}
	for _, rel := range valid {
		if err := store.DeleteVirtualOnly(repository, rel); err != nil {
			failures[rel] = err.Error()
			continue
		}
		pinned = append(pinned, rel)
	}
	return pinned, failures
}

// PinTargets resolves pin arguments, downloads missing backing files with
// download (already-materialized regular files are skipped), and finalizes
// baselines, pin marks and virtual-only cleanup under virtualPassMu.
// Failures are keyed by the normalized argument.
func PinTargets(cfg *config.Config, store *state.Store, args []string, download func(rel string) error, now time.Time) (done []string, failures map[string]string) {
	failures = map[string]string{}
	if cfg == nil || store == nil {
		for _, arg := range args {
			failures[normalizePinArg(arg)] = "stato locale non disponibile"
		}
		return nil, failures
	}
	if download == nil {
		download = func(string) error { return errors.New("download non disponibile") }
	}
	repository := cfg.LocalRepositoryID()
	root := cfg.LocalRoot()
	entries, err := store.EntrySnapshot(repository)
	if err != nil {
		for _, arg := range args {
			failures[normalizePinArg(arg)] = err.Error()
		}
		return nil, failures
	}
	for _, rawArg := range args {
		argKey := normalizePinArg(rawArg)
		if hasParentComponent(argKey) {
			failures[argKey] = "percorso non valido"
			continue
		}
		targets := ExpandPinTargets(entries, []string{rawArg})
		if len(targets) == 0 {
			failures[argKey] = "nessun file tracciato corrisponde agli argomenti"
			continue
		}
		ready := make([]string, 0, len(targets))
		var downloadErrs []string
		for _, target := range targets {
			backing := filepath.Join(root, filepath.FromSlash(target))
			if info, statErr := os.Lstat(backing); statErr == nil && info.Mode().IsRegular() {
				ready = append(ready, target)
				continue
			}
			if err := download(target); err != nil {
				downloadErrs = append(downloadErrs, fmt.Sprintf("%s: %v", target, err))
				continue
			}
			ready = append(ready, target)
		}
		_, pinFailures := PinVirtualFiles(cfg, store, ready, now)
		var errs []string
		errs = append(errs, downloadErrs...)
		pinKeys := make([]string, 0, len(pinFailures))
		for rel := range pinFailures {
			pinKeys = append(pinKeys, rel)
		}
		sort.Strings(pinKeys)
		for _, rel := range pinKeys {
			errs = append(errs, fmt.Sprintf("%s: %s", rel, pinFailures[rel]))
		}
		if len(errs) > 0 {
			failures[argKey] = strings.Join(errs, "; ")
			continue
		}
		done = append(done, argKey)
	}
	return done, failures
}

func normalizePinArg(arg string) string {
	rel := strings.Trim(strings.TrimSpace(arg), "/")
	if rel == "" {
		return "."
	}
	return rel
}

// detectVirtualMaterializedModifications marks tracked auto-materialized
// files whose backing copy differs from the current baseline as locally
// modified, cancelling any pending eviction deadline. Called under
// virtualPassMu at the start of a sync pass, before planning: even a pass
// blocked by guards records the edit.
func detectVirtualMaterializedModifications(cfg *config.Config, store *state.Store, entries map[string]state.EntryState) error {
	if cfg == nil || store == nil || !cfg.Bool("virtual_files") || cfg.Ghost() {
		return nil
	}
	repository := cfg.LocalRepositoryID()
	rows, err := store.VirtualMaterializedSnapshot(repository)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	root := cfg.LocalRoot()
	modified := make([]string, 0)
	var stale []string
	for rel := range rows {
		backingFile := filepath.Join(root, filepath.FromSlash(rel))
		info, statErr := os.Lstat(backingFile)
		if statErr != nil || !info.Mode().IsRegular() {
			// The backing copy is gone (deleted/renamed outside the mount):
			// the row is no longer a materialized file and must not later
			// evict an unrelated file that appears at the same path.
			stale = append(stale, rel)
			continue
		}
		entry, ok := entries[rel]
		if !ok || entry.Digest == "" {
			continue
		}
		if info.Size() == entry.Size && info.ModTime().UnixNano() == entry.MTimeNS {
			continue
		}
		// Metadata changed: confirm with the digest so a metadata-only
		// change (touch, permission copy) is not mistaken for an edit.
		digest, hashErr := hashFile(backingFile)
		if hashErr == nil && digest == entry.Digest {
			continue
		}
		modified = append(modified, rel)
	}
	if len(stale) > 0 {
		sort.Strings(stale)
		if err := store.DeleteVirtualMaterializedPaths(repository, stale); err != nil {
			return err
		}
	}
	if len(modified) == 0 {
		return nil
	}
	sort.Strings(modified)
	return store.MarkVirtualModified(repository, modified, time.Now())
}

// markVirtualMaterializedSynced starts the eviction grace timer for tracked
// rows that were locally modified and whose backing file now matches the
// newly published baseline. Called only after a successful, unblocked pass.
func markVirtualMaterializedSynced(cfg *config.Config, store *state.Store, now time.Time) error {
	if cfg == nil || store == nil || !cfg.Bool("virtual_files") || cfg.Ghost() {
		return nil
	}
	repository := cfg.LocalRepositoryID()
	rows, err := store.VirtualMaterializedSnapshot(repository)
	if err != nil {
		return err
	}
	modified := make([]string, 0)
	for rel, row := range rows {
		if row.Modified {
			modified = append(modified, rel)
		}
	}
	if len(modified) == 0 {
		return nil
	}
	entries, err := store.EntrySnapshot(repository)
	if err != nil {
		return err
	}
	root := cfg.LocalRoot()
	synced := make([]string, 0)
	for _, rel := range modified {
		entry, ok := entries[rel]
		if !ok || entry.Digest == "" {
			continue
		}
		backingFile := filepath.Join(root, filepath.FromSlash(rel))
		info, statErr := os.Lstat(backingFile)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		matches := info.Size() == entry.Size && info.ModTime().UnixNano() == entry.MTimeNS
		if !matches {
			// The uploaded baseline records the local digest; comparing it
			// handles filesystems whose mtime granularity differs.
			if digest, hashErr := hashFile(backingFile); hashErr == nil && digest == entry.Digest {
				matches = true
			}
		}
		if matches {
			synced = append(synced, rel)
		}
	}
	if len(synced) == 0 {
		return nil
	}
	sort.Strings(synced)
	return store.MarkVirtualSynced(repository, synced, now, virtualAutoEvictHours(cfg))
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
	identities map[string]state.Identity,
) (map[string]bool, error) {
	synthesized := map[string]bool{}
	if !cfg.Bool("virtual_files") {
		return synthesized, nil
	}
	repository := cfg.LocalRepositoryID()
	virtual, err := store.VirtualOnlySnapshot(repository)
	if err != nil {
		return synthesized, err
	}
	for path, placeholder := range virtual {
		// Materialized means a real regular file in the backing tree
		// RIGHT NOW, verified by stat — never the local scan map, whose
		// incremental carryover can keep a just-evicted file "present"
		// for one pass and would wrongly drop the registry row, turning
		// the following pass into a propagated deletion.
		backingFile := filepath.Join(cfg.LocalRoot(), filepath.FromSlash(path))
		if info, err := os.Lstat(backingFile); err == nil && info.Mode().IsRegular() {
			if _, inLocal := local[path]; !inLocal {
				// Fetch landed between scan and now: fingerprint the
				// real file so the planner sees the materialized copy
				// instead of synthesizing (or worse, deleting) it.
				if lf, scanErr := scanFile(backingFile, path, info, identities, nil); scanErr == nil {
					local[path] = lf
					if err := store.DeleteVirtualOnly(repository, path); err != nil {
						return synthesized, fmt.Errorf("virtual: rimozione registro %s: %w", path, err)
					}
					continue
				}
				// Unreadable right now: keep the row and synthesize below.
			} else {
				if err := store.DeleteVirtualOnly(repository, path); err != nil {
					return synthesized, fmt.Errorf("virtual: rimozione registro %s: %w", path, err)
				}
				continue
			}
		}
		remoteState, ok := manifest[path]
		if !ok || remoteState.Kind != "FILE" {
			if err := store.DeleteVirtualOnly(repository, path); err != nil {
				return synthesized, fmt.Errorf("virtual: rimozione registro %s: %w", path, err)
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
				return synthesized, fmt.Errorf("virtual: aggiornamento registro %s: %w", path, err)
			}
			if err := store.RecordEntry(repository, path, current); err != nil {
				return synthesized, fmt.Errorf("virtual: baseline %s non aggiornata: %w", path, err)
			}
			if err := store.RecordVirtualObservation(repository, path, current); err != nil {
				return synthesized, fmt.Errorf("virtual: osservazione %s non aggiornata: %w", path, err)
			}
			entries[path] = current
			placeholder = current
		}
		local[path] = localFile{
			Digest: placeholder.Digest, Size: placeholder.Size, MTimeNS: placeholder.MTimeNS,
		}
		synthesized[path] = true
	}
	if err := recoverConcurrentMaterializations(cfg, store, local, manifest, identities); err != nil {
		return synthesized, err
	}
	if err := registerNewRemotePlaceholders(cfg, store, local, entries, manifest, virtual, synthesized); err != nil {
		return synthesized, err
	}
	return synthesized, nil
}

// recoverConcurrentMaterializations protects files the mount fetched into
// the backing tree while this pass was already scanning (or right after the
// registry row was cleared): the scan snapshot does not contain them yet,
// and treating them as local deletions would delete the NAS copy only to
// re-upload the same bytes on the next pass. Any manifest file missing from
// the scan but present as a regular backing file is fingerprinted here and
// put back into the local map before planning.
func recoverConcurrentMaterializations(
	cfg *config.Config, store *state.Store,
	local map[string]localFile, manifest map[string]classify.RemoteState,
	identities map[string]state.Identity,
) error {
	repository := cfg.LocalRepositoryID()
	root := cfg.LocalRoot()
	for path, remoteState := range manifest {
		if remoteState.Kind != "FILE" || excluded(cfg, path) || Issues.Held(path) || hasParentComponent(path) {
			continue
		}
		if _, ok := local[path]; ok {
			continue
		}
		backingFile := filepath.Join(root, filepath.FromSlash(path))
		info, err := os.Lstat(backingFile)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		file, scanErr := scanFile(backingFile, path, info, identities, nil)
		if scanErr != nil {
			// Present but not readable right now: hold it instead of letting
			// the planner turn the stale snapshot into a remote deletion.
			Issues.Report(path, PhaseRead, scanErr.Error())
			continue
		}
		local[path] = file
		if err := store.DeleteVirtualOnly(repository, path); err != nil {
			return fmt.Errorf("virtual: rimozione registro materializzato %s: %w", path, err)
		}
	}
	return nil
}

// registerNewRemotePlaceholders turns remote files this PC has never seen
// into placeholders instead of downloads. Without it a fresh virtual
// install (wizard, empty backing tree) downloaded the whole NAS on its
// first pass and only evicted it 24 hours later. Only paths with no
// baseline qualify: a known path missing from the backing tree is a local
// deletion and stays with the planner. A real backing file (incremental
// scan not caught up yet) is never hidden behind a placeholder.
func registerNewRemotePlaceholders(
	cfg *config.Config,
	store *state.Store,
	local map[string]localFile,
	entries map[string]state.EntryState,
	manifest map[string]classify.RemoteState,
	registered map[string]state.EntryState,
	synthesized map[string]bool,
) error {
	if cfg.Ghost() {
		return nil
	}
	fresh := make(map[string]state.EntryState)
	for path, remoteState := range manifest {
		if remoteState.Kind != "FILE" || synthesized[path] {
			continue
		}
		if _, ok := registered[path]; ok {
			continue
		}
		if _, ok := local[path]; ok {
			continue
		}
		if _, ok := entries[path]; ok {
			continue
		}
		if hasParentComponent(path) || excluded(cfg, path) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(cfg.LocalRoot(), filepath.FromSlash(path))); !os.IsNotExist(err) {
			continue
		}
		fresh[path] = state.EntryState{
			Digest: remoteState.Digest, Size: remoteState.Size,
			MTimeNS: remoteState.MTimeNS, Causal: remoteState.Causal,
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	if err := store.RegisterVirtualPlaceholders(cfg.LocalRepositoryID(), fresh); err != nil {
		return fmt.Errorf("virtual: registrazione placeholder nuovi: %w", err)
	}
	for path, entry := range fresh {
		entries[path] = entry
		local[path] = localFile{Digest: entry.Digest, Size: entry.Size, MTimeNS: entry.MTimeNS}
		synthesized[path] = true
	}
	return nil
}
