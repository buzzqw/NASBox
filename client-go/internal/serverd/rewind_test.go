package serverd

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// setupRewindRepo: base manifest has a.txt+b.txt; journal tx1 (ts 1000)
// deletes a.txt. Current disk has only b.txt. Chunk metas exist for both.
func setupRewindRepo(t *testing.T) (*Context, string, string, string) {
	t.Helper()
	ctx, share := newTestContext(t)
	store, err := ctx.chunkStore()
	if err != nil {
		t.Fatal(err)
	}
	storeContent := func(name, content string) string {
		tmp := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		digest, _, chunks, err := store.StoreFile(tmp, 1024*1024)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.SaveFileMeta(digest, chunks); err != nil {
			t.Fatal(err)
		}
		return digest
	}
	digestA := storeContent("a.txt", "vecchio")
	digestB := storeContent("b.txt", "bee")
	p := ctx.paths()
	manifest := "NASBOX_MANIFEST_V1\n" +
		"a.txt\t" + digestA + "\t7\t1700000000000000000\tdev\t900\n" +
		"b.txt\t" + digestB + "\t3\t1700000000000000000\tdev\t900\n"
	if err := os.WriteFile(p.Manifest, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	journal := "NASBOX_JOURNAL_V1\n" +
		"BEGIN\ttx1\n" +
		"DELETE\ta.txt\t\t0\t0\tdev\t1000\n" +
		"COMMIT\ttx1\n"
	if err := os.WriteFile(p.Journal, []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "b.txt"), []byte("bee"), 0o600); err != nil {
		t.Fatal(err)
	}
	return ctx, share, digestA, digestB
}

func TestRewindPlanComputesDiffs(t *testing.T) {
	ctx, _, digestA, _ := setupRewindRepo(t)

	// Before the delete commit: a.txt comes back, b.txt stays.
	plan, err := ctx.computeRewindPlan(500, "")
	if err != nil {
		t.Fatal(err)
	}
	if plan.keepCommits != 0 || len(plan.restores) != 1 || plan.restores[0].row.digest != digestA || len(plan.deletes) != 0 {
		t.Fatalf("plan@500: %+v restores=%+v deletes=%+v", plan, plan.restores, plan.deletes)
	}
	// After the commit: current state, nothing to do.
	plan, err = ctx.computeRewindPlan(2500, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restores) != 0 || len(plan.deletes) != 0 {
		t.Fatalf("plan@2500 must be empty: restores=%+v deletes=%+v", plan.restores, plan.deletes)
	}
}

func TestRewindPlanUnavailableWithoutChunkMeta(t *testing.T) {
	ctx, share := newTestContext(t)
	p := ctx.paths()
	// Base has c.txt with a digest that has no chunk meta in the store.
	manifest := "NASBOX_MANIFEST_V1\n" +
		"c.txt\tcccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc\t5\t1700000000000000000\tdev\t900\n"
	if err := os.WriteFile(p.Manifest, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	journal := "NASBOX_JOURNAL_V1\nBEGIN\ttx1\nDELETE\tc.txt\t\t0\t0\tdev\t1000\nCOMMIT\ttx1\n"
	if err := os.WriteFile(p.Journal, []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = share
	plan, err := ctx.computeRewindPlan(500, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restores) != 0 || len(plan.unavailable) != 1 || plan.unavailable[0].encPath != "c.txt" {
		t.Fatalf("missing meta must be unavailable, not restorable: %+v", plan)
	}
}

func TestRewindExecuteRestoresAndDeletes(t *testing.T) {
	ctx, share, _, _ := setupRewindRepo(t)
	p := ctx.paths()
	// Hold the transfer lease as device "dev" (same trick as production:
	// flock held by someone + owner file naming this device).
	lockFile, err := os.OpenFile(p.Lock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
	if err := ctx.writeOwner("dev", "test", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := cmdRewindExecute(ctx, []string{"500", "dev"}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(share, "a.txt"))
	if err != nil || string(content) != "vecchio" {
		t.Fatalf("a.txt restored: %q err=%v", content, err)
	}
	// b.txt is part of the target state at ts 500 (it is in the base
	// manifest), so it must still be there, untouched.
	content, err = os.ReadFile(filepath.Join(share, "b.txt"))
	if err != nil || string(content) != "bee" {
		t.Fatalf("b.txt must survive the rewind: %q err=%v", content, err)
	}
	// The manifest after rewind matches the target state.
	plan, err := ctx.computeRewindPlan(500, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restores) != 0 || len(plan.deletes) != 0 {
		t.Fatalf("after execute the plan at the same date must be empty: %+v", plan)
	}
}

func TestRewindPlanDeletesFilesAbsentFromTarget(t *testing.T) {
	ctx, share := newTestContext(t)
	store, err := ctx.chunkStore()
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(t.TempDir(), "b.txt")
	if err := os.WriteFile(tmp, []byte("bee"), 0o600); err != nil {
		t.Fatal(err)
	}
	digestB, _, chunks, err := store.StoreFile(tmp, 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveFileMeta(digestB, chunks); err != nil {
		t.Fatal(err)
	}
	p := ctx.paths()
	// Base manifest has only a.txt; journal tx1 (ts 1000) PUTs b.txt.
	if err := os.WriteFile(p.Manifest, []byte("NASBOX_MANIFEST_V1\na.txt\t"+digestB+"\t3\t1700000000000000000\tdev\t900\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	journal := "NASBOX_JOURNAL_V1\nBEGIN\ttx1\nPUT\tb.txt\t" + digestB + "\t3\t1700000000000000000\tdev\t1000\nCOMMIT\ttx1\n"
	if err := os.WriteFile(p.Journal, []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(share, "b.txt"), []byte("bee"), 0o600)

	plan, err := ctx.computeRewindPlan(500, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restores) != 0 || len(plan.deletes) != 1 || plan.deletes[0].encPath != "b.txt" {
		t.Fatalf("plan@500 must delete only b.txt: restores=%+v deletes=%+v", plan.restores, plan.deletes)
	}
	plan, err = ctx.computeRewindPlan(2500, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.deletes) != 0 {
		t.Fatalf("plan@2500 must keep b.txt: %+v", plan.deletes)
	}

	// Execute the @500 rewind under a held lease: b.txt goes to trash.
	lockFile, err := os.OpenFile(p.Lock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
	if err := ctx.writeOwner("dev", "test", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := cmdRewindExecute(ctx, []string{"500", "dev"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(share, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("b.txt must be deleted by the rewind, stat err=%v", err)
	}
}

func TestRewindPlanPathFilter(t *testing.T) {
	ctx, _, digestA, _ := setupRewindRepo(t)
	// Whole-tree at 500 would restore a.txt; filtered to b.txt nothing moves.
	plan, err := ctx.computeRewindPlan(500, "b.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restores) != 0 || len(plan.deletes) != 0 {
		t.Fatalf("filter b.txt must be empty: %+v", plan)
	}
	plan, err = ctx.computeRewindPlan(500, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restores) != 1 || plan.restores[0].row.digest != digestA || plan.path != "a.txt" {
		t.Fatalf("filter a.txt: %+v", plan)
	}
}

func TestRewindPathArg(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{".", "", false},
		{"a.txt", "a.txt", false},
		{"dir/sub/a.txt", "dir/sub/a.txt", false},
		// Leading/trailing slashes are trimmed before validation.
		{"/a.txt", "a.txt", false},
		{"/dir/a.txt/", "dir/a.txt", false},
		{"../x", "", true},
		{"dir/../x", "", true},
		{"/", "", true},
		{"dir//a.txt", "", true},
		{".sync-trash/x", "", true},
		{".sync-trash", "", true},
		{"dir/.nasbox-root", "", true},
	}
	for _, tc := range cases {
		got, err := rewindPathArg(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("rewindPathArg(%q) = %q, want error", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("rewindPathArg(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestRewindPlanFolderSubtreeFilter(t *testing.T) {
	ctx, _ := newTestContext(t)
	store, err := ctx.chunkStore()
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(tmp, []byte("vecchio"), 0o600); err != nil {
		t.Fatal(err)
	}
	digestA, _, chunks, err := store.StoreFile(tmp, 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveFileMeta(digestA, chunks); err != nil {
		t.Fatal(err)
	}
	p := ctx.paths()
	manifest := "NASBOX_MANIFEST_V1\n" +
		"dir/a.txt\t" + digestA + "\t7\t1700000000000000000\tdev\t900\n" +
		"dir/b.txt\t" + digestA + "\t7\t1700000000000000000\tdev\t900\n" +
		"dir2/c.txt\t" + digestA + "\t7\t1700000000000000000\tdev\t900\n" +
		"other.txt\t" + digestA + "\t7\t1700000000000000000\tdev\t900\n"
	if err := os.WriteFile(p.Manifest, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	journal := "NASBOX_JOURNAL_V1\n" +
		"BEGIN\ttx1\n" +
		"DELETE\tdir/a.txt\t\t0\t0\tdev\t1000\n" +
		"DELETE\tdir2/c.txt\t\t0\t0\tdev\t1000\n" +
		"DELETE\tother.txt\t\t0\t0\tdev\t1000\n" +
		"COMMIT\ttx1\n"
	if err := os.WriteFile(p.Journal, []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	// Whole tree would restore all three; the "dir" subtree filter must
	// restore only dir/a.txt (and not the dir2 prefix look-alike).
	plan, err := ctx.computeRewindPlan(500, "dir")
	if err != nil {
		t.Fatal(err)
	}
	if plan.path != "dir" || len(plan.restores) != 1 || plan.restores[0].encPath != "dir/a.txt" || len(plan.deletes) != 0 {
		t.Fatalf("filter dir: path=%q restores=%+v deletes=%+v", plan.path, plan.restores, plan.deletes)
	}
}

func runRewindDatesCapturing(t *testing.T, ctx *Context, args []string) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = writer
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(reader)
		done <- string(data)
	}()
	runErr := cmdRewindDates(ctx, args)
	_ = writer.Close()
	os.Stdout = old
	out := <-done
	if runErr != nil {
		t.Fatalf("cmdRewindDates(%v): %v (output %q)", args, runErr, out)
	}
	return out
}

func parseRewindDatesOutput(t *testing.T, out string) (dates [][3]int64, total int) {
	t.Helper()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) == 0 || lines[0] != "REWIND_DATES_V1" {
		t.Fatalf("missing REWIND_DATES_V1 header: %q", out)
	}
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "TOTAL_COMMITS=") {
			total, _ = strconv.Atoi(strings.TrimPrefix(line, "TOTAL_COMMITS="))
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 || f[0] != "DATE" {
			t.Fatalf("unexpected line %q in %q", line, out)
		}
		var row [3]int64
		for i := 1; i < 4; i++ {
			v, err := strconv.ParseInt(f[i], 10, 64)
			if err != nil {
				t.Fatalf("bad DATE field %q: %v", line, err)
			}
			row[i-1] = v
		}
		dates = append(dates, row)
	}
	return dates, total
}

func TestRewindDatesWholeTreeAndPath(t *testing.T) {
	// Fixture (setupRewindRepo): journal tx1 (commit 1, ts 1000) DELETE a.txt;
	// base manifest rows are at ts 900 but are not journal commits.
	ctx, _, _, digestB := setupRewindRepo(t)
	p := ctx.paths()
	// Extend the fixture journal: tx2 (commit 2, ts 1500) PUT b.txt,
	// tx3 (commit 3, ts 2500) DELETE b.txt, tx4 (commit 4, ts 2500)
	// DELETE a.txt — tx3/tx4 share ts 2500 to exercise dedupe (summed
	// touched, latest commit index kept).
	f, err := os.OpenFile(p.Journal, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	extra := "BEGIN\ttx2\n" +
		"PUT\tb.txt\t" + digestB + "\t3\t1700000000000000000\tdev\t1500\n" +
		"COMMIT\ttx2\n" +
		"BEGIN\ttx3\n" +
		"DELETE\tb.txt\t\t0\t0\tdev\t2500\n" +
		"COMMIT\ttx3\n" +
		"BEGIN\ttx4\n" +
		"DELETE\ta.txt\t\t0\t0\tdev\t2500\n" +
		"COMMIT\ttx4\n"
	if _, err := f.WriteString(extra); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// Whole tree: newest first, ts 2500 deduped (commit 4, touched 2).
	out := runRewindDatesCapturing(t, ctx, nil)
	dates, total := parseRewindDatesOutput(t, out)
	wantWhole := [][3]int64{{2500, 4, 2}, {1500, 2, 1}, {1000, 1, 1}}
	if total != 4 {
		t.Fatalf("TOTAL_COMMITS=%d, want 4 (output %q)", total, out)
	}
	if len(dates) != len(wantWhole) {
		t.Fatalf("whole-tree dates=%v, want %v (output %q)", dates, wantWhole, out)
	}
	for i := range wantWhole {
		if dates[i] != wantWhole[i] {
			t.Fatalf("whole-tree dates=%v, want %v (output %q)", dates, wantWhole, out)
		}
		if i > 0 && dates[i-1][0] <= dates[i][0] {
			t.Fatalf("dates not strictly newest-first: %v", dates)
		}
	}

	// Path filter a.txt: only commits 1 (ts 1000) and 4 (ts 2500).
	out = runRewindDatesCapturing(t, ctx, []string{"a.txt"})
	dates, total = parseRewindDatesOutput(t, out)
	wantA := [][3]int64{{2500, 4, 1}, {1000, 1, 1}}
	if total != 4 || len(dates) != len(wantA) {
		t.Fatalf("filter a.txt dates=%v total=%d, want %v total=4 (output %q)", dates, total, wantA, out)
	}
	for i := range wantA {
		if dates[i] != wantA[i] {
			t.Fatalf("filter a.txt dates=%v, want %v", dates, wantA)
		}
	}

	// Path filter b.txt: only commits 2 (ts 1500) and 3 (ts 2500); the
	// deduped commit index stays 3 (not 4, which touches only a.txt).
	out = runRewindDatesCapturing(t, ctx, []string{"b.txt"})
	dates, _ = parseRewindDatesOutput(t, out)
	wantB := [][3]int64{{2500, 3, 1}, {1500, 2, 1}}
	if len(dates) != len(wantB) {
		t.Fatalf("filter b.txt dates=%v, want %v (output %q)", dates, wantB, out)
	}
	for i := range wantB {
		if dates[i] != wantB[i] {
			t.Fatalf("filter b.txt dates=%v, want %v", dates, wantB)
		}
	}

	// A path never touched yields no dates (but still a valid header).
	out = runRewindDatesCapturing(t, ctx, []string{"never.txt"})
	dates, total = parseRewindDatesOutput(t, out)
	if len(dates) != 0 || total != 4 {
		t.Fatalf("filter never.txt dates=%v total=%d, want none/4 (output %q)", dates, total, out)
	}

	// Argument validation: at most one path, validated like plan/execute.
	if err := cmdRewindDates(ctx, []string{"a.txt", "b.txt"}); err == nil {
		t.Fatal("two args must be rejected")
	}
	if err := cmdRewindDates(ctx, []string{"../x"}); err == nil {
		t.Fatal("invalid path must be rejected")
	}
	// "." means whole tree.
	out = runRewindDatesCapturing(t, ctx, []string{"."})
	dates, _ = parseRewindDatesOutput(t, out)
	if len(dates) != len(wantWhole) {
		t.Fatalf("filter . dates=%v, want whole tree %v", dates, wantWhole)
	}
}

func TestRewindExecuteWithoutLeaseRefused(t *testing.T) {
	ctx, _, _, _ := setupRewindRepo(t)
	if err := cmdRewindExecute(ctx, []string{"500", "dev"}); err == nil {
		t.Fatal("execute without the NAS lease must be refused")
	}
}
