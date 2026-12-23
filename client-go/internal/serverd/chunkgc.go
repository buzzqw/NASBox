package serverd

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Il chunk store è una cache di deduplica/trasferimento: i byte autorevoli dei
// file vivi restano nell'albero, mentre gli snapshot sono l'unica parte che
// non si ricostruisce. La GC è quindi conservativa:
//
//   - un chunk si cancella solo se nessun meta-file "vivo" né nessuno snapshot
//     lo referenzia **e** è più vecchio del periodo di grazia (un upload non
//     ancora pubblicato ha chunk ma non ancora il meta);
//   - un meta-file è "vivo" se il suo digest compare nel manifest vivo, oppure
//     se è recente;
//   - se uno snapshot o un meta recente non si legge, non si cancella nulla;
//   - vicino alla quota (CHUNK_MAX_MB) anche i chunk dei file vivi si possono
//     togliere, dal meno usato: i byte restano nell'albero e `--chunk-ingest`
//     li rimette nello store alla prossima richiesta.
//
// `--chunk-has` aggiorna la data dei chunk che trova, così un chunk riusato da
// un client non può essere raccolto tra "ce l'hai?" e la pubblicazione.

// DefaultChunkGrace è il periodo di grazia predefinito della GC.
const DefaultChunkGrace = 24 * time.Hour

// touchInterval evita di riscrivere la data di un chunk già toccato di recente.
const touchInterval = 10 * time.Minute

// evictGrace protegge dall'eviction ciò che un client sta usando adesso: deve
// restare ben sopra touchInterval, altrimenti un chunk appena confermato da
// `--chunk-has` potrebbe sparire prima della pubblicazione.
const evictGrace = time.Hour

// Sopra evictHighPercent della quota si scende fino a evictLowPercent, così
// gli upload trovano spazio e l'eviction non riparte a ogni passata.
const (
	evictHighPercent = 90
	evictLowPercent  = 75
)

// chunkGCBudget is the size a GC pass should reach for the given usage.
func chunkGCBudget(current, limit int64) int64 {
	if limit > 0 && current > limit*evictHighPercent/100 {
		return limit * evictLowPercent / 100
	}
	return limit
}

// chunkGCBudget applies the thresholds to the store as it is now.
func (c *Context) chunkGCBudget(store *ChunkStore) (int64, error) {
	limit := c.chunkQuotaLimitBytes()
	if limit <= 0 {
		return 0, nil
	}
	_, current, err := store.Stats()
	if err != nil {
		return 0, err
	}
	return chunkGCBudget(current, limit), nil
}

// Touch segna un chunk come usato adesso. Gli errori sono ignorati: è solo una
// protezione in più contro la GC.
func (s *ChunkStore) Touch(digest string) {
	path := s.objectPath(digest)
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) < touchInterval {
		return
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// HasAndTouch combines Has and Touch in one stat. --chunk-has receives up to
// 100k digests per sync, so two stats per digest doubled the syscalls.
func (s *ChunkStore) HasAndTouch(digest string) bool {
	path := s.objectPath(digest)
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if time.Since(info.ModTime()) >= touchInterval {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
	}
	return true
}

// GCOptions configura una passata di garbage collection.
type GCOptions struct {
	Live     map[string]bool // digest di file interi presenti nel manifest vivo
	Grace    time.Duration
	DryRun   bool
	Now      time.Time
	MaxBytes int64 // 0 = nessuna quota; >0 = libera fino a rientrare sotto questo limite
}

// GCReport riassume una passata di GC.
type GCReport struct {
	ObjectsScanned int
	ObjectsRemoved int
	BytesFreed     int64
	MetasScanned   int
	MetasRemoved   int
	TmpRemoved     int
	BytesBefore    int64
	BytesAfter     int64
	QuotaBlocked   bool // la quota non è raggiungibile senza toccare dati vivi
}

func isDigest(value string) bool { return digest64.MatchString(value) }

// walkObjects chiama fn per ogni oggetto del store con il suo digest.
func (s *ChunkStore) walkObjects(fn func(digest, path string, info os.FileInfo) error) error {
	root := filepath.Join(s.root, "objects")
	prefixes, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, prefix := range prefixes {
		if !prefix.IsDir() || len(prefix.Name()) != 2 {
			continue
		}
		dir := filepath.Join(root, prefix.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			digest := prefix.Name() + entry.Name()
			if !isDigest(digest) {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if err := fn(digest, filepath.Join(dir, entry.Name()), info); err != nil {
				return err
			}
		}
	}
	return nil
}

// metaFiles elenca i meta-file (digest → chunk) con la loro data.
func (s *ChunkStore) metaFiles() (map[string]os.FileInfo, error) {
	entries, err := os.ReadDir(filepath.Join(s.root, "files"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	result := make(map[string]os.FileInfo, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") || !isDigest(strings.TrimSuffix(name, ".json")) {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			result[strings.TrimSuffix(name, ".json")] = info
		}
	}
	return result, nil
}

// snapshotChunks raccoglie tutti i chunk referenziati dagli snapshot. Uno
// snapshot illeggibile è un errore: senza di esso non si può dire cosa sia
// raggiungibile.
func (s *ChunkStore) snapshotChunks() (map[string]bool, error) {
	ids, err := s.ListSnapshots()
	if err != nil {
		return nil, err
	}
	marked := map[string]bool{}
	for _, id := range ids {
		snap, err := s.LoadSnapshot(id)
		if err != nil {
			return nil, fmt.Errorf("snapshot %s illeggibile: %w", id, err)
		}
		for _, file := range snap.Files {
			for _, chunk := range file.Chunks {
				marked[chunk] = true
			}
		}
	}
	return marked, nil
}

// GC rimuove meta-file e chunk non più raggiungibili.
func (s *ChunkStore) GC(opts GCOptions) (GCReport, error) {
	var report GCReport
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	grace := opts.Grace
	if grace < 0 {
		grace = 0
	}
	old := func(info os.FileInfo) bool { return now.Sub(info.ModTime()) >= grace }

	marked, err := s.snapshotChunks()
	if err != nil {
		return report, err
	}
	metas, err := s.metaFiles()
	if err != nil {
		return report, err
	}
	var dropMetas []string
	for digest, info := range metas {
		report.MetasScanned++
		chunks, loadErr := s.LoadFileMeta(digest)
		live := opts.Live[digest]
		switch {
		case loadErr != nil && !old(info):
			return report, fmt.Errorf("meta recente %s illeggibile: %w", digest, loadErr)
		case loadErr != nil:
			dropMetas = append(dropMetas, digest) // rotto e vecchio: si rigenera
		case live || !old(info):
			for _, chunk := range chunks {
				marked[chunk] = true
			}
		default:
			dropMetas = append(dropMetas, digest)
		}
	}

	type candidate struct {
		path string
		info os.FileInfo
	}
	candidates := []candidate{}
	var totalBytes int64
	err = s.walkObjects(func(digest, path string, info os.FileInfo) error {
		report.ObjectsScanned++
		totalBytes += info.Size()
		if marked[digest] || !old(info) {
			return nil
		}
		if opts.MaxBytes > 0 {
			// With a quota the oldest unreferenced chunks go first: Touch()
			// refreshes mtime, so recent reuse protects them automatically.
			candidates = append(candidates, candidate{path: path, info: info})
			return nil
		}
		report.ObjectsRemoved++
		report.BytesFreed += info.Size()
		if opts.DryRun {
			return nil
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	})
	if err != nil {
		return report, err
	}
	if opts.MaxBytes > 0 {
		report.BytesBefore = totalBytes
		target := totalBytes - opts.MaxBytes
		if target > 0 {
			sort.Slice(candidates, func(i, j int) bool {
				return candidates[i].info.ModTime().Before(candidates[j].info.ModTime())
			})
			for _, item := range candidates {
				if report.BytesFreed >= target {
					break
				}
				report.ObjectsRemoved++
				report.BytesFreed += item.info.Size()
				if opts.DryRun {
					continue
				}
				if err := os.Remove(item.path); err != nil && !os.IsNotExist(err) {
					return report, err
				}
			}
		}
		if remaining := totalBytes - report.BytesFreed; remaining > opts.MaxBytes {
			if err := s.evictLive(opts, metas, now, remaining-opts.MaxBytes, &report); err != nil {
				return report, err
			}
		}
		report.BytesAfter = totalBytes - report.BytesFreed
		report.QuotaBlocked = report.BytesFreed < target
	}
	// I meta si tolgono dopo i chunk: un'interruzione lascia al peggio un
	// meta che punta a chunk mancanti, che l'fsck segnala e `--file-chunks`
	// tratta come MISS (rigenerato dal file vivo).
	for _, digest := range dropMetas {
		report.MetasRemoved++
		if opts.DryRun {
			continue
		}
		if err := os.Remove(s.fileMetaPath(digest)); err != nil && !os.IsNotExist(err) {
			return report, err
		}
	}
	if !opts.DryRun {
		report.TmpRemoved = s.sweepTmp(now, grace)
		s.removeEmptyPrefixes()
	}
	return report, nil
}

// evictLive toglie dalla cache i file vivi usati meno di recente finché non ha
// liberato need byte. Il meta va via prima dei suoi chunk: un'interruzione
// lascia chunk orfani (raccolti dopo), mai un meta che promette chunk assenti.
func (s *ChunkStore) evictLive(opts GCOptions, metas map[string]os.FileInfo, now time.Time, need int64, report *GCReport) error {
	old := func(info os.FileInfo) bool { return now.Sub(info.ModTime()) >= evictGrace }
	references, err := s.snapshotReferences()
	if err != nil {
		return err
	}
	type liveFile struct {
		digest string
		used   time.Time
		chunks []string
	}
	files := []liveFile{}
	for digest, info := range metas {
		chunks, loadErr := s.LoadFileMeta(digest)
		if loadErr != nil {
			continue
		}
		for _, chunk := range chunks {
			references[chunk]++
		}
		if opts.Live[digest] && old(info) {
			files = append(files, liveFile{digest: digest, used: info.ModTime(), chunks: chunks})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].used.Before(files[j].used) })
	var freed int64
	for _, file := range files {
		if freed >= need {
			return nil
		}
		report.MetasRemoved++
		if !opts.DryRun {
			if err := os.Remove(s.fileMetaPath(file.digest)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		for _, chunk := range file.chunks {
			references[chunk]--
			if references[chunk] > 0 || !isDigest(chunk) {
				continue
			}
			path := s.objectPath(chunk)
			info, statErr := os.Stat(path)
			if statErr != nil || !old(info) {
				continue
			}
			if !opts.DryRun {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			report.ObjectsRemoved++
			report.BytesFreed += info.Size()
			freed += info.Size()
		}
	}
	return nil
}

// snapshotReferences conta i riferimenti degli snapshot, che valgono sempre.
func (s *ChunkStore) snapshotReferences() (map[string]int, error) {
	marked, err := s.snapshotChunks()
	if err != nil {
		return nil, err
	}
	references := make(map[string]int, len(marked))
	for chunk := range marked {
		references[chunk]++
	}
	return references, nil
}

func (s *ChunkStore) sweepTmp(now time.Time, grace time.Duration) int {
	if grace < time.Hour {
		grace = time.Hour
	}
	entries, err := os.ReadDir(filepath.Join(s.root, "tmp"))
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || now.Sub(info.ModTime()) < grace {
			continue
		}
		if os.Remove(filepath.Join(s.root, "tmp", entry.Name())) == nil {
			removed++
		}
	}
	return removed
}

func (s *ChunkStore) removeEmptyPrefixes() {
	root := filepath.Join(s.root, "objects")
	prefixes, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, prefix := range prefixes {
		if prefix.IsDir() {
			_ = os.Remove(filepath.Join(root, prefix.Name())) // fallisce se non vuota
		}
	}
}

// FsckReport riassume una verifica di integrità.
type FsckReport struct {
	Objects      int
	Corrupt      int
	Metas        int
	MetasBroken  int
	SnapshotsBad int
	Repaired     int
	Problems     []string
}

// Fsck rilegge ogni chunk e ne verifica lo SHA-256, poi controlla che meta e
// snapshot puntino a chunk esistenti. Con repair rimuove solo ciò che è
// ricostruibile: un chunk corrotto referenziato da uno snapshot NON va rimosso,
// altrimenti si perde definitivamente una versione storica.
func (s *ChunkStore) Fsck(repair bool) (FsckReport, error) {
	var report FsckReport
	problem := func(format string, args ...any) {
		if len(report.Problems) < 200 {
			report.Problems = append(report.Problems, fmt.Sprintf(format, args...))
		}
	}
	// Load snapshots first: their references decide whether a corrupt chunk
	// may be deleted. If a snapshot is unreadable we are conservative and keep
	// every corrupt object.
	snapshots := map[string]*Snapshot{}
	snapshotChunks := map[string]bool{}
	snapshotsReadable := true
	ids, err := s.ListSnapshots()
	if err != nil {
		return report, err
	}
	for _, id := range ids {
		snap, loadErr := s.LoadSnapshot(id)
		if loadErr != nil {
			snapshotsReadable = false
			report.SnapshotsBad++
			problem("snapshot %s illeggibile", id)
			continue
		}
		snapshots[id] = snap
		for _, file := range snap.Files {
			for _, chunk := range file.Chunks {
				snapshotChunks[chunk] = true
			}
		}
	}
	present := map[string]bool{}
	err = s.walkObjects(func(digest, path string, info os.FileInfo) error {
		report.Objects++
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, copyErr := io.Copy(hash, file)
		file.Close()
		if copyErr != nil {
			return copyErr
		}
		if hex.EncodeToString(hash.Sum(nil)) != digest {
			report.Corrupt++
			problem("chunk corrotto %s", digest)
			if repair && snapshotsReadable && !snapshotChunks[digest] && os.Remove(path) == nil {
				report.Repaired++
			}
			return nil
		}
		present[digest] = true
		return nil
	})
	if err != nil {
		return report, err
	}
	metas, err := s.metaFiles()
	if err != nil {
		return report, err
	}
	for digest := range metas {
		report.Metas++
		chunks, loadErr := s.LoadFileMeta(digest)
		broken := loadErr != nil
		if !broken {
			for _, chunk := range chunks {
				if !present[chunk] {
					broken = true
					break
				}
			}
		}
		if !broken {
			continue
		}
		report.MetasBroken++
		problem("meta rotto %s", digest)
		if repair && os.Remove(s.fileMetaPath(digest)) == nil {
			report.Repaired++
		}
	}
	for _, id := range ids {
		snap, ok := snapshots[id]
		if !ok {
			continue
		}
		for _, file := range snap.Files {
			for _, chunk := range file.Chunks {
				if !present[chunk] {
					report.SnapshotsBad++
					problem("snapshot %s: chunk mancante %s (%s)", id, chunk, file.Path)
					break
				}
			}
		}
	}
	return report, nil
}

// liveDigests legge i digest dei file vivi direttamente dall'indice SQLite,
// senza costruire ~98k righe di manifesto. Se l'indice non è utilizzabile,
// ricade sul manifesto renderizzato (comportamento storico).
func (c *Context) liveDigests() (map[string]bool, error) {
	var live map[string]bool
	err := c.withJournalLock(func() error {
		index, err := openMetadataIndex(c.paths())
		if err != nil {
			return err
		}
		defer index.Close()
		if err := index.syncLocked(); err != nil {
			return err
		}
		live, err = index.liveDigests(c.Config["TOMBSTONE_TTL_DAYS"])
		return err
	})
	if err == nil {
		return live, nil
	}
	rows, renderErr := c.cachedManifestRows()
	if renderErr != nil {
		return nil, renderErr
	}
	live = make(map[string]bool, len(rows))
	for _, row := range rows {
		fields := strings.Split(row, "\t")
		if len(fields) > 1 && isDigest(fields[1]) {
			live[fields[1]] = true
		}
	}
	return live, nil
}

func parseChunkFlags(args []string) (dryRun, repair bool, grace time.Duration, err error) {
	grace = DefaultChunkGrace
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "--dry-run":
			dryRun = true
		case "--repair":
			repair = true
		case "--grace-hours":
			index++
			if index >= len(args) {
				return false, false, 0, fmt.Errorf("--grace-hours richiede un valore")
			}
			hours, convErr := strconv.ParseFloat(args[index], 64)
			if convErr != nil || hours < 0 {
				return false, false, 0, fmt.Errorf("--grace-hours non valido: %q", args[index])
			}
			grace = time.Duration(hours * float64(time.Hour))
		default:
			return false, false, 0, fmt.Errorf("opzione sconosciuta: %q", args[index])
		}
	}
	return dryRun, repair, grace, nil
}

func cmdChunkGC(ctx *Context, args []string) error {
	dryRun, _, grace, err := parseChunkFlags(args)
	if err != nil {
		return err
	}
	store, err := ctx.chunkStore()
	if err != nil {
		return err
	}
	live, err := ctx.liveDigests()
	if err != nil {
		return err
	}
	maxBytes, err := ctx.chunkGCBudget(store)
	if err != nil {
		return err
	}
	report, err := withLowPriority(func() (GCReport, error) {
		return store.GC(GCOptions{Live: live, Grace: grace, DryRun: dryRun, MaxBytes: maxBytes})
	}, int(parseConfigInt(ctx.Config["CHUNK_SCRUB_NICE"], 10)))
	if err != nil {
		return err
	}
	fmt.Println("CHUNK_GC_V1")
	fmt.Printf("DRY_RUN=%t\n", dryRun)
	fmt.Printf("OBJECTS_SCANNED=%d\nOBJECTS_REMOVED=%d\nBYTES_FREED=%d\n",
		report.ObjectsScanned, report.ObjectsRemoved, report.BytesFreed)
	fmt.Printf("METAS_SCANNED=%d\nMETAS_REMOVED=%d\nTMP_REMOVED=%d\n",
		report.MetasScanned, report.MetasRemoved, report.TmpRemoved)
	fmt.Printf("BYTES_BEFORE=%d\nBYTES_AFTER=%d\nQUOTA_BLOCKED=%t\n",
		report.BytesBefore, report.BytesAfter, report.QuotaBlocked)
	return nil
}

func cmdChunkFsck(ctx *Context, args []string) error {
	_, repair, _, err := parseChunkFlags(args)
	if err != nil {
		return err
	}
	store, err := ctx.chunkStore()
	if err != nil {
		return err
	}
	report, err := withLowPriority(func() (FsckReport, error) {
		return store.Fsck(repair)
	}, int(parseConfigInt(ctx.Config["CHUNK_SCRUB_NICE"], 10)))
	if err != nil {
		return err
	}
	ctx.recordFsck(report)
	fmt.Println("CHUNK_FSCK_V1")
	fmt.Printf("OBJECTS=%d\nCORRUPT=%d\nMETAS=%d\nMETAS_BROKEN=%d\nSNAPSHOT_PROBLEMS=%d\nREPAIRED=%d\n",
		report.Objects, report.Corrupt, report.Metas, report.MetasBroken, report.SnapshotsBad, report.Repaired)
	for _, line := range report.Problems {
		fmt.Println("PROBLEM=" + line)
	}
	if report.Corrupt+report.MetasBroken+report.SnapshotsBad-report.Repaired > 0 {
		return exitCode(2)
	}
	return nil
}
