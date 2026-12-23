// Package virtualfs implements the opt-in online-only mount: the full
// remote tree is browseable (listing/stat come from the manifest index,
// zero network), file contents are fetched into the backing directory on
// first open, and writes through the mount land in the backing directory
// so the normal sync engine (watcher on the backing tree) propagates them
// with all its guards. Phase 2 (read-write) uses the real synced folder as
// backing; phase 1 read-only mode used a separate cache directory.
//
// The index/cache logic in this file is platform-neutral and unit-tested;
// the FUSE binding lives in mount_linux.go (other OSes get an unsupported
// error so cross-platform builds keep working).
package virtualfs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Entry is one remote file as presented by the mount.
type Entry struct {
	Path    string // slash-separated, relative
	Digest  string
	Size    int64
	MTimeNS int64
	Causal  string
}

// FetchFunc materializes rel inside the backing directory (for example by
// downloading it with a transfer backend rooted there). It must not leave
// a partial file behind on failure.
type FetchFunc func(rel string) error

// MountHandle abstracts the running FUSE server.
type MountHandle interface {
	Wait()
	Unmount() error
}

// Options configures an FS.
type Options struct {
	// BackingDir is the real directory holding materialized files. In
	// read-write mode this is the synced local root itself; in separate
	// cache (read-only phase 1) mode it is the cache directory.
	BackingDir string
	// ReadOnly refuses every mutating FUSE operation (phase 1 mode).
	ReadOnly bool
	// SeparateCache enables size-based eviction. Only safe when the
	// backing tree is NOT the engine-watched synced folder (evicting a
	// synced file would look like a local deletion to the engine).
	SeparateCache bool
	// MaxCacheBytes caps the backing tree when SeparateCache is set
	// (0 = unlimited).
	MaxCacheBytes int64
	// Fetch materializes a remote file into BackingDir.
	Fetch FetchFunc
	// OnMaterialized, if set, is called after a successful fetch with the
	// (possibly refreshed) entry, so the caller can record the sync
	// baseline and the engine does not mistake the fetch for a new local
	// edit. Called without FS locks held.
	OnMaterialized func(rel string, e Entry)
	// OnUnlink, if set, is called before a file is removed through the
	// mount (engine-integrated virtual mode: drop the virtual-only
	// registry row so the engine reads the absence as a deletion).
	OnUnlink func(rel string)
	// OnRename, if set, is called after a successful rename with the old
	// and new relative paths (engine-integrated virtual mode: clear stale
	// materialized rows for the source subtree and the destination path).
	OnRename func(srcRel, dstRel string)
	// OnAccess, if set, is called after a successful Open of a backing
	// file (virtual-only just materialized, or already materialized; also
	// write opens). Used to update last-access metadata.
	OnAccess func(rel string)
	// Excluded, if set, reports paths the sync engine excludes. Mutating
	// operations under excluded paths are refused (the engine would
	// never propagate them, and renames across the boundary could strand
	// data locally while deleting the NAS source). Reads stay allowed.
	Excluded func(rel string) bool
}

func (o Options) excluded(rel string) bool {
	return o.Excluded != nil && o.Excluded(rel)
}

type meta struct {
	digest string
	size   int64
	mtime  time.Time
	causal string
	isDir  bool
	ino    uint64
}

// FS is the mounted filesystem state.
// tombstoneGrace is how long a file deleted here stays hidden although the
// index received another version of it. Usually that version is the last edit
// arriving late, and the deletion is confirmed within seconds; if it never is,
// the file must become visible again. A variable so tests can shorten it.
var tombstoneGrace = 2 * time.Minute

// tombstone is a deletion made through the mount and not yet confirmed by the
// index.
type tombstone struct {
	digest     string // indexed digest at deletion time
	at         time.Time
	superseded bool // the index now lists a different version
}

type FS struct {
	backingDir     string
	readOnly       bool
	excluded       func(rel string) bool
	separateCache  bool
	maxCacheBytes  int64
	fetch          FetchFunc
	onMaterialized func(rel string, e Entry)
	onUnlink       func(rel string)
	onRename       func(srcRel, dstRel string)
	onAccess       func(rel string)
	// notify tells the kernel that an entry changed behind its back (set
	// by Mount; nil when not mounted). removed=true for deletions.
	notify func(rel string, removed bool)

	mu         sync.Mutex
	files      map[string]meta
	children   map[string][]string
	inoByPath  map[string]uint64
	nextIno    uint64
	pathLocks  map[string]*sync.Mutex
	openCount  map[string]int
	lastAccess map[string]time.Time
	// deleted remembers paths unlinked through the mount whose remote
	// copy may still exist in the (stale) index snapshot. Refresh drops an
	// entry when the index no longer lists the path.
	deleted map[string]tombstone

	uid, gid uint32 // set by Mount on Linux (display ownership)
}

// New builds the filesystem over the given remote entries. Directories are
// implicit (derived from file paths). Invalid paths are rejected.
func New(entries []Entry, opts Options) (*FS, error) {
	if opts.BackingDir == "" {
		return nil, fmt.Errorf("backing directory vuota")
	}
	if opts.Fetch == nil {
		return nil, fmt.Errorf("fetch function mancante")
	}
	f := &FS{
		backingDir:     opts.BackingDir,
		readOnly:       opts.ReadOnly,
		excluded:       opts.Excluded,
		separateCache:  opts.SeparateCache,
		maxCacheBytes:  opts.MaxCacheBytes,
		fetch:          opts.Fetch,
		onMaterialized: opts.OnMaterialized,
		onUnlink:       opts.OnUnlink,
		onRename:       opts.OnRename,
		onAccess:       opts.OnAccess,
		files:          map[string]meta{},
		children:       map[string][]string{},
		inoByPath:      map[string]uint64{".": 1},
		nextIno:        2,
		pathLocks:      map[string]*sync.Mutex{},
		openCount:      map[string]int{},
		lastAccess:     map[string]time.Time{},
		deleted:        map[string]tombstone{},
	}
	if err := f.loadIndex(entries); err != nil {
		return nil, err
	}
	return f, nil
}

// loadIndex (re)builds files/children from entries, preserving inode
// numbers already allocated for paths that remain. Clean cached copies
// whose remote digest changed are invalidated (removed) so the next
// open refetches instead of serving stale bytes of the same size;
// locally-modified copies (digest differs from the OLD index digest too)
// are always kept.
func (f *FS) loadIndex(entries []Entry) error {
	return f.replaceIndex(entries, true)
}

// Rebase replaces the index without invalidating local copies. It is used for
// the first NAS snapshot after a mount from the saved index, which may be much
// newer: updating the files already on this PC is up to the sync engine, just
// like when the mount starts online.
func (f *FS) Rebase(entries []Entry) error {
	return f.replaceIndex(entries, false)
}

func (f *FS) replaceIndex(entries []Entry, invalidate bool) error {
	f.mu.Lock()
	oldFiles := make(map[string]meta, len(f.files))
	for k, v := range f.files {
		oldFiles[k] = v
	}
	f.mu.Unlock()
	files := map[string]meta{".": {isDir: true, ino: 1}}
	children := map[string][]string{}
	// seen makes addChild O(1): a linear scan per insert was quadratic for
	// directories with tens of thousands of entries.
	seen := map[string]struct{}{}
	addChild := func(parent, name string) {
		key := parent + "\x00" + name
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		children[parent] = append(children[parent], name)
	}
	for _, e := range entries {
		if err := validateRel(e.Path); err != nil {
			return fmt.Errorf("voce non valida %q: %w", e.Path, err)
		}
		if _, dup := files[e.Path]; dup {
			continue
		}
		parts := strings.Split(e.Path, "/")
		for i := 1; i < len(parts); i++ {
			dir := strings.Join(parts[:i], "/")
			if _, ok := files[dir]; !ok {
				files[dir] = meta{isDir: true, ino: f.allocInoLocked(dir)}
				addChild(path.Dir(dir), parts[i-1])
			}
		}
		files[e.Path] = meta{
			digest: e.Digest, size: e.Size, mtime: time.Unix(0, e.MTimeNS),
			causal: e.Causal, ino: f.allocInoLocked(e.Path),
		}
		addChild(path.Dir(e.Path), parts[len(parts)-1])
	}
	for k := range children {
		sort.Strings(children[k])
	}
	// Invalidate clean cached copies whose remote digest changed.
	for rel, newMeta := range files {
		oldMeta, existed := oldFiles[rel]
		if !invalidate || !existed || oldMeta.isDir || newMeta.isDir || oldMeta.digest == newMeta.digest {
			continue
		}
		f.mu.Lock()
		open := f.openCount[rel] > 0
		f.mu.Unlock()
		if open {
			continue
		}
		backingPath := f.BackingPath(rel)
		if digest, _, _, err := hashBackingFile(backingPath); err == nil && digest == oldMeta.digest {
			_ = os.Remove(backingPath)
		}
	}
	f.mu.Lock()
	f.files = files
	f.children = children
	// Prune inode allocations for paths no longer indexed so the
	// registry stays bounded by the live tree, not by history.
	for p := range f.inoByPath {
		if p != "." {
			if _, ok := files[p]; !ok {
				delete(f.inoByPath, p)
			}
		}
	}
	// The deletion is confirmed when the path leaves the index. A different
	// version is not a re-creation yet: see tombstoneGrace.
	for rel, t := range f.deleted {
		if m, ok := files[rel]; !ok {
			delete(f.deleted, rel)
		} else if m.digest != t.digest {
			t.superseded = true
			f.deleted[rel] = t
		}
	}
	notify := f.notify
	f.mu.Unlock()
	if notify != nil {
		go notifyIndexChanges(notify, oldFiles, files)
	}
	return nil
}

// maxKernelNotifications bounds the invalidations sent after one index
// refresh: a huge delta is not worth thousands of /dev/fuse writes, and
// entries the kernel never looked up need no notification anyway.
const maxKernelNotifications = 5000

// notifyIndexChanges reports to the kernel every path whose presence or
// metadata differs between two index snapshots, so cached dentries and
// attributes (and, for deletions, file-manager watches) follow the NAS
// instead of waiting for the next lookup.
func notifyIndexChanges(notify func(rel string, removed bool), oldFiles, newFiles map[string]meta) {
	sent := 0
	for rel, om := range oldFiles {
		if rel == "." {
			continue
		}
		if _, ok := newFiles[rel]; !ok {
			if sent++; sent > maxKernelNotifications {
				return
			}
			notify(rel, true)
		}
		_ = om
	}
	for rel, nm := range newFiles {
		if rel == "." {
			continue
		}
		om, existed := oldFiles[rel]
		if existed && om.isDir == nm.isDir && om.digest == nm.digest && om.size == nm.size && om.mtime.Equal(nm.mtime) {
			continue
		}
		if sent++; sent > maxKernelNotifications {
			return
		}
		notify(rel, false)
	}
}

// Refresh replaces the index snapshot (called when the NAS revision moves).
func (f *FS) Refresh(entries []Entry) error {
	return f.loadIndex(entries)
}

func (f *FS) allocInoLocked(p string) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ino, ok := f.inoByPath[p]; ok {
		return ino
	}
	ino := f.nextIno
	f.nextIno++
	f.inoByPath[p] = ino
	return ino
}

// InoFor returns the stable inode number for rel, allocating if needed.
func (f *FS) InoFor(rel string) uint64 {
	return f.allocInoLocked(rel)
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

// Meta is the indexed metadata for rel (no fetch).
func (f *FS) Meta(rel string) (Entry, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.isDeletedLocked(rel) {
		return Entry{}, false
	}
	m, ok := f.files[rel]
	if !ok {
		return Entry{}, false
	}
	return Entry{Path: rel, Digest: m.digest, Size: m.size, MTimeNS: m.mtime.UnixNano(), Causal: m.causal}, true
}

func (f *FS) isDeletedLocked(rel string) bool {
	t, ok := f.deleted[rel]
	if !ok || t.superseded && time.Since(t.at) > tombstoneGrace {
		return false
	}
	// Bytes on this PC win: the engine restored the file (or it was created
	// again) after the deletion.
	_, err := os.Lstat(f.BackingPath(rel))
	return err != nil
}

// ExcludedPath reports whether mutating rel is refused because the sync
// engine excludes it.
func (f *FS) ExcludedPath(rel string) bool {
	return f.excluded != nil && f.excluded(rel)
}

// IsDeleted reports a mount-local deletion tombstone.
func (f *FS) IsDeleted(rel string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.isDeletedLocked(rel)
}

// MarkDeleted records a mount-local deletion of rel (indexed digest kept
// for refresh reconciliation).
func (f *FS) MarkDeleted(rel string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted[rel] = tombstone{digest: f.files[rel].digest, at: time.Now()}
}

// ClearDeleted removes a mount-local deletion tombstone (e.g. the
// destination of a rename, or a recreated file).
func (f *FS) ClearDeleted(rel string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.deleted, rel)
}

// MarkDeletedTree marks rel and every indexed descendant deleted (used
// after renaming a subtree: the index still lists the old paths until the
// next refresh, but they must not reappear).
func (f *FS) MarkDeletedTree(rel string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	f.deleted[rel] = tombstone{digest: f.files[rel].digest, at: now}
	prefix := rel + "/"
	for p, m := range f.files {
		if strings.HasPrefix(p, prefix) {
			f.deleted[p] = tombstone{digest: m.digest, at: now}
		}
	}
}

// MaterializeTree fetches every indexed file under dir rel (used before
// renaming a virtual-only directory so the backing rename is complete).
func (f *FS) MaterializeTree(rel string) error {
	f.mu.Lock()
	var targets []string
	prefix := rel + "/"
	for p, m := range f.files {
		if !m.isDir && strings.HasPrefix(p, prefix) && !f.isDeletedLocked(p) {
			targets = append(targets, p)
		}
	}
	f.mu.Unlock()
	sort.Strings(targets)
	for _, t := range targets {
		if _, err := f.EnsureCached(t); err != nil {
			return err
		}
	}
	return nil
}

// IndexChildren returns the indexed child names of dir rel.
func (f *FS) IndexChildren(rel string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, name := range f.children[rel] {
		child := name
		if rel != "." {
			child = rel + "/" + name
		}
		if !f.isDeletedLocked(child) {
			out = append(out, name)
		}
	}
	return out
}

// Children returns the union of indexed children and backing-directory
// entries (newly created files that the index does not know yet), sorted.
func (f *FS) Children(rel string) []string {
	set := map[string]bool{}
	for _, name := range f.IndexChildren(rel) {
		set[name] = true
	}
	backing := f.BackingPath(rel)
	if entries, err := os.ReadDir(backing); err == nil {
		for _, e := range entries {
			// Transfer temporaries in flight (resume/chunk assembly)
			// must never surface as user-visible entries.
			if strings.HasPrefix(e.Name(), ".nasbox-") && e.Name() != ".nasbox-virtual-mount" || strings.Contains(e.Name(), ".tmp-") {
				continue
			}
			child := e.Name()
			if rel != "." {
				child = rel + "/" + e.Name()
			}
			f.mu.Lock()
			deleted := f.isDeletedLocked(child)
			f.mu.Unlock()
			if !deleted {
				set[e.Name()] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// BackingPath returns the materialized file path for rel.
func (f *FS) BackingPath(rel string) string {
	return filepath.Join(f.backingDir, filepath.FromSlash(rel))
}

// CachePath is kept as a synonym for BackingPath (phase 1 naming).
func (f *FS) CachePath(rel string) string { return f.BackingPath(rel) }

// BackingStat returns os.FileInfo for rel in the backing tree, if present.
func (f *FS) BackingStat(rel string) (os.FileInfo, bool) {
	info, err := os.Lstat(f.BackingPath(rel))
	if err != nil {
		return nil, false
	}
	return info, true
}

// Materialized reports whether rel exists in the backing tree as a
// regular file.
func (f *FS) Materialized(rel string) bool {
	info, ok := f.BackingStat(rel)
	return ok && info.Mode().IsRegular()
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

// localCopyUsable tells whether the file already on disk must be served as is.
// Only the read-only mount owns a private cache, where a different size means
// a stale copy. In the read-write mount the backing is the synced folder: a
// size that differs from the index is an edit not uploaded yet, and fetching
// the NAS copy would destroy it. Updating those files is up to the engine.
func (f *FS) localCopyUsable(info os.FileInfo, m meta) bool {
	return !f.separateCache || info.Size() == m.size
}

// lockPath waits for a running fetch of rel, at most timeout.
func (f *FS) lockPath(rel string, timeout time.Duration) (func(), error) {
	lock := f.lockFor(rel)
	for deadline := time.Now().Add(timeout); !lock.TryLock(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			return nil, ErrFetchTimeout
		}
	}
	return lock.Unlock, nil
}

func hashBackingFile(p string) (string, int64, time.Time, error) {
	file, err := os.Open(p)
	if err != nil {
		return "", 0, time.Time{}, err
	}
	defer file.Close()
	h := sha256.New()
	size, err := io.Copy(h, file)
	if err != nil {
		return "", 0, time.Time{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return "", 0, time.Time{}, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, info.ModTime(), nil
}

// EnsureCached returns the backing path for rel, fetching it on first use.
// Concurrent opens of the same file share one fetch. A cache hit is
// validated by size against the index; a mismatch refetches. After a
// fetch the downloaded bytes are hashed and the index entry refreshed, so
// a file changed on the NAS since the snapshot is served correctly
// instead of failing with EIO.
func (f *FS) EnsureCached(rel string) (string, error) {
	f.mu.Lock()
	m, indexed := f.files[rel]
	deleted := f.isDeletedLocked(rel)
	f.mu.Unlock()
	if deleted || !indexed || m.isDir {
		return "", fmt.Errorf("virtualfs: %q non e un file dell indice", rel)
	}
	lock := f.lockFor(rel)
	lock.Lock()
	defer lock.Unlock()
	// Again under the lock: the wait may have been long. A
	// tombstone that no longer hides the file is dropped, so that one found
	// after the fetch is a new deletion.
	f.mu.Lock()
	deleted = f.isDeletedLocked(rel)
	if !deleted {
		delete(f.deleted, rel)
	}
	f.mu.Unlock()
	if deleted {
		return "", fmt.Errorf("virtualfs: %q non e un file dell indice", rel)
	}
	dst := f.BackingPath(rel)
	if info, err := os.Stat(dst); err == nil && info.Mode().IsRegular() && f.localCopyUsable(info, m) {
		f.touch(rel)
		return dst, nil
	}
	if err := f.fetch(rel); err != nil {
		return "", fmt.Errorf("virtualfs: download %s: %w", rel, err)
	}
	// Deleted while it was downloading: the bytes must not bring it back.
	f.mu.Lock()
	_, gone := f.deleted[rel]
	f.mu.Unlock()
	if gone {
		_ = os.Remove(dst)
		return "", fmt.Errorf("virtualfs: %q eliminato durante il download", rel)
	}
	info, err := os.Stat(dst)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("virtualfs: download %s non ha prodotto un file", rel)
	}
	digest, size, mtime, hashErr := hashBackingFile(dst)
	f.mu.Lock()
	cur := f.files[rel]
	if hashErr == nil {
		cur.digest = digest
		cur.size = size
		cur.mtime = mtime
	} else {
		cur.size = info.Size()
		cur.mtime = info.ModTime()
	}
	f.files[rel] = cur
	f.mu.Unlock()
	f.touch(rel)
	if f.onMaterialized != nil {
		f.onMaterialized(rel, Entry{Path: rel, Digest: cur.digest, Size: cur.size, MTimeNS: cur.mtime.UnixNano(), Causal: cur.causal})
	}
	if f.separateCache {
		f.evict()
	}
	return dst, nil
}

// MaterializeTimeout bounds how long a single FUSE operation may wait
// for a fetch from the NAS. File managers open files merely to sniff
// their type; an unbounded wait there freezes the whole window behind
// a slow or stuck download (the kernel reports the thread as blocked
// in fuse_chan_send indefinitely). On timeout the caller fails with
// ErrFetchTimeout and the app sees an error instead of hanging, while
// the fetch keeps running in the background and lands in the cache —
// the next open succeeds immediately.
var MaterializeTimeout = 30 * time.Second

// ErrFetchTimeout reports a materialization that exceeded MaterializeTimeout.
var ErrFetchTimeout = fmt.Errorf("virtualfs: fetch oltre il timeout")

// ErrOffline is returned by a FetchFunc that already knows the NAS cannot be
// reached: the open fails at once instead of waiting for network timeouts.
var ErrOffline = errors.New("virtualfs: NAS non raggiungibile")

// fetchErrno is what applications see when a file cannot be materialized.
func fetchErrno(err error) syscall.Errno {
	if errors.Is(err, ErrOffline) {
		return syscall.ENETUNREACH
	}
	return syscall.EIO
}

// EnsureCachedBounded is EnsureCached with a wait deadline (see
// MaterializeTimeout).
func (f *FS) EnsureCachedBounded(rel string, timeout time.Duration) (string, error) {
	type outcome struct {
		path string
		err  error
	}
	ch := make(chan outcome, 1)
	go func() {
		p, err := f.EnsureCached(rel)
		ch <- outcome{p, err}
	}()
	select {
	case o := <-ch:
		return o.path, o.err
	case <-time.After(timeout):
		return "", ErrFetchTimeout
	}
}

// MaterializeTreeBounded is MaterializeTree with a wait deadline.
func (f *FS) MaterializeTreeBounded(rel string, timeout time.Duration) error {
	ch := make(chan error, 1)
	go func() { ch <- f.MaterializeTree(rel) }()
	select {
	case err := <-ch:
		return err
	case <-time.After(timeout):
		return ErrFetchTimeout
	}
}

// prefetchSem bounds concurrent background fetches started by
// directory listings: warm the cache eagerly, but stay gentle with
// the NAS (a small always-on box) and with local disk.
var prefetchSem = make(chan struct{}, 3)

// PrefetchDir warms the cache for the online-only files directly
// inside rel. Entering a folder feels slow not because the listing
// is slow (the index is local and instant) but because file managers
// open every entry to sniff its type — and each first open downloads
// the file from the NAS. Fetching the folder's files in the
// background, with bounded concurrency, turns those opens into cache
// hits. Best-effort: failures are ignored here (the bounded open
// path reports them), duplicates are absorbed by the per-file lock
// and the cache-hit fast path in EnsureCached.
const (
	maxPrefetchFiles     = 8
	maxPrefetchFileBytes = 1 << 20 // 1 MiB per file
	maxPrefetchTotal     = 4 << 20 // 4 MiB per folder listing
)

func (f *FS) PrefetchDir(rel string) {
	launched := 0
	var total int64
	for _, name := range f.Children(rel) {
		if launched >= maxPrefetchFiles || total >= maxPrefetchTotal {
			break
		}
		child := name
		if rel != "." {
			child = rel + "/" + name
		}
		f.mu.Lock()
		m, indexed := f.files[child]
		deleted := f.isDeletedLocked(child)
		f.mu.Unlock()
		if !indexed || deleted || m.isDir {
			continue
		}
		// Listing a folder must stay cheap: warming a few small files makes
		// the file manager's type-sniffing opens fast, while prefetching
		// large media or an entire music folder would start massive
		// background downloads just because the folder was opened.
		if m.size > maxPrefetchFileBytes || total+m.size > maxPrefetchTotal {
			continue
		}
		if info, err := os.Stat(f.BackingPath(child)); err == nil && info.Mode().IsRegular() && f.localCopyUsable(info, m) {
			continue // already on this PC
		}
		launched++
		total += m.size
		go func(rel string) {
			prefetchSem <- struct{}{}
			defer func() { <-prefetchSem }()
			_, _ = f.EnsureCached(rel)
		}(child)
	}
}

func (f *FS) touch(rel string) {
	f.mu.Lock()
	f.lastAccess[rel] = time.Now()
	f.mu.Unlock()
	// Never touch the backing file's timestamps here: utimensat changes its
	// ctime and emits an IN_ATTRIB event in the watched synced folder, so
	// every read/open of a materialized virtual file woke the sync engine
	// for a spurious pass. Eviction uses lastAccess above, while the
	// persisted last-access timestamp is updated by the OnAccess hook.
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

// evict enforces the cache cap (separate-cache mode only) oldest-access
// first, skipping files currently open.
func (f *FS) evict() {
	if !f.separateCache || f.maxCacheBytes <= 0 {
		return
	}
	type cached struct {
		rel  string
		size int64
	}
	var total int64
	var all []cached
	_ = filepath.Walk(f.backingDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(f.backingDir, p)
		if err != nil || strings.Contains(rel, ".tmp-") {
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
		if err := os.Remove(f.BackingPath(c.rel)); err == nil {
			total -= c.size
			f.mu.Lock()
			delete(f.lastAccess, c.rel)
			f.mu.Unlock()
		}
	}
}
