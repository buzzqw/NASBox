//go:build linux

package virtualfs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	vfs "github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

type serverHandle struct{ server *fuse.Server }

func (h *serverHandle) Wait()          { h.server.Wait() }
func (h *serverHandle) Unmount() error { return h.server.Unmount() }

// Mount mounts the read-only virtual filesystem at mountpoint and serves
// in the background (see go-fuse fs.Mount).
func (f *FS) Mount(mountpoint string) (MountHandle, error) {
	f.uid = uint32(os.Getuid())
	f.gid = uint32(os.Getgid())
	if err := os.MkdirAll(f.cacheDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(mountpoint, 0o755); err != nil {
		return nil, err
	}
	root := &vnode{fs: f, rel: ".", isDir: true}
	server, err := vfs.Mount(filepath.Clean(mountpoint), root, &vfs.Options{
		MountOptions: fuse.MountOptions{
			FsName:  "nasbox-virtual",
			Options: []string{"ro"},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("mount %s: %w", mountpoint, err)
	}
	return &serverHandle{server}, nil
}

type vnode struct {
	vfs.Inode
	fs    *FS
	rel   string
	isDir bool
}

func (n *vnode) OnAdd(ctx context.Context) {
	if !n.isDir {
		return
	}
	n.fs.mu.Lock()
	names := append([]string(nil), n.fs.children[n.rel]...)
	files := n.fs.files
	n.fs.mu.Unlock()
	for _, name := range names {
		childRel := name
		if n.rel != "." {
			childRel = n.rel + "/" + name
		}
		m := files[childRel]
		child := &vnode{fs: n.fs, rel: childRel, isDir: m.isDir}
		// StableAttr.Mode decides the inode type for persistent inodes:
		// without S_IFDIR the kernel treats directories as regular files.
		mode := uint32(fuse.S_IFREG)
		if m.isDir {
			mode = fuse.S_IFDIR
		}
		ino := n.NewPersistentInode(ctx, child, vfs.StableAttr{Ino: m.ino, Mode: mode})
		n.AddChild(name, ino, m.isDir)
	}
}

func (n *vnode) Getattr(ctx context.Context, fh vfs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	n.fs.mu.Lock()
	m, ok := n.fs.files[n.rel]
	n.fs.mu.Unlock()
	if !ok {
		return syscall.ENOENT
	}
	out.Ino = m.ino
	out.Uid = n.fs.uid
	out.Gid = n.fs.gid
	out.Nlink = 1
	out.Mtime = uint64(m.mtime.Unix())
	out.Mtimensec = uint32(m.mtime.Nanosecond())
	if n.isDir {
		out.Mode = fuse.S_IFDIR | 0o755
		out.Size = 0
	} else {
		out.Mode = fuse.S_IFREG | 0o444
		out.Size = uint64(m.size)
	}
	return 0
}

func (n *vnode) Readdir(ctx context.Context) (vfs.DirStream, syscall.Errno) {
	if !n.isDir {
		return nil, syscall.ENOTDIR
	}
	n.fs.mu.Lock()
	names := append([]string(nil), n.fs.children[n.rel]...)
	files := n.fs.files
	n.fs.mu.Unlock()
	entries := make([]fuse.DirEntry, 0, len(names))
	for _, name := range names {
		rel := name
		if n.rel != "." {
			rel = n.rel + "/" + name
		}
		m := files[rel]
		mode := uint32(fuse.S_IFREG | 0o444)
		if m.isDir {
			mode = fuse.S_IFDIR | 0o755
		}
		entries = append(entries, fuse.DirEntry{Name: name, Mode: mode, Ino: m.ino})
	}
	return vfs.NewListDirStream(entries), 0
}

func (n *vnode) Open(ctx context.Context, flags uint32) (vfs.FileHandle, uint32, syscall.Errno) {
	if n.isDir {
		return nil, 0, syscall.EISDIR
	}
	path, err := n.fs.EnsureCached(n.rel)
	if err != nil {
		return nil, 0, syscall.EIO
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, syscall.EIO
	}
	n.fs.MarkOpen(n.rel)
	return &fileHandle{File: f, fs: n.fs, rel: n.rel}, 0, 0
}

type fileHandle struct {
	*os.File
	fs  *FS
	rel string
}

func (h *fileHandle) Read(ctx context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	n, err := h.ReadAt(dest, off)
	if err != nil && err != io.EOF {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:n]), 0
}

func (h *fileHandle) Release(ctx context.Context) syscall.Errno {
	h.fs.MarkClose(h.rel)
	if err := h.Close(); err != nil {
		return syscall.EIO
	}
	return 0
}
