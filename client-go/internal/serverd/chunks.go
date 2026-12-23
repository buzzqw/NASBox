package serverd

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ChunkStore is a content-addressed object store. Objects are immutable and
// written atomically, so an interrupted snapshot never leaves a half object
// behind. This is the storage primitive that will replace full-file copies in
// .sync-trash once the client transfer layer follows.
type ChunkStore struct {
	root string
}

func NewChunkStore(root string) (*ChunkStore, error) {
	for _, dir := range []string{
		filepath.Join(root, "objects"),
		filepath.Join(root, "snapshots"),
		filepath.Join(root, "files"),
		filepath.Join(root, "tmp"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	return &ChunkStore{root: root}, nil
}

func (s *ChunkStore) objectPath(digest string) string {
	return filepath.Join(s.root, "objects", digest[:2], digest[2:])
}

// Has reports whether a chunk is already stored.
func (s *ChunkStore) Has(digest string) bool {
	if !digest64.MatchString(digest) {
		return false
	}
	info, err := os.Stat(s.objectPath(digest))
	return err == nil && info.Mode().IsRegular()
}

// Put stores bytes under their SHA-256. An existing object is left untouched.
func (s *ChunkStore) Put(data []byte) (string, error) {
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	if _, err := s.PutWithDigest(digest, data); err != nil {
		return "", err
	}
	return digest, nil
}

// PutWithDigest stores bytes whose SHA-256 was already verified by the caller.
// It also reports whether the object was new, so the transfer verbs can count
// stored chunks without a second Has() stat and a second hash inside Put.
func (s *ChunkStore) PutWithDigest(digest string, data []byte) (bool, error) {
	if !digest64.MatchString(digest) {
		return false, fmt.Errorf("digest non valido")
	}
	if s.Has(digest) {
		return false, nil
	}
	tmp, err := os.CreateTemp(filepath.Join(s.root, "tmp"), "chunk-*")
	if err != nil {
		return false, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	path := s.objectPath(digest)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	if err := os.Rename(name, path); err != nil && !errors.Is(err, os.ErrExist) {
		return false, err
	}
	return true, nil
}

// Open returns a reader and the stored size for a chunk.
func (s *ChunkStore) Open(digest string) (*os.File, int64, error) {
	// Digests reaching Open can come from on-disk snapshot/meta JSON: a
	// corrupt or tampered entry must be an error, not a slice panic in
	// objectPath (digest[:2]).
	if !digest64.MatchString(digest) {
		return nil, 0, fmt.Errorf("digest non valido: %q", digest)
	}
	file, err := os.Open(s.objectPath(digest))
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}

// StoreFile splits a file into fixed-size chunks, stores new ones and returns
// the whole-file digest, its size and the ordered chunk digests.
func (s *ChunkStore) StoreFile(path string, chunkSize int) (string, int64, []string, error) {
	if chunkSize <= 0 {
		chunkSize = 1024 * 1024
	}
	file, err := os.Open(path)
	if err != nil {
		return "", 0, nil, err
	}
	defer file.Close()
	whole := sha256.New()
	chunks := []string{}
	buffer := make([]byte, chunkSize)
	for {
		n, err := io.ReadFull(file, buffer)
		if n > 0 {
			digest, putErr := s.Put(buffer[:n])
			if putErr != nil {
				return "", 0, nil, putErr
			}
			chunks = append(chunks, digest)
			if _, err := whole.Write(buffer[:n]); err != nil {
				return "", 0, nil, err
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return "", 0, nil, err
		}
	}
	info, err := file.Stat()
	if err != nil {
		return "", 0, nil, err
	}
	return hex.EncodeToString(whole.Sum(nil)), info.Size(), chunks, nil
}

// Assemble writes chunks to a temporary file and atomically renames it.
func (s *ChunkStore) Assemble(chunks []string, target string) error {
	_, err := s.assemble(chunks, target, "")
	return err
}

// AssembleVerified hashes while assembling and reports whether the result
// matches expected. Publishing can then skip re-reading the whole new file
// just to compute the digest a second time.
func (s *ChunkStore) AssembleVerified(chunks []string, target, expected string) (bool, error) {
	return s.assemble(chunks, target, expected)
}

func (s *ChunkStore) assemble(chunks []string, target, expected string) (bool, error) {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".nasbox-assemble-*")
	if err != nil {
		return false, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	hash := sha256.New()
	var writer io.Writer = tmp
	if expected != "" {
		writer = io.MultiWriter(tmp, hash)
	}
	buffer := make([]byte, 256*1024)
	for _, digest := range chunks {
		file, size, err := s.Open(digest)
		if err != nil {
			tmp.Close()
			return false, fmt.Errorf("chunk %s: %w", digest, err)
		}
		// The anonymous wrapper hides os.File.ReadFrom so the large buffer
		// is actually used instead of Go's default 32 KB.
		written, err := io.CopyBuffer(struct{ io.Writer }{writer}, io.LimitReader(file, size), buffer)
		file.Close()
		if err != nil || written != size {
			tmp.Close()
			return false, fmt.Errorf("chunk %s incompleto", digest)
		}
	}
	if expected != "" && hex.EncodeToString(hash.Sum(nil)) != expected {
		tmp.Close()
		return false, nil
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	return true, os.Rename(name, target)
}

type SnapshotFile struct {
	Path    string   `json:"path"`
	Digest  string   `json:"digest"`
	Size    int64    `json:"size"`
	MTimeNS int64    `json:"mtime_ns"`
	Chunks  []string `json:"chunks"`
}

type Snapshot struct {
	ID        string         `json:"id"`
	CreatedAt int64          `json:"created_at"`
	Device    string         `json:"device"`
	Files     []SnapshotFile `json:"files"`
}

func (s *ChunkStore) snapshotPath(id string) string {
	return filepath.Join(s.root, "snapshots", id+".json")
}

// snapshotIDPattern matches exactly what newSnapshotID generates
// ("<unix seconds>-<8 random bytes hex>"). Anything else — notably
// "../.." traversal coming from a client-supplied --chunk-restore ID —
// is refused before it ever reaches a filesystem path.
var snapshotIDPattern = regexp.MustCompile(`^\d+-[0-9a-f]{16}$`)

func validSnapshotID(id string) bool {
	return snapshotIDPattern.MatchString(id)
}

// errChunkQuotaExceeded rejects chunk ingress once the store is at its
// configured CHUNK_MAX_MB budget. Before this check, the quota only drove
// garbage collection of unreferenced chunks, so a client (or a bug) could
// fill the volume with referenced-or-not chunks unchecked.
var errChunkQuotaExceeded = errors.New("quota dello store chunk superata (CHUNK_MAX_MB): GC non libera abbastanza spazio, valuta di aumentare CHUNK_MAX_MB")

// chunkQuotaLimitBytes is the configured ingress budget (0 = unlimited).
func (c *Context) chunkQuotaLimitBytes() int64 {
	return parseConfigInt(c.Config["CHUNK_MAX_MB"], 0) * 1024 * 1024
}

// chunkQuotaCurrent reports the store's current usage when a quota is
// configured. Callers invoke it once per batch/request, then track the
// bytes they add themselves, so this never turns into a walk-per-chunk.
func chunkQuotaCurrent(store *ChunkStore, limit int64) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	_, current, err := store.Stats()
	if err != nil {
		return 0, err
	}
	if current >= limit {
		return current, errChunkQuotaExceeded
	}
	return current, nil
}

// chunkRoomInterval limita quanto spesso un upload può avviare una pulizia:
// con lo store pieno di dati non rimovibili ogni blocco la ripeterebbe.
const chunkRoomInterval = 5 * time.Minute

// chunkRoom reports the store usage for an upload, making room first when the
// store is close to its quota. Without this, a store filled by cached live
// files rejected every upload until the nightly pass.
func (c *Context) chunkRoom(store *ChunkStore) (int64, error) {
	limit := c.chunkQuotaLimitBytes()
	current, err := chunkQuotaCurrent(store, limit)
	if limit <= 0 || current <= limit*evictHighPercent/100 {
		return current, err
	}
	stamp := filepath.Join(c.StateDir, "chunk-room.stamp")
	if !stampOlderThan(stamp, chunkRoomInterval) {
		return current, err
	}
	touchStamp(stamp)
	live, liveErr := c.liveDigests()
	if liveErr != nil {
		c.logEvent("chunk_gc_error", map[string]any{"error": liveErr.Error()})
		return current, err
	}
	report, gcErr := store.GC(GCOptions{Live: live, Grace: DefaultChunkGrace, MaxBytes: chunkGCBudget(current, limit)})
	if gcErr != nil {
		c.logEvent("chunk_gc_error", map[string]any{"error": gcErr.Error()})
		return current, err
	}
	c.logEvent("chunk_gc", map[string]any{
		"objects_removed": report.ObjectsRemoved, "bytes_freed": report.BytesFreed,
		"metas_removed": report.MetasRemoved, "bytes_before": report.BytesBefore,
		"bytes_after": report.BytesAfter, "quota_triggered": true, "on_upload": true,
	})
	return chunkQuotaCurrent(store, limit)
}

func chunkQuotaExceeded(current, addedNew, limit int64) bool {
	return limit > 0 && current+addedNew > limit
}

func newSnapshotID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d-%s", time.Now().Unix(), hex.EncodeToString(buf)), nil
}

// CreateSnapshot stores the listed files as chunks and writes a snapshot.
func (s *ChunkStore) CreateSnapshot(root string, paths []string, device string) (*Snapshot, error) {
	id, err := newSnapshotID()
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{ID: id, CreatedAt: time.Now().Unix(), Device: device, Files: []SnapshotFile{}}
	for _, relative := range paths {
		if !validRelative(relative) {
			return nil, fmt.Errorf("percorso non valido: %q", relative)
		}
		// Resolve component by component: a symlinked ancestor inside the
		// share must not snapshot a file outside root. Unresolvable or
		// missing paths are skipped, as before.
		full, err := resolveRelativeNoSymlinks(root, relative)
		if err != nil {
			continue
		}
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		digest, size, chunks, err := s.StoreFile(full, 1024*1024)
		if err != nil {
			return nil, err
		}
		snap.Files = append(snap.Files, SnapshotFile{
			Path: encodeField(relative), Digest: digest, Size: size,
			MTimeNS: info.ModTime().UnixNano(), Chunks: chunks,
		})
	}
	if err := s.SaveSnapshot(snap); err != nil {
		return nil, err
	}
	return snap, nil
}

func (s *ChunkStore) SaveSnapshot(snap *Snapshot) error {
	if !validSnapshotID(snap.ID) {
		return fmt.Errorf("snapshot id non valido: %q", snap.ID)
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.root, "tmp"), "snapshot-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.snapshotPath(snap.ID))
}

func (s *ChunkStore) LoadSnapshot(id string) (*Snapshot, error) {
	if !validSnapshotID(id) {
		return nil, fmt.Errorf("snapshot id non valido: %q", id)
	}
	data, err := os.ReadFile(s.snapshotPath(id))
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{}
	if err := json.Unmarshal(data, snap); err != nil {
		return nil, err
	}
	if snap.ID != id {
		return nil, fmt.Errorf("snapshot %q: id contenuto (%q) diverso da quello richiesto", id, snap.ID)
	}
	return snap, nil
}

func (s *ChunkStore) ListSnapshots() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.root, "snapshots"))
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if filepath.Ext(name) == ".json" {
			ids = append(ids, name[:len(name)-5])
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// RestoreFile materializes one file from a snapshot into target.
func (s *ChunkStore) RestoreFile(snap *Snapshot, relative, target string) error {
	for _, file := range snap.Files {
		if file.Path != encodeField(relative) {
			continue
		}
		if err := s.Assemble(file.Chunks, target); err != nil {
			return err
		}
		// A corrupted object would otherwise produce a silently wrong restore.
		// The publish path verifies the assembled file too; restore must not be
		// the one place where metadata claims one digest and disk holds another.
		digest, err := sha256File(target)
		if err != nil {
			_ = os.Remove(target)
			return err
		}
		if digest != file.Digest {
			_ = os.Remove(target)
			return fmt.Errorf("restore %q: digest %s diverso da quello atteso %s", relative, digest, file.Digest)
		}
		return nil
	}
	return fmt.Errorf("percorso %q non presente nello snapshot %s", relative, snap.ID)
}

func (s *ChunkStore) fileMetaPath(digest string) string {
	return filepath.Join(s.root, "files", digest+".json")
}

// SaveFileMeta records which chunks compose a published file, so another PC
// can ask for exactly the chunks it is missing instead of the whole file.
func (s *ChunkStore) SaveFileMeta(digest string, chunks []string) error {
	dir := filepath.Join(s.root, "files")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(struct {
		Chunks []string `json:"chunks"`
	}{Chunks: chunks})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "meta-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.fileMetaPath(digest))
}

// touchFileMeta marks a file's chunks as in use, so eviction takes the least
// recently requested files and never one a client is downloading.
func (s *ChunkStore) touchFileMeta(digest string) {
	path := s.fileMetaPath(digest)
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) < touchInterval {
		return
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

func (s *ChunkStore) LoadFileMeta(digest string) ([]string, error) {
	data, err := os.ReadFile(s.fileMetaPath(digest))
	if err != nil {
		return nil, err
	}
	meta := struct {
		Chunks []string `json:"chunks"`
	}{}
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	return meta.Chunks, nil
}

func (s *ChunkStore) Stats() (objects int, bytes int64, err error) {
	objectRoot := filepath.Join(s.root, "objects")
	err = filepath.Walk(objectRoot, func(_ string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.Mode().IsRegular() {
			objects++
			bytes += info.Size()
		}
		return nil
	})
	return objects, bytes, err
}

func (c *Context) chunkStore() (*ChunkStore, error) {
	root := value(c.Config, "CHUNK_STORE_DIR", filepath.Join(c.StateDir, "chunks"))
	return NewChunkStore(root)
}

// ChunkSize returns the configured chunk size (default 1 MiB).
func (c *Context) ChunkSize() int {
	raw := strings.Fields(value(c.Config, "CHUNK_SIZE", "1048576"))
	if len(raw) == 0 {
		return 1024 * 1024
	}
	n, err := strconv.Atoi(raw[0])
	if err != nil || n < 4096 {
		return 1024 * 1024
	}
	return n
}
