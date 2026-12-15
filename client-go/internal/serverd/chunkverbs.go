package serverd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func cmdChunkStats(ctx *Context) error {
	store, err := ctx.chunkStore()
	if err != nil {
		return err
	}
	objects, bytes, err := store.Stats()
	if err != nil {
		return err
	}
	snapshots, err := store.ListSnapshots()
	if err != nil {
		return err
	}
	fmt.Println("CHUNK_STORE_V1")
	fmt.Printf("OBJECTS=%d\n", objects)
	fmt.Printf("BYTES=%d\n", bytes)
	fmt.Printf("SNAPSHOTS=%d\n", len(snapshots))
	fmt.Printf("CHUNK_SIZE=%d\n", ctx.ChunkSize())
	return nil
}

func cmdChunkSnapshotCreate(ctx *Context, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("uso: --chunk-snapshot-create <device> <path> [path...]")
	}
	store, err := ctx.chunkStore()
	if err != nil {
		return err
	}
	snap, err := store.CreateSnapshot(ctx.ShareRoot, args[1:], args[0])
	if err != nil {
		return err
	}
	chunks := 0
	for _, file := range snap.Files {
		chunks += len(file.Chunks)
	}
	fmt.Println("SNAPSHOT_V1")
	fmt.Println("ID=" + snap.ID)
	fmt.Printf("FILES=%d\nCHUNKS=%d\n", len(snap.Files), chunks)
	return nil
}

func cmdChunkSnapshotList(ctx *Context) error {
	store, err := ctx.chunkStore()
	if err != nil {
		return err
	}
	ids, err := store.ListSnapshots()
	if err != nil {
		return err
	}
	fmt.Println("SNAPSHOT_LIST_V1")
	for _, id := range ids {
		fmt.Println(id)
	}
	return nil
}

// validateRestoreDest constrains --chunk-restore's destination: it must be
// an absolute path whose existing ancestors contain no symlink (a planted
// symlink must not redirect the assembled file outside the chosen
// directory), and it must not be an existing directory.
func validateRestoreDest(dest string) error {
	if !filepath.IsAbs(dest) {
		return fmt.Errorf("destinazione restore deve essere un percorso assoluto: %q", dest)
	}
	clean := filepath.Clean(dest)
	parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	current := "/"
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return nil // remaining components will be created by the caller
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("destinazione restore sotto symlink: %q", current)
		}
		if i == len(parts)-1 && info.IsDir() {
			return fmt.Errorf("destinazione restore e' una cartella: %q", dest)
		}
	}
	return nil
}

func cmdChunkRestore(ctx *Context, args []string) error {
	if len(args) != 3 {
		return fmt.Errorf("uso: --chunk-restore <snapshot-id> <path> <destinazione>")
	}
	store, err := ctx.chunkStore()
	if err != nil {
		return err
	}
	snap, err := store.LoadSnapshot(strings.TrimSpace(args[0]))
	if err != nil {
		return err
	}
	if err := validateRestoreDest(args[2]); err != nil {
		return err
	}
	if err := store.RestoreFile(snap, args[1], args[2]); err != nil {
		return err
	}
	fmt.Println("CHUNK_RESTORE_V1")
	fmt.Println("OK")
	return nil
}
