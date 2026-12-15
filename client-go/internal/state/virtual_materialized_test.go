package state

import (
	"testing"
	"time"

	"nasbox-go/internal/config"
)

func openVirtualTestStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	store, err := Open(config.New(""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestVirtualMaterializedTableCreatedOnExistingDB(t *testing.T) {
	dbPath := testStatePath(t)
	raw := openRawStateDB(t, dbPath)
	if _, err := raw.Exec(`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO meta(key, value) VALUES('legacy-key', 'keep-me')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE entry (
		repository TEXT NOT NULL, path TEXT NOT NULL, digest TEXT,
		size INTEGER, mtime_ns INTEGER, synced_at REAL NOT NULL,
		PRIMARY KEY (repository, path)
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO entry(repository, path, digest, size, mtime_ns, synced_at)
		VALUES('repo1', 'legacy.txt', 'd', 1, 2, 3.5)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(config.New(""))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got, err := store.String("legacy-key"); err != nil || got != "keep-me" {
		t.Fatalf("legacy meta lost: %q %v", got, err)
	}
	entries, err := store.EntrySnapshot("repo1")
	if err != nil || entries["legacy.txt"].Digest != "d" {
		t.Fatalf("legacy entry lost: %+v %v", entries, err)
	}
	when := time.Unix(1700000000, 0)
	if err := store.MarkVirtualMaterialized("repo1", "a.txt", when); err != nil {
		t.Fatalf("new table unusable on existing DB: %v", err)
	}
	snapshot, err := store.VirtualMaterializedSnapshot("repo1")
	if err != nil || len(snapshot) != 1 {
		t.Fatalf("snapshot after mark: %+v %v", snapshot, err)
	}
}

func TestVirtualMaterializedMarkPreservesStateAndTouchIsMonotonic(t *testing.T) {
	store := openVirtualTestStore(t)
	repo := "repo1"
	t0 := time.Unix(1700000000, 0)
	t1 := t0.Add(time.Minute)
	t2 := t0.Add(2 * time.Minute)
	t3 := t0.Add(3 * time.Minute)
	t4 := t0.Add(4 * time.Minute)

	if err := store.MarkVirtualMaterialized(repo, "a.txt", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{"a.txt"}, t1); err != nil {
		t.Fatal(err)
	}
	if err := store.PinVirtualPaths(repo, []string{"."}, t1); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualMaterialized(repo, "a.txt", t3); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.VirtualMaterializedSnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	row, ok := snapshot["a.txt"]
	if !ok {
		t.Fatal("row missing")
	}
	if !row.Pinned || !row.Modified {
		t.Fatalf("mark must preserve pinned/modified: %+v", row)
	}
	if !row.MaterializedAt.Equal(t3) || !row.LastAccessAt.Equal(t3) {
		t.Fatalf("mark must update timestamps: %+v", row)
	}

	if err := store.TouchVirtualAccess(repo, "a.txt", t2); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if got := snapshot["a.txt"].LastAccessAt; !got.Equal(t3) {
		t.Fatalf("older touch must not move last_access_at backwards: %v", got)
	}
	if err := store.TouchVirtualAccess(repo, "a.txt", t4); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if got := snapshot["a.txt"].LastAccessAt; !got.Equal(t4) {
		t.Fatalf("newer touch must update last_access_at: %v", got)
	}
	if err := store.TouchVirtualAccess(repo, "missing.txt", t4); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if _, ok := snapshot["missing.txt"]; ok {
		t.Fatal("touch must not insert a row")
	}
}

func TestVirtualMaterializedPinningTargetsAndSyncedCandidates(t *testing.T) {
	store := openVirtualTestStore(t)
	repo := "repo1"
	t0 := time.Unix(1700000000, 0)
	for _, p := range []string{"dir/a", "dir/sub/b", "dir2/c", "other"} {
		if err := store.MarkVirtualMaterialized(repo, p, t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PinVirtualPaths(repo, []string{"dir"}, t0); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := store.VirtualMaterializedSnapshot(repo)
	if !snapshot["dir/a"].Pinned || !snapshot["dir/sub/b"].Pinned {
		t.Fatalf("folder pin must cover descendants: %+v", snapshot)
	}
	if snapshot["dir2/c"].Pinned || snapshot["other"].Pinned {
		t.Fatalf("folder pin must not cover siblings: %+v", snapshot)
	}
	if err := store.PinVirtualPaths(repo, []string{"."}, t0); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	for _, p := range []string{"dir/a", "dir/sub/b", "dir2/c", "other"} {
		if !snapshot[p].Pinned {
			t.Fatalf("%s must be pinned by '.': %+v", p, snapshot[p])
		}
	}
	// Exact path + unpin via SetVirtualPinned.
	if err := store.SetVirtualPinned(repo, []string{"other"}, nil, false, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.SetVirtualPinned(repo, []string{"dir/a", "dir2/c"}, nil, false, t0); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if snapshot["other"].Pinned || snapshot["dir/a"].Pinned || snapshot["dir2/c"].Pinned || !snapshot["dir/sub/b"].Pinned {
		t.Fatalf("exact unpin wrong: %+v", snapshot)
	}

	// Modified/synced lifecycle and candidate ordering.
	for _, p := range []string{"other", "dir2/c"} {
		if err := store.MarkVirtualModified(repo, []string{p}, t0); err != nil {
			t.Fatal(err)
		}
		snapshot, _ = store.VirtualMaterializedSnapshot(repo)
		if !snapshot[p].Modified || !snapshot[p].EvictAfter.IsZero() {
			t.Fatalf("%s must be modified without deadline: %+v", p, snapshot[p])
		}
	}
	if err := store.MarkVirtualSynced(repo, []string{"other"}, t0, 24); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"dir2/c"}, t0.Add(2*time.Hour), 12); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if snapshot["other"].Modified || !snapshot["other"].EvictAfter.Equal(t0.Add(24*time.Hour)) {
		t.Fatalf("other synced row: %+v", snapshot["other"])
	}
	if snapshot["dir2/c"].Modified || !snapshot["dir2/c"].EvictAfter.Equal(t0.Add(14*time.Hour)) {
		t.Fatalf("dir2/c synced row: %+v", snapshot["dir2/c"])
	}
	// dir/sub/b is pinned, so only other and dir2/c can be candidates.
	candidates, err := store.VirtualAutoEvictCandidates(repo, t0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 2 || candidates[0] != "dir2/c" || candidates[1] != "other" {
		t.Fatalf("candidates must be ordered by evict_after and exclude pinned: %v", candidates)
	}
	candidates, err = store.VirtualAutoEvictCandidates(repo, t0.Add(14*time.Hour-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 0 {
		t.Fatalf("not due yet: %v", candidates)
	}
	candidates, err = store.VirtualAutoEvictCandidates(repo, t0.Add(14*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0] != "dir2/c" {
		t.Fatalf("due boundary inclusive: %v", candidates)
	}

	// Pinned rows never become candidates even with a due deadline.
	if err := store.PinVirtualPaths(repo, []string{"dir2/c"}, t0); err != nil {
		t.Fatal(err)
	}
	candidates, _ = store.VirtualAutoEvictCandidates(repo, t0.Add(48*time.Hour))
	for _, p := range candidates {
		if p == "dir2/c" {
			t.Fatal("pinned row must not be a candidate")
		}
	}

	// hours <= 0 disables eviction for synced rows.
	if err := store.MarkVirtualModified(repo, []string{"dir/a"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"dir/a"}, t0, 0); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if snapshot["dir/a"].Modified || !snapshot["dir/a"].EvictAfter.IsZero() {
		t.Fatalf("hours=0 must clear modified and disable eviction: %+v", snapshot["dir/a"])
	}
}

func TestVirtualMaterializedCleanupAndPersistence(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	store, err := Open(config.New(""))
	if err != nil {
		t.Fatal(err)
	}
	repo := "repo1"
	t0 := time.Unix(1700000000, 0)
	for _, p := range []string{"forget.txt", "dir/a", "dir/sub/b", "dir2/c", "excluded/x"} {
		if err := store.MarkVirtualMaterialized(repo, p, t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordEntry(repo, "forget.txt", EntryState{Digest: "d", Size: 1, MTimeNS: 2}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetVirtualOnly(repo, "forget.txt", EntryState{Digest: "d"}); err != nil {
		t.Fatal(err)
	}
	if err := store.ForgetPaths(repo, []string{"forget.txt"}); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := store.VirtualMaterializedSnapshot(repo)
	if _, ok := snapshot["forget.txt"]; ok {
		t.Fatal("ForgetPaths must remove virtual_materialized rows")
	}
	if v, _ := store.VirtualOnlySnapshot(repo); len(v) != 0 {
		t.Fatalf("ForgetPaths must still remove virtual_only: %v", v)
	}

	if err := store.DeleteVirtualMaterialized(repo, "dir/a"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteVirtualMaterializedPaths(repo, []string{"dir/sub/b", "missing"}); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if _, ok := snapshot["dir/a"]; ok {
		t.Fatal("single delete failed")
	}
	if _, ok := snapshot["dir/sub/b"]; ok {
		t.Fatal("batch delete failed")
	}
	if err := store.DeleteVirtualMaterializedPrefix(repo, "dir"); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if len(snapshot) != 2 || snapshot["dir2/c"].Path == "" || snapshot["excluded/x"].Path == "" {
		t.Fatalf("prefix delete touched wrong rows: %+v", snapshot)
	}

	// Excluded-path pruning drops the row as well.
	if err := store.RecordEntry(repo, "excluded/x", EntryState{Digest: "d2", Size: 1, MTimeNS: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PruneExcluded(repo, func(p string) bool { return p == "excluded/x" }); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if _, ok := snapshot["excluded/x"]; ok {
		t.Fatal("PruneExcluded must remove virtual_materialized rows")
	}

	// Persistence across close/reopen.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(config.New(""))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	snapshot, err = store.VirtualMaterializedSnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if row, ok := snapshot["dir2/c"]; !ok || !row.MaterializedAt.Equal(t0) {
		t.Fatalf("row lost across reopen: %+v %v", snapshot, err)
	}
	if err := store.DeleteVirtualMaterializedPrefix(repo, "."); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if len(snapshot) != 0 {
		t.Fatalf("prefix '.' must clear all rows: %+v", snapshot)
	}
}

func TestVirtualRegistryAllowsDotDotSubstringNames(t *testing.T) {
	store := openVirtualTestStore(t)
	repo := "repo1"
	t0 := time.Unix(1700000000, 0)
	for _, p := range []string{"a..b.txt", "a..b.txt/child.txt", "other/a..b.txt"} {
		if err := store.MarkVirtualMaterialized(repo, p, t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PinVirtualPaths(repo, []string{"a..b.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := store.VirtualMaterializedSnapshot(repo)
	if !snapshot["a..b.txt"].Pinned || !snapshot["a..b.txt/child.txt"].Pinned {
		t.Fatalf("a..b.txt must match exact and descendants: %+v", snapshot)
	}
	if snapshot["other/a..b.txt"].Pinned {
		t.Fatalf("different folder must stay unpinned: %+v", snapshot)
	}
	if err := store.DeleteVirtualMaterializedPrefix(repo, "a..b.txt"); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if _, ok := snapshot["a..b.txt"]; ok {
		t.Fatalf("prefix delete failed for a..b.txt: %+v", snapshot)
	}
	if _, ok := snapshot["a..b.txt/child.txt"]; ok {
		t.Fatalf("prefix delete failed for child: %+v", snapshot)
	}
	if _, ok := snapshot["other/a..b.txt"]; !ok {
		t.Fatalf("prefix delete touched unrelated row: %+v", snapshot)
	}
	// ".." segments remain refused for target matching and prefix cleanup.
	if err := store.PinVirtualPaths(repo, []string{"../escape"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteVirtualMaterializedPrefix(repo, "../.."); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if _, ok := snapshot["other/a..b.txt"]; !ok {
		t.Fatalf("parent-component prefix must not clear rows: %+v", snapshot)
	}
}

func TestPruneTombstonesAlsoCleansVirtualOnly(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	store, err := Open(config.New(""))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := "repo1"
	root := t.TempDir()
	old := time.Now().Add(-200 * 24 * time.Hour)
	if err := store.RecordEntry(repo, "gone.txt", EntryState{MTimeNS: old.UnixNano(), Causal: "dev:1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetVirtualOnly(repo, "gone.txt", EntryState{Digest: "d"}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualMaterialized(repo, "gone.txt", old); err != nil {
		t.Fatal(err)
	}
	removed, err := store.PruneTombstones(repo, root, time.Time{})
	if err != nil || removed != 1 {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
	if virtual, _ := store.VirtualOnlySnapshot(repo); len(virtual) != 0 {
		t.Fatalf("virtual_only row must be pruned with tombstone: %+v", virtual)
	}
	if rows, _ := store.VirtualMaterializedSnapshot(repo); len(rows) != 0 {
		t.Fatalf("virtual_materialized row must be pruned with tombstone: %+v", rows)
	}
}
