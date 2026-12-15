package serverd

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Rewind: riportare l'albero condiviso allo stato di una data passata,
// usando il journal come storia. Lo stato a una data è ricostruito dal
// manifest base (snapshot dell'ultima compattazione) più i commit di
// journal con timestamp <= data; l'orizzonte di rewind è quindi l'ultima
// compattazione del journal, oltre la quale la storia è solo nel manifest
// base (stato "a inizio journal corrente"). Il piano è sempre calcolabile
// e mostrabile prima di eseguire (dry-run): i restore richiedono che i
// chunk del digest di destinazione siano ancora nello store, altrimenti il
// file è segnalato come non disponibile e non viene toccato.

type rewindRow struct {
	path   string // encoded, as in manifest/journal
	digest string
	size   string
	mtime  string
	device string
	ts     string
	causal string
}

func parseManifestRow(line string) (rewindRow, bool) {
	f := strings.Split(line, "\t")
	if len(f) < 6 {
		return rewindRow{}, false
	}
	r := rewindRow{path: f[0], digest: f[1], size: f[2], mtime: f[3], device: f[4], ts: f[5]}
	if len(f) > 6 {
		r.causal = f[6]
	}
	return r, true
}

func (r rewindRow) line() string {
	return strings.Join([]string{r.path, r.digest, r.size, r.mtime, r.device, r.ts, r.causal}, "\t")
}

func (r rewindRow) isFile() bool { return r.digest != "" }

// applyJournalRows applies PUT/DELETE journal rows to state, mirroring
// renderManifestLegacy's flush semantics.
func applyJournalRows(state map[string]rewindRow, rows []string) {
	for _, row := range rows {
		f := strings.Split(row, "\t")
		switch f[0] {
		case "DELETE":
			if len(f) < 7 {
				continue
			}
			state[f[1]] = rewindRow{path: f[1], device: f[5], ts: f[6], causal: fieldOr(f, 7, "")}
		case "PUT":
			if len(f) < 7 || f[1] == "" {
				continue
			}
			state[f[1]] = rewindRow{
				path: f[1], digest: f[2], size: f[3], mtime: f[4],
				device: f[5], ts: f[6], causal: fieldOr(f, 7, ""),
			}
		}
	}
}

func commitTimestamp(rows []string) int64 {
	var latest int64
	for _, row := range rows {
		f := strings.Split(row, "\t")
		if len(f) > 6 {
			if ts, err := strconv.ParseInt(f[6], 10, 64); err == nil && ts > latest {
				latest = ts
			}
		}
	}
	return latest
}

// rewindStates builds the current and target states for a rewind to
// targetUnix (seconds). keepCommits is how many journal commits (from the
// oldest still in the journal) belong to the target state.
func (c *Context) rewindStates(targetUnix int64) (current, target map[string]rewindRow, keepCommits, totalCommits int, err error) {
	p := c.paths()
	baseLines, err := readLines(p.Manifest)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	base := map[string]rewindRow{}
	for _, line := range baseLines {
		if line == "NASBOX_MANIFEST_V1" {
			continue
		}
		if r, ok := parseManifestRow(line); ok {
			base[r.path] = r
		}
	}
	// Journal commits start right after the header line.
	headerLen := int64(len("NASBOX_JOURNAL_V1\n"))
	if info, statErr := os.Stat(p.Journal); statErr == nil && info.Size() < headerLen {
		headerLen = info.Size()
	}
	commits, _, err := readJournalCommits(p.Journal, headerLen)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	totalCommits = len(commits)
	keepCommits = 0
	for _, commit := range commits {
		if commitTimestamp(commit.Rows) <= targetUnix {
			keepCommits++
		} else {
			break
		}
	}
	target = map[string]rewindRow{}
	for k, v := range base {
		target[k] = v
	}
	for _, commit := range commits[:keepCommits] {
		applyJournalRows(target, commit.Rows)
	}
	current = map[string]rewindRow{}
	for k, v := range base {
		current[k] = v
	}
	for _, commit := range commits {
		applyJournalRows(current, commit.Rows)
	}
	return current, target, keepCommits, totalCommits, nil
}

type rewindOp struct {
	encPath string
	row     rewindRow
	delete  bool
}

type rewindPlanData struct {
	targetTS     int64
	path         string // decoded subtree filter ("" = whole tree)
	keepCommits  int
	totalCommits int
	restores     []rewindOp
	deletes      []rewindOp
	unavailable  []rewindOp
}

// computeRewindPlan diffs current vs target state at targetUnix,
// optionally restricted to one path (file or folder subtree; "" = whole
// tree). onlyPath is a decoded slash-separated relative path.
func (c *Context) computeRewindPlan(targetUnix int64, onlyPath string) (rewindPlanData, error) {
	current, target, keep, total, err := c.rewindStates(targetUnix)
	if err != nil {
		return rewindPlanData{}, err
	}
	plan := rewindPlanData{targetTS: targetUnix, keepCommits: keep, totalCommits: total, path: onlyPath}
	encOnly := ""
	if onlyPath != "" {
		encOnly = encodeField(onlyPath)
	}
	paths := map[string]bool{}
	for p := range target {
		paths[p] = true
	}
	for p := range current {
		paths[p] = true
	}
	ordered := make([]string, 0, len(paths))
	for p := range paths {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	store, storeErr := c.chunkStore()
	for _, encPath := range ordered {
		if encOnly != "" && encPath != encOnly && !strings.HasPrefix(encPath, encOnly+"/") {
			continue
		}
		if internalPath.MatchString(decodeField(encPath)) {
			continue
		}
		trow, inTarget := target[encPath]
		crow, inCurrent := current[encPath]
		// Semantic equality: device/ts of a row change at every publish,
		// so they must not make a file look different from its target.
		if inTarget && inCurrent && trow.digest == crow.digest && trow.size == crow.size &&
			trow.mtime == crow.mtime && trow.causal == crow.causal {
			continue
		}
		// Tombstone contro tombstone: nessuna azione sul filesystem.
		targetIsFile := inTarget && trow.isFile()
		currentIsFile := inCurrent && crow.isFile()
		if !targetIsFile && !currentIsFile {
			continue
		}
		if targetIsFile {
			op := rewindOp{encPath: encPath, row: trow}
			if storeErr != nil {
				return rewindPlanData{}, storeErr
			}
			if _, err := store.LoadFileMeta(trow.digest); err != nil {
				plan.unavailable = append(plan.unavailable, op)
			} else {
				plan.restores = append(plan.restores, op)
			}
			continue
		}
		// Target tombstone/assente e file presente ora: va eliminato.
		plan.deletes = append(plan.deletes, rewindOp{encPath: encPath, row: crow, delete: true})
	}
	return plan, nil
}

func printRewindPlan(plan rewindPlanData) {
	fmt.Println("REWIND_PLAN_V1")
	fmt.Printf("TARGET_TS=%d\n", plan.targetTS)
	if plan.path != "" {
		fmt.Printf("PATH=%s\n", encodeField(plan.path))
	}
	fmt.Printf("KEEP_COMMITS=%d\n", plan.keepCommits)
	fmt.Printf("TOTAL_COMMITS=%d\n", plan.totalCommits)
	fmt.Printf("RESTORE=%d\n", len(plan.restores))
	fmt.Printf("DELETE=%d\n", len(plan.deletes))
	fmt.Printf("UNAVAILABLE=%d\n", len(plan.unavailable))
	listed := 0
	for _, op := range plan.restores {
		if listed >= 500 {
			break
		}
		fmt.Printf("RESTORE\t%s\t%s\t%s\t%s\t%s\n", op.encPath, op.row.digest, op.row.size, op.row.mtime, op.row.causal)
		listed++
	}
	for _, op := range plan.deletes {
		if listed >= 500 {
			break
		}
		fmt.Printf("DELETE\t%s\n", op.encPath)
		listed++
	}
	for _, op := range plan.unavailable {
		if listed >= 500 {
			break
		}
		fmt.Printf("UNAVAILABLE\t%s\t%s\n", op.encPath, op.row.digest)
		listed++
	}
	if len(plan.restores)+len(plan.deletes)+len(plan.unavailable) > listed {
		fmt.Println("TRUNCATED=1")
	}
}

// rewindPathArg validates an optional subtree filter argument shared by
// plan/execute ("", "." = whole tree).
func rewindPathArg(raw string) (string, error) {
	if raw == "" || raw == "." {
		return "", nil
	}
	raw = strings.Trim(raw, "/")
	if !validRelative(raw) {
		return "", fmt.Errorf("percorso rewind non valido: %q", raw)
	}
	return raw, nil
}

// cmdRewindDates lists the selectable rewind target dates present in the
// journal (newest first), optionally restricted to one path.
func cmdRewindDates(ctx *Context, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("uso: --rewind-dates [percorso]")
	}
	onlyPath := ""
	var err error
	if len(args) == 1 {
		if onlyPath, err = rewindPathArg(args[0]); err != nil {
			return err
		}
	}
	p := ctx.paths()
	// Journal commits start right after the header line (same logic as
	// rewindStates).
	headerLen := int64(len("NASBOX_JOURNAL_V1\n"))
	if info, statErr := os.Stat(p.Journal); statErr == nil && info.Size() < headerLen {
		headerLen = info.Size()
	}
	commits, _, err := readJournalCommits(p.Journal, headerLen)
	if err != nil {
		return err
	}
	encOnly := ""
	if onlyPath != "" {
		encOnly = encodeField(onlyPath)
	}
	type dateOption struct {
		unix    int64
		commit  int
		touched int
	}
	byTS := map[int64]*dateOption{}
	for i, commit := range commits {
		ts := commitTimestamp(commit.Rows)
		if ts == 0 {
			continue
		}
		touched := 0
		for _, row := range commit.Rows {
			f := strings.Split(row, "\t")
			if len(f) <= 6 || (f[0] != "PUT" && f[0] != "DELETE") {
				continue
			}
			if encOnly != "" && f[1] != encOnly && !strings.HasPrefix(f[1], encOnly+"/") {
				continue
			}
			touched++
		}
		if encOnly != "" && touched == 0 {
			continue
		}
		commitIndex := i + 1
		if existing, ok := byTS[ts]; ok {
			existing.touched += touched
			existing.commit = commitIndex
		} else {
			byTS[ts] = &dateOption{unix: ts, commit: commitIndex, touched: touched}
		}
	}
	options := make([]*dateOption, 0, len(byTS))
	for _, opt := range byTS {
		options = append(options, opt)
	}
	sort.Slice(options, func(i, j int) bool { return options[i].unix > options[j].unix })
	if len(options) > 200 {
		options = options[:200]
	}
	fmt.Println("REWIND_DATES_V1")
	for _, opt := range options {
		fmt.Printf("DATE\t%d\t%d\t%d\n", opt.unix, opt.commit, opt.touched)
	}
	fmt.Printf("TOTAL_COMMITS=%d\n", len(commits))
	return nil
}

func cmdRewindPlan(ctx *Context, args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("uso: --rewind-plan <unix> [percorso]")
	}
	targetUnix, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || targetUnix <= 0 {
		return fmt.Errorf("timestamp non valido: %q", args[0])
	}
	onlyPath := ""
	if len(args) == 2 {
		if onlyPath, err = rewindPathArg(args[1]); err != nil {
			return err
		}
	}
	plan, err := ctx.computeRewindPlan(targetUnix, onlyPath)
	if err != nil {
		return err
	}
	printRewindPlan(plan)
	return nil
}

// rewindExecuteRestores publishes the restore ops in batches through the
// normal chunk-publish transaction machinery (backups + intent + journal).
func (c *Context) rewindExecuteRestores(device, runTS string, ops []rewindOp, store *ChunkStore) (done int, failures []string) {
	const batchSize = 100
	for start := 0; start < len(ops); start += batchSize {
		end := start + batchSize
		if end > len(ops) {
			end = len(ops)
		}
		records := make([]publishRecord, 0, end-start)
		paths := make([]string, 0, end-start)
		for _, op := range ops[start:end] {
			chunks, err := store.LoadFileMeta(op.row.digest)
			if err != nil {
				failures = append(failures, decodeField(op.encPath))
				continue
			}
			records = append(records, publishRecord{
				path: decodeField(op.encPath), digest: op.row.digest,
				size: op.row.size, mtime: op.row.mtime, causal: op.row.causal, chunks: chunks,
			})
			paths = append(paths, decodeField(op.encPath))
		}
		if len(records) == 0 {
			continue
		}
		txid := "rewind-" + runTS + "-" + randomSuffix()
		if err := c.publishChunkRecords(device, txid, runTS, "replace", records); err != nil {
			failures = append(failures, paths...)
			continue
		}
		done += len(records)
	}
	return done, failures
}

// rewindExecuteDeletes moves the delete ops to the NAS trash in one
// journal transaction, following the checked-delete intent pattern.
func (c *Context) rewindExecuteDeletes(device, runTS string, ops []rewindOp) (done int, failures []string, err error) {
	if len(ops) == 0 {
		return 0, nil, nil
	}
	err = c.withJournalLock(func() error {
		if err := c.recoverMutationIntentsLocked(device); err != nil {
			return err
		}
		type move struct {
			encPath, rel, target, backup, backupRelative string
			prior                                        *publishIntentFileState
			row                                          string
		}
		var moves []move
		intentOps := []mutationIntentOp{}
		ts := journalNow()
		for _, op := range ops {
			rel := decodeField(op.encPath)
			if !validRelative(rel) || verifyPublishPath(c.ShareRoot, rel) != nil {
				failures = append(failures, rel)
				continue
			}
			target := filepath.Join(c.ShareRoot, filepath.FromSlash(rel))
			info, statErr := os.Lstat(target)
			if statErr != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				if os.IsNotExist(statErr) {
					continue // gia assente: meta raggiunta
				}
				failures = append(failures, rel)
				continue
			}
			backupRelative := publishBackupRelative(rel, runTS)
			if verifyPublishPath(c.ShareRoot, backupRelative) != nil {
				failures = append(failures, rel)
				continue
			}
			prior, priorErr := publishPriorFromInfo(info)
			if priorErr != nil {
				failures = append(failures, rel)
				continue
			}
			row := journalRowDELETE(encodeField(rel), "", "0", "0", encodeField(device), ts)
			moves = append(moves, move{op.encPath, rel, target, filepath.Join(c.ShareRoot, filepath.FromSlash(backupRelative)), backupRelative, prior, row})
			intentOps = append(intentOps, mutationIntentOp{Path: rel, Backup: backupRelative, Prior: prior, Rows: []string{row}})
		}
		if len(moves) == 0 {
			return nil
		}
		txid := "rewind-delete-" + runTS + "-" + randomSuffix()
		intent, err := c.prepareMutationIntent(mutationIntentPayload{
			Version: mutationIntentVersion, TxID: txid, Device: device, RunTS: runTS,
			Kind: mutationKindDelete, Ops: intentOps,
		})
		if err != nil {
			return err
		}
		defer intent.close()
		var moved []move
		for _, m := range moves {
			if err := os.MkdirAll(filepath.Dir(m.backup), 0o755); err != nil {
				failures = append(failures, m.rel)
				continue
			}
			if err := os.Rename(m.target, m.backup); err != nil {
				failures = append(failures, m.rel)
				continue
			}
			moved = append(moved, m)
		}
		if len(moved) == 0 {
			_ = intent.finish()
			return nil
		}
		moveRows := []string{}
		for _, m := range moved {
			moveRows = append(moveRows, m.row)
		}
		if err := c.appendTransactionLocked(txid, device, moveRows); err != nil {
			for _, m := range moved {
				_ = os.MkdirAll(filepath.Dir(m.target), 0o755)
				_ = os.Rename(m.backup, m.target)
			}
			_ = intent.finish()
			return err
		}
		_ = intent.markCommitted()
		if err := intent.finish(); err != nil {
			return err
		}
		done = len(moved)
		for _, m := range moved {
			pruneEmptyDirs(c.ShareRoot, m.rel)
		}
		return nil
	})
	return done, failures, err
}

func cmdRewindExecute(ctx *Context, args []string) error {
	if len(args) < 2 || len(args) > 3 {
		return fmt.Errorf("uso: --rewind-execute <unix> <device> [percorso]")
	}
	targetUnix, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || targetUnix <= 0 {
		return fmt.Errorf("timestamp non valido: %q", args[0])
	}
	device := args[1]
	if !tokenPattern.MatchString(device) {
		return fmt.Errorf("device non valido")
	}
	onlyPath := ""
	if len(args) == 3 {
		if onlyPath, err = rewindPathArg(args[2]); err != nil {
			return err
		}
	}
	if err := ctx.requireLease(device); err != nil {
		return mapLeaseError(err)
	}
	plan, err := ctx.computeRewindPlan(targetUnix, onlyPath)
	if err != nil {
		return err
	}
	store, err := ctx.chunkStore()
	if err != nil {
		return err
	}
	runTS := webRunTS()
	restored, failures := ctx.rewindExecuteRestores(device, runTS, plan.restores, store)
	deleted, deleteFailures, deleteErr := ctx.rewindExecuteDeletes(device, runTS, plan.deletes)
	failures = append(failures, deleteFailures...)
	fmt.Println("REWIND_DONE_V1")
	fmt.Printf("TARGET_TS=%d\n", targetUnix)
	fmt.Printf("RESTORED=%d\n", restored)
	fmt.Printf("DELETED=%d\n", deleted)
	fmt.Printf("FAILED=%d\n", len(failures))
	fmt.Printf("UNAVAILABLE=%d\n", len(plan.unavailable))
	for _, p := range failures {
		fmt.Printf("FAILED_PATH\t%s\n", encodeField(p))
	}
	if deleteErr != nil {
		return fmt.Errorf("rewind: eliminazioni non completate: %w", deleteErr)
	}
	if len(failures) > 0 {
		return fmt.Errorf("rewind completato con %d errori", len(failures))
	}
	return nil
}
