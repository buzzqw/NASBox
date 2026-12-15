package serverd

import (
	"os"
	"path/filepath"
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
	plan, err := ctx.computeRewindPlan(500)
	if err != nil {
		t.Fatal(err)
	}
	if plan.keepCommits != 0 || len(plan.restores) != 1 || plan.restores[0].row.digest != digestA || len(plan.deletes) != 0 {
		t.Fatalf("plan@500: %+v restores=%+v deletes=%+v", plan, plan.restores, plan.deletes)
	}
	// After the commit: current state, nothing to do.
	plan, err = ctx.computeRewindPlan(2500)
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
	plan, err := ctx.computeRewindPlan(500)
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
	plan, err := ctx.computeRewindPlan(500)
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

	plan, err := ctx.computeRewindPlan(500)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restores) != 0 || len(plan.deletes) != 1 || plan.deletes[0].encPath != "b.txt" {
		t.Fatalf("plan@500 must delete only b.txt: restores=%+v deletes=%+v", plan.restores, plan.deletes)
	}
	plan, err = ctx.computeRewindPlan(2500)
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

func TestRewindExecuteWithoutLeaseRefused(t *testing.T) {
	ctx, _, _, _ := setupRewindRepo(t)
	if err := cmdRewindExecute(ctx, []string{"500", "dev"}); err == nil {
		t.Fatal("execute without the NAS lease must be refused")
	}
}
