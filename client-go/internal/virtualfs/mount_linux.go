//go:build linux

package virtualfs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	vfs "github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

type serverHandle struct{ server *fuse.Server }

func (h *serverHandle) Wait()          { h.server.Wait() }
func (h *serverHandle) Unmount() error { return h.server.Unmount() }

// Mount mounts the virtual filesystem at mountpoint and serves in the
// background (see go-fuse fs.Mount). ReadOnly comes from Options.
func (f *FS) Mount(mountpoint string) (MountHandle, error) {
	f.uid = uint32(os.Getuid())
	f.gid = uint32(os.Getgid())
	if err := os.MkdirAll(f.backingDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(mountpoint, 0o755); err != nil {
		return nil, err
	}
	root := &vnode{fs: f, rel: "."}
	// MaxBackground raises the kernel->daemon request queue far above the
	// go-fuse default (12): file managers stat/open many files at once
	// (thumbnails, scans) while fetches are in flight, and a shallow
	// queue makes their threads block in fuse_chan_send behind downloads.
	mountOpts := fuse.MountOptions{FsName: "nasbox-virtual", MaxBackground: 128}
	if f.readOnly {
		mountOpts.Options = []string{"ro"}
	}
	server, err := vfs.Mount(filepath.Clean(mountpoint), root, &vfs.Options{MountOptions: mountOpts})
	if err != nil {
		return nil, fmt.Errorf("mount %s: %w", mountpoint, err)
	}
	f.mu.Lock()
	f.notify = func(rel string, removed bool) { notifyKernel(&root.Inode, rel, removed) }
	f.mu.Unlock()
	return &serverHandle{server}, nil
}

// notifyKernel invalidates rel in the kernel's dentry/attribute cache
// (and, for a deletion, tells watchers the entry vanished). Only inodes
// the kernel already knows are touched: GetChild walks the in-memory
// tree built by earlier lookups and returns nil for anything else.
func notifyKernel(root *vfs.Inode, rel string, removed bool) {
	parts := strings.Split(rel, "/")
	parent := root
	for _, part := range parts[:len(parts)-1] {
		if parent = parent.GetChild(part); parent == nil {
			return
		}
	}
	name := parts[len(parts)-1]
	if removed {
		if child := parent.GetChild(name); child != nil {
			parent.NotifyDelete(name, child)
			return
		}
	}
	parent.NotifyEntry(name)
}

type vnode struct {
	vfs.Inode
	fs  *FS
	rel string
}

// resolve reports the effective state of rel: backing file takes
// precedence (it is the materialized, possibly edited, copy), then the
// index. Deleted tombstones hide the index entry.
func (n *vnode) resolve(rel string) (entry Entry, backing os.FileInfo, isDir bool, exists bool) {
	if info, ok := n.fs.BackingStat(rel); ok && !n.fs.IsDeleted(rel) {
		return Entry{}, info, info.IsDir(), true
	}
	if e, ok := n.fs.Meta(rel); ok {
		return e, nil, rel == "." || isIndexDir(n.fs, rel), true
	}
	// Implicit directory: exists in the index as a dir node.
	n.fs.mu.Lock()
	m, indexed := n.fs.files[rel]
	n.fs.mu.Unlock()
	if indexed && m.isDir {
		return Entry{}, nil, true, true
	}
	return Entry{}, nil, false, false
}

func isIndexDir(f *FS, rel string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.files[rel]
	return ok && m.isDir
}

// fillAttr fills fuse.Attr for rel from backing stat or index.
func (n *vnode) fillAttr(out *fuse.Attr, rel string) bool {
	_, backing, isDir, exists := n.resolve(rel)
	if !exists {
		return false
	}
	out.Ino = n.fs.InoFor(rel)
	out.Uid = n.fs.uid
	out.Gid = n.fs.gid
	out.Nlink = 1
	if backing != nil {
		out.Mode = uint32(backing.Mode().Perm())
		out.Size = uint64(backing.Size())
		out.Mtime = uint64(backing.ModTime().Unix())
		out.Mtimensec = uint32(backing.ModTime().Nanosecond())
		if backing.IsDir() {
			out.Mode |= fuse.S_IFDIR
			out.Size = 0
		} else {
			out.Mode |= fuse.S_IFREG
		}
		return true
	}
	e, _ := n.fs.Meta(rel)
	out.Mtime = uint64(e.MTimeNS / 1e9)
	out.Mtimensec = uint32(e.MTimeNS % 1e9)
	if isDir {
		out.Mode = fuse.S_IFDIR | 0o755
		out.Size = 0
	} else {
		out.Mode = fuse.S_IFREG | 0o644
		out.Size = uint64(e.Size)
	}
	return true
}

func (n *vnode) childRel(name string) string {
	if n.rel == "." {
		return name
	}
	return n.rel + "/" + name
}

func (n *vnode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*vfs.Inode, syscall.Errno) {
	rel := n.childRel(name)
	if _, _, _, exists := n.resolve(rel); !exists {
		return nil, syscall.ENOENT
	}
	if !n.fillAttr(&out.Attr, rel) {
		return nil, syscall.ENOENT
	}
	mode := out.Attr.Mode & syscall.S_IFMT
	child := &vnode{fs: n.fs, rel: rel}
	return n.NewInode(ctx, child, vfs.StableAttr{Ino: n.fs.InoFor(rel), Mode: mode}), 0
}

func (n *vnode) Getattr(ctx context.Context, fh vfs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	if !n.fillAttr(&out.Attr, n.rel) {
		return syscall.ENOENT
	}
	return 0
}

func (n *vnode) Readdir(ctx context.Context) (vfs.DirStream, syscall.Errno) {
	_, _, isDir, exists := n.resolve(n.rel)
	if !exists {
		return nil, syscall.ENOENT
	}
	if !isDir {
		return nil, syscall.ENOTDIR
	}
	names := n.fs.Children(n.rel)
	// Warm the cache in the background so the file manager's
	// type-sniffing opens that follow this listing are cache hits.
	n.fs.PrefetchDir(n.rel)
	entries := make([]fuse.DirEntry, 0, len(names))
	probe := &vnode{fs: n.fs, rel: n.rel}
	for _, name := range names {
		childRel := probe.childRel(name)
		_, backing, childIsDir, childExists := probe.resolve(childRel)
		if !childExists {
			continue
		}
		mode := uint32(fuse.S_IFREG | 0o644)
		if childIsDir {
			mode = fuse.S_IFDIR | 0o755
		} else if backing != nil {
			mode = fuse.S_IFREG | uint32(backing.Mode().Perm())
		}
		entries = append(entries, fuse.DirEntry{Name: name, Mode: mode, Ino: n.fs.InoFor(childRel)})
	}
	return vfs.NewListDirStream(entries), 0
}

func (n *vnode) Open(ctx context.Context, flags uint32) (vfs.FileHandle, uint32, syscall.Errno) {
	_, backing, isDir, exists := n.resolve(n.rel)
	if !exists {
		return nil, 0, syscall.ENOENT
	}
	if isDir {
		return nil, 0, syscall.EISDIR
	}
	acc := flags & syscall.O_ACCMODE
	if n.fs.readOnly && acc != syscall.O_RDONLY {
		return nil, 0, syscall.EROFS
	}
	if acc != syscall.O_RDONLY && n.fs.ExcludedPath(n.rel) {
		return nil, 0, syscall.EACCES
	}
	if backing == nil {
		// Virtual-only: materialize before serving (read or write).
		if _, err := n.fs.EnsureCachedBounded(n.rel, MaterializeTimeout); err != nil {
			return nil, 0, fetchErrno(err)
		}
	}
	osFlags := 0
	switch acc {
	case syscall.O_RDONLY:
		osFlags = os.O_RDONLY
	case syscall.O_WRONLY:
		osFlags = os.O_WRONLY
	default:
		osFlags = os.O_RDWR
	}
	if flags&syscall.O_TRUNC != 0 {
		osFlags |= os.O_TRUNC
	}
	f, err := os.OpenFile(n.fs.BackingPath(n.rel), osFlags, 0o644)
	if err != nil {
		return nil, 0, vfs.ToErrno(err)
	}
	// Advisory shared lock while the file is open: the engine's evictor
	// takes an exclusive non-blocking lock before removing a backing file
	// and skips files that are currently open. Filesystems without flock
	// support must not make opens fail, so errors are ignored.
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	n.fs.MarkOpen(n.rel)
	if n.fs.onAccess != nil {
		n.fs.onAccess(n.rel)
	}
	// O_APPEND is handled in Write (the backing fd is opened without it:
	// os.File.WriteAt refuses append-mode files).
	return &fileHandle{File: f, fs: n.fs, rel: n.rel, append: flags&syscall.O_APPEND != 0}, 0, 0
}

func (n *vnode) Create(ctx context.Context, name string, flags uint32, mode uint32, out *fuse.EntryOut) (*vfs.Inode, vfs.FileHandle, uint32, syscall.Errno) {
	if n.fs.readOnly {
		return nil, nil, 0, syscall.EROFS
	}
	rel := n.childRel(name)
	if n.fs.ExcludedPath(rel) {
		return nil, nil, 0, syscall.EACCES
	}
	// Deleted and created again while its download was running: the old
	// bytes must be gone before the new file is written.
	unlock, err := n.fs.lockPath(rel, MaterializeTimeout)
	if err != nil {
		return nil, nil, 0, fetchErrno(err)
	}
	defer unlock()
	n.fs.ClearDeleted(rel)
	backing := n.fs.BackingPath(rel)
	if err := os.MkdirAll(filepath.Dir(backing), 0o755); err != nil {
		return nil, nil, 0, vfs.ToErrno(err)
	}
	f, err := os.OpenFile(backing, os.O_RDWR|os.O_CREATE|os.O_TRUNC, createPerm(mode, 0o644))
	if err != nil {
		return nil, nil, 0, vfs.ToErrno(err)
	}
	// Advisory shared lock while the new file is open, like Open: the
	// engine's evictor must not remove an open handle.
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if !n.fillAttr(&out.Attr, rel) {
		// Just created in backing; fill from the fresh stat.
		if info, err := os.Lstat(backing); err == nil {
			out.Attr.Ino = n.fs.InoFor(rel)
			out.Attr.Mode = fuse.S_IFREG | 0o644
			out.Attr.Size = uint64(info.Size())
			out.Attr.Uid = n.fs.uid
			out.Attr.Gid = n.fs.gid
			out.Attr.Nlink = 1
		}
	}
	n.fs.MarkOpen(rel)
	child := &vnode{fs: n.fs, rel: rel}
	ino := n.NewInode(ctx, child, vfs.StableAttr{Ino: n.fs.InoFor(rel), Mode: fuse.S_IFREG})
	return ino, &fileHandle{File: f, fs: n.fs, rel: rel}, 0, 0
}

func (n *vnode) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*vfs.Inode, syscall.Errno) {
	if n.fs.readOnly {
		return nil, syscall.EROFS
	}
	rel := n.childRel(name)
	if n.fs.ExcludedPath(rel) {
		return nil, syscall.EACCES
	}
	if _, _, _, exists := n.resolve(rel); exists {
		if info, ok := n.fs.BackingStat(rel); ok && info.IsDir() {
			return nil, syscall.EEXIST
		}
		// Virtual dir being materialized as a real directory: fine.
		if file, _, isDir, _ := n.resolve(rel); isDir && file.Path == "" {
			// fall through to MkdirAll below
		} else if isDir {
			// indexed dir
		} else {
			return nil, syscall.EEXIST
		}
	}
	backing := n.fs.BackingPath(rel)
	if err := os.MkdirAll(filepath.Dir(backing), 0o755); err != nil {
		return nil, vfs.ToErrno(err)
	}
	if err := os.Mkdir(backing, createPerm(mode, 0o755)); err != nil && !os.IsExist(err) {
		return nil, vfs.ToErrno(err)
	}
	n.fs.ClearDeleted(rel)
	child := &vnode{fs: n.fs, rel: rel}
	if !n.fillAttr(&out.Attr, rel) {
		out.Attr.Ino = n.fs.InoFor(rel)
		out.Attr.Mode = fuse.S_IFDIR | 0o755
		out.Attr.Uid = n.fs.uid
		out.Attr.Gid = n.fs.gid
		out.Attr.Nlink = 1
	}
	return n.NewInode(ctx, child, vfs.StableAttr{Ino: n.fs.InoFor(rel), Mode: fuse.S_IFDIR}), 0
}

func (n *vnode) Unlink(ctx context.Context, name string) syscall.Errno {
	if n.fs.readOnly {
		return syscall.EROFS
	}
	rel := n.childRel(name)
	if n.fs.ExcludedPath(rel) {
		return syscall.EACCES
	}
	_, backing, isDir, exists := n.resolve(rel)
	if !exists {
		return syscall.ENOENT
	}
	if isDir {
		return syscall.EISDIR
	}
	if backing == nil && n.fs.onUnlink != nil {
		// Engine-integrated virtual mode: drop the registry row so the
		// engine reads the absence as a deletion (with its guards). No
		// need to materialize first.
		n.fs.onUnlink(rel)
		n.fs.MarkDeleted(rel)
		return 0
	}
	if backing == nil {
		// Virtual-only: materialize, then delete the backing copy. The
		// sync engine sees the tracked file vanish from the real folder
		// and propagates the deletion with its usual guards (for files
		// this client tracks; purely virtual entries stay a mount-local
		// tombstone until the next index refresh).
		if _, err := n.fs.EnsureCachedBounded(rel, MaterializeTimeout); err != nil {
			return fetchErrno(err)
		}
	}
	if n.fs.onUnlink != nil {
		n.fs.onUnlink(rel)
	}
	if err := os.Remove(n.fs.BackingPath(rel)); err != nil {
		return vfs.ToErrno(err)
	}
	if _, indexed := n.fs.Meta(rel); indexed || backing == nil {
		n.fs.MarkDeleted(rel)
	}
	return 0
}

func (n *vnode) Rmdir(ctx context.Context, name string) syscall.Errno {
	if n.fs.readOnly {
		return syscall.EROFS
	}
	rel := n.childRel(name)
	if n.fs.ExcludedPath(rel) {
		return syscall.EACCES
	}
	if len(n.fs.Children(rel)) > 0 {
		// Indexed or backing children remain.
		if entries, err := os.ReadDir(n.fs.BackingPath(rel)); err != nil || len(entries) > 0 {
			if err == nil {
				return syscall.ENOTEMPTY
			}
		}
		if len(n.fs.IndexChildren(rel)) > 0 {
			return syscall.ENOTEMPTY
		}
	}
	backing := n.fs.BackingPath(rel)
	if info, err := os.Lstat(backing); err == nil {
		if !info.IsDir() {
			return syscall.ENOTDIR
		}
		if err := os.Remove(backing); err != nil {
			return vfs.ToErrno(err)
		}
	} else if _, _, isDir, exists := n.resolve(rel); !exists || !isDir {
		return syscall.ENOENT
	}
	n.fs.MarkDeleted(rel)
	return 0
}

func (n *vnode) Rename(ctx context.Context, name string, newParent vfs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	if n.fs.readOnly {
		return syscall.EROFS
	}
	dstParent, ok := newParent.(*vnode)
	if !ok {
		return syscall.EXDEV
	}
	srcRel := n.childRel(name)
	dstRel := dstParent.childRel(newName)
	if srcRel == dstRel {
		return 0
	}
	// Renames touching excluded paths are refused outright: the engine
	// cannot see the destination, so an included->excluded rename would
	// delete the NAS source and strand the data in an unsynced tree.
	if n.fs.ExcludedPath(srcRel) || n.fs.ExcludedPath(dstRel) {
		return syscall.EACCES
	}
	_, srcBacking, srcIsDir, srcExists := n.resolve(srcRel)
	if !srcExists {
		return syscall.ENOENT
	}
	_, _, _, dstExists := n.resolve(dstRel)
	const (
		renameNoReplace = 1 // RENAME_NOREPLACE
		renameSupported = renameNoReplace
	)
	// RENAME_EXCHANGE / RENAME_WHITEOUT are not implemented: treating an
	// exchange as a plain rename would overwrite and lose the destination.
	if flags&^uint32(renameSupported) != 0 {
		return syscall.EINVAL
	}
	if flags&renameNoReplace != 0 && dstExists {
		return syscall.EEXIST
	}
	if srcIsDir {
		// Materialize the subtree so the backing rename is complete.
		if srcBacking == nil {
			if err := n.fs.MaterializeTreeBounded(srcRel, MaterializeTimeout); err != nil {
				return fetchErrno(err)
			}
			if err := os.MkdirAll(n.fs.BackingPath(srcRel), 0o755); err != nil {
				return vfs.ToErrno(err)
			}
		}
	} else if srcBacking == nil {
		if _, err := n.fs.EnsureCachedBounded(srcRel, MaterializeTimeout); err != nil {
			return fetchErrno(err)
		}
	}
	srcPath := n.fs.BackingPath(srcRel)
	dstPath := n.fs.BackingPath(dstRel)
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return vfs.ToErrno(err)
	}
	// A download of the destination may be running: it would land on top of
	// the file being saved. Once it is over the new file is never refetched.
	unlock, err := n.fs.lockPath(dstRel, MaterializeTimeout)
	if err != nil {
		return fetchErrno(err)
	}
	defer unlock()
	if err := os.Rename(srcPath, dstPath); err != nil {
		return vfs.ToErrno(err)
	}
	n.fs.MarkDeletedTree(srcRel)
	n.fs.ClearDeleted(dstRel)
	if n.fs.onRename != nil {
		n.fs.onRename(srcRel, dstRel)
	}
	return 0
}

func (n *vnode) Setattr(ctx context.Context, f vfs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if n.fs.readOnly {
		return syscall.EROFS
	}
	if n.fs.ExcludedPath(n.rel) {
		return syscall.EACCES
	}
	applyToBacking := false
	if info, ok := n.fs.BackingStat(n.rel); ok {
		_ = info
		applyToBacking = true
	} else if _, indexed := n.fs.Meta(n.rel); indexed {
		// Changing size or times of a virtual-only file materializes it
		// first so the change lands on real bytes.
		if in.Valid&(fuse.FATTR_SIZE|fuse.FATTR_MTIME|fuse.FATTR_ATIME|fuse.FATTR_MTIME_NOW|fuse.FATTR_ATIME_NOW) != 0 {
			if _, err := n.fs.EnsureCachedBounded(n.rel, MaterializeTimeout); err != nil {
				return fetchErrno(err)
			}
			applyToBacking = true
		}
	} else {
		return syscall.ENOENT
	}
	backing := n.fs.BackingPath(n.rel)
	if applyToBacking {
		if in.Valid&fuse.FATTR_SIZE != 0 {
			if err := os.Truncate(backing, int64(in.Size)); err != nil {
				return vfs.ToErrno(err)
			}
		}
		if in.Valid&fuse.FATTR_MODE != 0 {
			_ = os.Chmod(backing, os.FileMode(in.Mode&0o777))
		}
		now := time.Now()
		atime := now
		mtime := now
		info, statErr := os.Lstat(backing)
		if statErr == nil {
			atime = info.ModTime()
			mtime = info.ModTime()
		}
		timesChanged := false
		if in.Valid&fuse.FATTR_ATIME != 0 {
			atime = time.Unix(int64(in.Atime), int64(in.Atimensec))
			timesChanged = true
		}
		if in.Valid&fuse.FATTR_ATIME_NOW != 0 {
			atime = now
			timesChanged = true
		}
		if in.Valid&fuse.FATTR_MTIME != 0 {
			mtime = time.Unix(int64(in.Mtime), int64(in.Mtimensec))
			timesChanged = true
		}
		if in.Valid&fuse.FATTR_MTIME_NOW != 0 {
			mtime = now
			timesChanged = true
		}
		if timesChanged {
			_ = os.Chtimes(backing, atime, mtime)
		}
	} else if in.Valid&fuse.FATTR_MTIME != 0 {
		n.fs.mu.Lock()
		if m, ok := n.fs.files[n.rel]; ok {
			m.mtime = time.Unix(int64(in.Mtime), int64(in.Mtimensec))
			n.fs.files[n.rel] = m
		}
		n.fs.mu.Unlock()
	}
	if !n.fillAttr(&out.Attr, n.rel) {
		return syscall.ENOENT
	}
	return 0
}

type fileHandle struct {
	*os.File
	fs     *FS
	rel    string
	append bool
}

func (h *fileHandle) Read(ctx context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	n, err := h.ReadAt(dest, off)
	if err != nil && err != io.EOF {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:n]), 0
}

func (h *fileHandle) Write(ctx context.Context, data []byte, off int64) (uint32, syscall.Errno) {
	if h.append {
		if st, err := h.Stat(); err == nil {
			off = st.Size()
		}
	}
	n, err := h.WriteAt(data, off)
	if err != nil {
		return 0, vfs.ToErrno(err)
	}
	return uint32(n), 0
}

// Flush runs on every close(2) (also of dup'd descriptors); POSIX does not
// require durability there, and an fsync per close made saving many small
// files very slow on rotational disks. Durability is on explicit fsync.
func (h *fileHandle) Flush(ctx context.Context) syscall.Errno { return 0 }

func (h *fileHandle) Fsync(ctx context.Context, flags uint32) syscall.Errno {
	if err := h.Sync(); err != nil {
		return vfs.ToErrno(err)
	}
	return 0
}

// createPerm keeps the permission bits the caller asked for (the kernel has
// already applied the umask), so compiled binaries and scripts stay
// executable. A zero mode falls back to def.
func createPerm(mode uint32, def os.FileMode) os.FileMode {
	if p := os.FileMode(mode & 0o777); p != 0 {
		return p
	}
	return def
}

func (h *fileHandle) Release(ctx context.Context) syscall.Errno {
	h.fs.MarkClose(h.rel)
	_ = syscall.Flock(int(h.Fd()), syscall.LOCK_UN)
	if err := h.Close(); err != nil {
		return syscall.EIO
	}
	return 0
}

var _ = strings.TrimSpace
var _ = path.Dir
