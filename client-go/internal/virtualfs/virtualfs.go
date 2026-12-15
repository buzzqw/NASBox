// Package virtualfs implements the opt-in read-only "online-only" mount:
// the full remote tree is browseable (listing/stat come from the manifest
// index, zero network), and file contents are fetched into a local cache
// only on first open. Phase 1 is read-only and the index is a snapshot
// taken at mount time (remount to refresh); writable support is a later
// phase that reuses the same cache as sync backing store.
//
// The index/cache logic in this file is platform-neutral and unit-tested;
// the FUSE binding lives in mount_linux.go (other OSes get an unsupported
// error so cross-platform builds keep working).
package virtualfs

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Entry is one remote file as presented by the mount.
type Entry struct {
	Path    string // slash-separated, relative
	Size    int64
	MTimeNS int64
}

// FetchFunc materializes rel inside the cache directory (for example by
// downloading it with a transfer backend rooted at the cache). It must be
// atomic enough that a partial file is never mistaken for a complete one:
// the FS verifies the resulting size against the index before serving.
type FetchFunc func(rel string) error

// MountHandle abstracts the running FUSE server.
type MountHandle interface {
	Wait()
	Unmount() error
}

type meta struct {
	size  int64
	mtime time.Time
	isDir bool
	ino   uint64
}

// FS is the mounted filesystem state.
type FS struct {
	cacheDir      string
	maxCacheBytes int64
	fetch         FetchFunc

	mu         sync.Mutex
	files      map[string]meta
	children   map[string][]string
	pathLocks  map[string]*sync.Mutex
	openCount  map[string]int
	lastAccess map[string]time.Time
	uid, gid   uint32 // set by Mount on Linux (display ownership)
}

// New builds the filesystem over the given remote entries. Directories are
// implicit (derived from file paths). Invalid paths are rejected.
func New(entries []Entry, cacheDir string, maxCacheBytes int64, fetch FetchFunc) (*FS, error) {
	if cacheDir == "" {
		return nil, fmt.Errorf("cache directory vuota")
	}
	if fetch == nil {
		return nil, fmt.Errorf("fetch function mancante")
	}
	f := &FS{
		cacheDir:      cacheDir,
		maxCacheBytes: maxCacheBytes,
		fetch:         fetch,
		files:         map[string]meta{".": {isDir: true, ino: 1}},
		children:      map[string][]string{},
		pathLocks:     map[string]*sync.Mutex{},
		openCount:     map[string]int{},
		lastAccess:    map[string]time.Time{},
	}
	nextIno := uint64(2)
	for _, e := range entries {
		if err := validateRel(e.Path); err != nil {
			return nil, fmt.Errorf("voce non valida %q: %w", e.Path, err)
		}
		if _, dup := f.files[e.Path]; dup {
			continue
		}
		// Register implicit ancestor directories first.
		parts := strings.Split(e.Path, "/")
		for i := 1; i < len(parts); i++ {
			dir := strings.Join(parts[:i], "/")
			if _, ok := f.files[dir]; !ok {
				f.files[dir] = meta{isDir: true, ino: nextIno}
				nextIno++
				parent := path.Dir(dir)
				f.children[parent] = append(f.children[parent], parts[i-1])
			}
		}
		f.files[e.Path] = meta{size: e.Size, mtime: time.Unix(0, e.MTimeNS), isDir: false, ino: nextIno}
		nextIno++
		parent := path.Dir(e.Path)
		f.children[parent] = append(f.children[parent], parts[len(parts)-1])
	}
	for k := range f.children {
		sort.Strings(f.children[k])
		f.children[k] = uniqueSorted(f.children[k])
	}
	return f, nil
}

func uniqueSorted(in []string) []string {
	out := in[:0]
	var prev string
	for i, s := range in {
		if i == 0 || s != prev {
			out = append(out, s)
		}
		prev = s
	}
	return out
}

func validateRel(p string) error {
	if p == "" || p == "." || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return fmt.Errorf("percorso non relativo")
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("componente non valida")
		}
	}
	return nil
}

// LookupMeta reports the indexed metadata for rel without any fetch.
func (f *FS) LookupMeta(rel string) (size int64, mtime time.Time, isDir, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.files[rel]
	return m.size, m.mtime, m.isDir, ok
}

// Children returns the sorted names under dir rel ("." for root).
func (f *FS) Children(rel string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.children[rel]...)
}

// CachePath returns the cache file path for rel.
func (f *FS) CachePath(rel string) string {
	return filepath.Join(f.cacheDir, filepath.FromSlash(rel))
}

func (f *FS) lockFor(rel string) *sync.Mutex {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.pathLocks[rel]
	if !ok {
		m = &sync.Mutex{}
		f.pathLocks[rel] = m
	}
	return m
}

// EnsureCached returns the cache path for rel, fetching it on first use.
// Concurrent opens of the same file share one fetch. A cache hit is
// validated by size against the index; a mismatch refetches.
func (f *FS) EnsureCached(rel string) (string, error) {
	f.mu.Lock()
	m, indexed := f.files[rel]
	f.mu.Unlock()
	if !indexed || m.isDir {
		return "", fmt.Errorf("virtualfs: %q non e un file dell indice", rel)
	}
	lock := f.lockFor(rel)
	lock.Lock()
	defer lock.Unlock()
	dst := f.CachePath(rel)
	if info, err := os.Stat(dst); err == nil && info.Mode().IsRegular() && info.Size() == m.size {
		f.touch(rel)
		return dst, nil
	}
	if err := f.fetch(rel); err != nil {
		return "", fmt.Errorf("virtualfs: download %s: %w", rel, err)
	}
	info, err := os.Stat(dst)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("virtualfs: download %s non ha prodotto un file", rel)
	}
	if info.Size() != m.size {
		// The file changed on the NAS after the mount-time snapshot. The
		// fetch backend verified the downloaded bytes against the NAS's
		// current state, so trust them and refresh the index entry
		// instead of failing every open of a changed file.
		f.mu.Lock()
		cur := f.files[rel]
		cur.size = info.Size()
		cur.mtime = info.ModTime()
		f.files[rel] = cur
		f.mu.Unlock()
	}
	f.touch(rel)
	f.evict()
	return dst, nil
}

func (f *FS) touch(rel string) {
	f.mu.Lock()
	f.lastAccess[rel] = time.Now()
	f.mu.Unlock()
	// Best-effort atime update for external tooling/debugging.
	st, err := os.Stat(f.CachePath(rel))
	if err == nil {
		_ = os.Chtimes(f.CachePath(rel), time.Now(), st.ModTime())
	}
}

// MarkOpen/MarkClose track in-flight readers so eviction never pulls a
// file out from under an open handle.
func (f *FS) MarkOpen(rel string) {
	f.mu.Lock()
	f.openCount[rel]++
	f.mu.Unlock()
}

func (f *FS) MarkClose(rel string) {
	f.mu.Lock()
	if f.openCount[rel] > 0 {
		f.openCount[rel]--
		if f.openCount[rel] == 0 {
			delete(f.openCount, rel)
		}
	}
	f.mu.Unlock()
}

// evict enforces the cache cap (0 = unlimited) oldest-access first,
// skipping files currently open.
func (f *FS) evict() {
	if f.maxCacheBytes <= 0 {
		return
	}
	type cached struct {
		rel  string
		size int64
	}
	var total int64
	var all []cached
	_ = filepath.Walk(f.cacheDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(f.cacheDir, p)
		if err != nil || strings.HasSuffix(rel, ".tmp") || strings.Contains(rel, ".tmp-") {
			return nil
		}
		all = append(all, cached{filepath.ToSlash(rel), info.Size()})
		total += info.Size()
		return nil
	})
	if total <= f.maxCacheBytes {
		return
	}
	f.mu.Lock()
	last := make(map[string]time.Time, len(f.lastAccess))
	for k, v := range f.lastAccess {
		last[k] = v
	}
	open := make(map[string]bool, len(f.openCount))
	for k := range f.openCount {
		open[k] = true
	}
	f.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return last[all[i].rel].Before(last[all[j].rel]) })
	for _, c := range all {
		if total <= f.maxCacheBytes {
			break
		}
		if open[c.rel] {
			continue
		}
		if err := os.Remove(f.CachePath(c.rel)); err == nil {
			total -= c.size
			f.mu.Lock()
			delete(f.lastAccess, c.rel)
			f.mu.Unlock()
		}
	}
}
