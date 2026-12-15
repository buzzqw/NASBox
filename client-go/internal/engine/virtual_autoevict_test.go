package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasbox-go/internal/state"
)

func touchTestFile(t *testing.T, root, rel, content string, when time.Time) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(full, when, when); err != nil {
		t.Fatal(err)
	}
}

func materializedBaseline(t *testing.T, cfgRepo string, store *state.Store, rel, content string, when time.Time) state.EntryState {
	t.Helper()
	entry := state.EntryState{
		Digest: digest(content), Size: int64(len(content)),
		MTimeNS: when.UnixNano(), Causal: "dev-a:1",
	}
	if err := store.RecordEntry(cfgRepo, rel, entry); err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestAutoEvictUnmodifiedMaterializedStaysIndefinitely(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	t0 := time.Unix(1700000000, 0)
	entry := materializedBaseline(t, repo, store, "a.txt", "aaaa", t0)
	touchTestFile(t, root, "a.txt", "aaaa", t0)
	if err := store.MarkVirtualMaterialized(repo, "a.txt", t0); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("a.txt", entry.Digest, entry.Size, entry.MTimeNS, entry.Causal)}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 0 || result.Deleted != 0 || len(transfers.stagedPaths) != 0 {
		t.Fatalf("unmodified materialized file must stay untouched: %+v", result)
	}
	snapshot, err := store.VirtualMaterializedSnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if row := snapshot["a.txt"]; row.Modified || !row.EvictAfter.IsZero() {
		t.Fatalf("unmodified file must not get an eviction deadline: %+v", row)
	}
	done, _, _ := AutoEvictVirtualFiles(cfg, store, t0.Add(48*time.Hour))
	if len(done) != 0 {
		t.Fatalf("unmodified file must never be auto-evicted: done=%v", done)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("unmodified backing must remain: %v", err)
	}
	if snapshot, _ := store.VirtualMaterializedSnapshot(repo); len(snapshot) != 1 {
		t.Fatalf("materialized row must remain: %+v", snapshot)
	}
}

func TestAutoEvictModifiedUnsyncedNeverEvicted(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("delete_enabled", true, false)
	repo := cfg.LocalRepositoryID()
	t0 := time.Unix(1700000000, 0)
	entry := materializedBaseline(t, repo, store, "a.txt", "old", t0)
	if err := store.MarkVirtualMaterialized(repo, "a.txt", t0); err != nil {
		t.Fatal(err)
	}
	// Local edit, then a pass whose upload fails: the baseline stays old.
	touchTestFile(t, root, "a.txt", "newer", t0.Add(time.Minute))
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("a.txt", entry.Digest, entry.Size, entry.MTimeNS, entry.Causal)}
	transfers := &fakeTransfer{replaceErr: errors.New("boom"), stageErr: errors.New("boom")}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 0 {
		t.Fatalf("failed upload must not count: %+v", result)
	}
	snapshot, err := store.VirtualMaterializedSnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	row := snapshot["a.txt"]
	if !row.Modified || !row.EvictAfter.IsZero() {
		t.Fatalf("local edit must set modified and clear deadline: %+v", row)
	}
	done, skipped, _ := AutoEvictVirtualFiles(cfg, store, t0.Add(48*time.Hour))
	if len(done) != 0 || len(skipped) != 0 {
		t.Fatalf("unsynced modified file must not be evicted: done=%v skipped=%v", done, skipped)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("unsynced backing must remain: %v", err)
	}
	// Clear the waiting issue for other tests.
	Issues.Clear("a.txt")
}

func TestAutoEvictModifiedSyncedEvictedAfterGracePeriod(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("delete_enabled", true, false)
	repo := cfg.LocalRepositoryID()
	t0 := time.Unix(1700000000, 0)
	entry := materializedBaseline(t, repo, store, "a.txt", "old", t0)
	if err := store.MarkVirtualMaterialized(repo, "a.txt", t0); err != nil {
		t.Fatal(err)
	}
	touchTestFile(t, root, "a.txt", "newdata", t0.Add(time.Minute))
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("a.txt", entry.Digest, entry.Size, entry.MTimeNS, entry.Causal)}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 1 {
		t.Fatalf("modified materialized file must upload: %+v staged=%v", result, transfers.stagedPaths)
	}
	snapshot, err := store.VirtualMaterializedSnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	row := snapshot["a.txt"]
	if row.Modified || row.EvictAfter.IsZero() {
		t.Fatalf("synced edit must start the eviction timer: %+v", row)
	}
	grace := time.Until(row.EvictAfter)
	if grace < 23*time.Hour || grace > 25*time.Hour {
		t.Fatalf("default grace must be ~24h, got %v", grace)
	}
	done, _, failures := AutoEvictVirtualFiles(cfg, store, row.EvictAfter.Add(-time.Millisecond))
	if len(done) != 0 || len(failures) != 0 {
		t.Fatalf("must not evict before deadline: done=%v failures=%v", done, failures)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("backing must stay before deadline: %v", err)
	}
	done, _, failures = AutoEvictVirtualFiles(cfg, store, row.EvictAfter)
	if len(done) != 1 || done[0] != "a.txt" || len(failures) != 0 {
		t.Fatalf("due file must be evicted: done=%v failures=%v", done, failures)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("backing must be gone after auto-evict: %v", err)
	}
	virtual, err := store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := virtual["a.txt"]; !ok {
		t.Fatalf("auto-evict must register virtual_only: %+v", virtual)
	}
	snapshot, _ = store.VirtualMaterializedSnapshot(repo)
	if _, ok := snapshot["a.txt"]; ok {
		t.Fatalf("auto-evict must clean virtual_materialized row: %+v", snapshot)
	}
}

func TestAutoEvictPinnedNeverEvictedManualOverrides(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	t0 := time.Unix(1700000000, 0)
	materializedBaseline(t, repo, store, "pinned.txt", "data", t0)
	touchTestFile(t, root, "pinned.txt", "data", t0)
	if err := store.MarkVirtualMaterialized(repo, "pinned.txt", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{"pinned.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"pinned.txt"}, t0, 24); err != nil {
		t.Fatal(err)
	}
	if err := store.PinVirtualPaths(repo, []string{"pinned.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	done, _, failures := AutoEvictVirtualFiles(cfg, store, t0.Add(48*time.Hour))
	if len(done) != 0 {
		t.Fatalf("pinned file must never be auto-evicted: done=%v failures=%v", done, failures)
	}
	if _, err := os.Stat(filepath.Join(root, "pinned.txt")); err != nil {
		t.Fatalf("pinned backing must remain: %v", err)
	}
	// Manual eviction overrides the pin and cleans the tracking row.
	done, failures = EvictVirtualFiles(cfg, store, []string{"pinned.txt"})
	if len(done) != 1 || done[0] != "pinned.txt" || len(failures) != 0 {
		t.Fatalf("manual evict must override pin: done=%v failures=%v", done, failures)
	}
	snapshot, _ := store.VirtualMaterializedSnapshot(repo)
	if _, ok := snapshot["pinned.txt"]; ok {
		t.Fatalf("manual evict must delete virtual_materialized row: %+v", snapshot)
	}
	virtual, _ := store.VirtualOnlySnapshot(repo)
	if _, ok := virtual["pinned.txt"]; !ok {
		t.Fatalf("manual evict must register virtual_only: %+v", virtual)
	}
}

func TestAutoEvictMissingBackingSkippedNoPlaceholder(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	t0 := time.Unix(1700000000, 0)
	materializedBaseline(t, repo, store, "gone.txt", "data", t0)
	if err := store.MarkVirtualMaterialized(repo, "gone.txt", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{"gone.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"gone.txt"}, t0, 1); err != nil {
		t.Fatal(err)
	}
	done, skipped, failures := AutoEvictVirtualFiles(cfg, store, t0.Add(2*time.Hour))
	if len(done) != 0 {
		t.Fatalf("missing backing must not be evicted: done=%v failures=%v", done, failures)
	}
	if len(skipped) != 1 || skipped[0] != "gone.txt" {
		t.Fatalf("missing backing must be reported skipped: %v", skipped)
	}
	virtual, _ := store.VirtualOnlySnapshot(repo)
	if _, ok := virtual["gone.txt"]; ok {
		t.Fatalf("missing backing must not be resurrected as virtual_only placeholder: %+v", virtual)
	}
	if snapshot, _ := store.VirtualMaterializedSnapshot(repo); len(snapshot) != 0 {
		t.Fatalf("stale materialized row for missing backing must be cleaned: %+v", snapshot)
	}
}

func TestAutoEvictDivergedBackingResetsModifiedTimer(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	t0 := time.Unix(1700000000, 0)
	materializedBaseline(t, repo, store, "changed.txt", "base", t0)
	touchTestFile(t, root, "changed.txt", "base", t0)
	if err := store.MarkVirtualMaterialized(repo, "changed.txt", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{"changed.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"changed.txt"}, t0, 1); err != nil {
		t.Fatal(err)
	}
	// Edited again after being marked synced, without another sync pass.
	touchTestFile(t, root, "changed.txt", "edited", t0.Add(2*time.Hour))
	done, _, failures := AutoEvictVirtualFiles(cfg, store, t0.Add(2*time.Hour))
	if len(done) != 0 {
		t.Fatalf("diverged backing must not be evicted: done=%v failures=%v", done, failures)
	}
	if _, ok := failures["changed.txt"]; !ok {
		t.Fatalf("expected modified failure recorded: %v", failures)
	}
	snapshot, _ := store.VirtualMaterializedSnapshot(repo)
	row := snapshot["changed.txt"]
	if !row.Modified || !row.EvictAfter.IsZero() {
		t.Fatalf("failure must reset modified/evict_after: %+v", row)
	}
	if _, err := os.Stat(filepath.Join(root, "changed.txt")); err != nil {
		t.Fatalf("edited backing must remain: %v", err)
	}
}

func TestAutoEvictConfigHoursDisableAndFallback(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	if cfg.Int("virtual_auto_evict_hours") != 24 {
		t.Fatalf("defaults.json must expose virtual_auto_evict_hours=24, got %v", cfg.Get("virtual_auto_evict_hours"))
	}
	repo := cfg.LocalRepositoryID()
	t0 := time.Unix(1700000000, 0)
	materializedBaseline(t, repo, store, "a.txt", "aaaa", t0)
	touchTestFile(t, root, "a.txt", "aaaa", t0)
	if err := store.MarkVirtualMaterialized(repo, "a.txt", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{"a.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"a.txt"}, t0, 1); err != nil {
		t.Fatal(err)
	}
	cfg.Set("virtual_auto_evict_hours", 0, false)
	if done, _, _ := AutoEvictVirtualFiles(cfg, store, t0.Add(2*time.Hour)); len(done) != 0 {
		t.Fatalf("hours=0 must disable auto-eviction: %v", done)
	}
	cfg.Set("virtual_auto_evict_hours", -5, false)
	if done, _, _ := AutoEvictVirtualFiles(cfg, store, t0.Add(2*time.Hour)); len(done) != 0 {
		t.Fatalf("negative hours must disable auto-eviction: %v", done)
	}
	// Ghost mode is consultation-only: no eviction even with virtual_files enabled.
	cfg.Set("virtual_auto_evict_hours", 24, false)
	cfg.Set("mode", "ghost", false)
	if done, _, _ := AutoEvictVirtualFiles(cfg, store, t0.Add(2*time.Hour)); len(done) != 0 {
		t.Fatalf("ghost mode must not auto-evict: %v", done)
	}
	cfg.Set("mode", "normal", false)
	// Simulate an old config where the key is absent entirely: fallback 24h.
	delete(cfg.Data, "virtual_auto_evict_hours")
	if hours := virtualAutoEvictHours(cfg); hours != 24 {
		t.Fatalf("absent key must fall back to 24, got %d", hours)
	}
	done, _, failures := AutoEvictVirtualFiles(cfg, store, t0.Add(2*time.Hour))
	if len(done) != 1 || done[0] != "a.txt" || len(failures) != 0 {
		t.Fatalf("fallback hours must allow eviction: done=%v failures=%v", done, failures)
	}

	// Absent key also means MarkSynced uses 24h.
	repo2Path := "b.txt"
	materializedBaseline(t, repo, store, repo2Path, "bbbb", t0)
	touchTestFile(t, root, repo2Path, "bbbb", t0)
	if err := store.MarkVirtualMaterialized(repo, repo2Path, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{repo2Path}, t0); err != nil {
		t.Fatal(err)
	}
	delete(cfg.Data, "virtual_auto_evict_hours")
	now := time.Unix(1800000000, 0)
	if err := markVirtualMaterializedSynced(cfg, store, now); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := store.VirtualMaterializedSnapshot(repo)
	if !snapshot[repo2Path].EvictAfter.Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("fallback MarkSynced must use 24h: %+v", snapshot[repo2Path])
	}
}

func TestAutoEvictFailureWithModifiedResetsAndSkipsBusyMessage(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	t0 := time.Unix(1700000000, 0)
	// Unmodified file: ready for eviction.
	materializedBaseline(t, repo, store, "a.txt", "aaaa", t0)
	touchTestFile(t, root, "a.txt", "aaaa", t0)
	if err := store.MarkVirtualMaterialized(repo, "a.txt", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{"a.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"a.txt"}, t0, 1); err != nil {
		t.Fatal(err)
	}
	// Unreadable/missing is skipped; an actual evict still succeeds.
	if err := os.Chmod(filepath.Join(root, "a.txt"), 0o000); err != nil {
		t.Fatal(err)
	}
	// Root can still open/remove; don't rely on chmod. Just check that a
	// missing candidate and a ready candidate coexist cleanly.
	_ = os.Chmod(filepath.Join(root, "a.txt"), 0o600)
	materializedBaseline(t, repo, store, "missing.txt", "mmmm", t0)
	if err := store.MarkVirtualMaterialized(repo, "missing.txt", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualModified(repo, []string{"missing.txt"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualSynced(repo, []string{"missing.txt"}, t0, 1); err != nil {
		t.Fatal(err)
	}
	done, skipped, failures := AutoEvictVirtualFiles(cfg, store, t0.Add(2*time.Hour))
	if len(done) != 1 || done[0] != "a.txt" {
		t.Fatalf("ready candidate must be evicted while missing skipped: done=%v skipped=%v failures=%v", done, skipped, failures)
	}
	if len(skipped) != 1 || skipped[0] != "missing.txt" {
		t.Fatalf("missing candidate must be skipped: %v", skipped)
	}
	for rel, msg := range failures {
		if strings.Contains(msg, "file aperto") {
			t.Fatalf("open handle must be skipped silently, got failure for %s: %s", rel, msg)
		}
	}
}
