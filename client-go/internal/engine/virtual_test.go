package engine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"nasbox-go/internal/classify"
	"nasbox-go/internal/state"
)

// recordVirtualBaseline writes a correct-size baseline + registry row.
func recordVirtualBaseline(t *testing.T, cfgStore *state.Store, repo, path, digestValue string, size, mtimeNS int64, causalText string) {
	t.Helper()
	entry := state.EntryState{Digest: digestValue, Size: size, MTimeNS: mtimeNS, Causal: causalText}
	if err := cfgStore.RecordEntry(repo, path, entry); err != nil {
		t.Fatal(err)
	}
	if err := cfgStore.SetVirtualOnly(repo, path, entry); err != nil {
		t.Fatal(err)
	}
}

func TestVirtualOnlyUnchangedIsLeftAlone(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("delete_enabled", true, false)
	repo := cfg.LocalRepositoryID()
	recordVirtualBaseline(t, store, repo, "virt.txt", digest("same"), 4, 1700000000000000000, "dev-a:1")
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("virt.txt", digest("same"), 4, 1700000000000000000, "dev-a:1")}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Deleted != 0 || len(nas.deleted) != 0 {
		t.Fatalf("virtual-only file must not be deleted from the NAS: %+v deleted=%v", result, nas.deleted)
	}
	if result.Downloads != 0 || len(transfers.downloaded) != 0 {
		t.Fatalf("unchanged virtual-only file must not be downloaded: %+v", result)
	}
	if result.Uploaded != 0 {
		t.Fatalf("unchanged virtual-only file must not be uploaded: %+v", result)
	}
}

func TestVirtualOnlyRemoteChangeUpdatesPlaceholderWithoutDownload(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("delete_enabled", true, false)
	repo := cfg.LocalRepositoryID()
	recordVirtualBaseline(t, store, repo, "virt.txt", digest("old"), 3, 1700000000000000000, "dev-a:1")
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("virt.txt", digest("new"), 3, 1700000100000000000, "dev-a:2")}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Downloads != 0 || len(transfers.downloaded) != 0 || result.Uploaded != 0 || result.Deleted != 0 {
		t.Fatalf("remote change on a placeholder must be absorbed, got: %+v", result)
	}
	virtual, err := store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if virtual["virt.txt"].Digest != digest("new") || virtual["virt.txt"].Causal != "dev-a:2" {
		t.Fatalf("registry must follow the remote: %+v", virtual["virt.txt"])
	}
	entries, err := store.EntrySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if entries["virt.txt"].Digest != digest("new") {
		t.Fatalf("baseline must follow the remote: %+v", entries["virt.txt"])
	}
}

func TestVirtualOnlyMaterializedEditUploads(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("delete_enabled", true, false)
	repo := cfg.LocalRepositoryID()
	recordVirtualBaseline(t, store, repo, "virt.txt", digest("old"), 3, 1700000000000000000, "dev-a:1")
	// Materialized + locally edited: the real file wins over the registry.
	if err := os.WriteFile(filepath.Join(root, "virt.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("virt.txt", digest("old"), 3, 1700000000000000000, "dev-a:1")}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 1 {
		t.Fatalf("materialized edit must upload: %+v staged=%v", result, transfers.stagedPaths)
	}
	virtual, err := store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := virtual["virt.txt"]; ok {
		t.Fatal("registry row must be dropped once materialized")
	}
}

// Regression: an incremental scan can carry a just-evicted file in the
// local map for one pass (previous snapshot). That stale presence must
// NOT drop the registry row — otherwise the next pass reads the file as
// locally deleted and propagates the deletion to the NAS.
func TestApplyVirtualOnlyStaleCarryoverKeepsRegistry(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	recordVirtualBaseline(t, store, repo, "virt.txt", digest("same"), 4, 1700000000000000000, "dev-a:1")
	manifest := map[string]classify.RemoteState{
		"virt.txt": {Kind: "FILE", Digest: digest("same"), Size: 4, MTimeNS: 1700000000000000000, Causal: "dev-a:1"},
	}
	entries := map[string]state.EntryState{
		"virt.txt": {Digest: digest("same"), Size: 4, MTimeNS: 1700000000000000000, Causal: "dev-a:1"},
	}
	// Stale carryover: present in the scan map (with wrong meta), absent
	// on disk in the backing root.
	local := map[string]localFile{
		"virt.txt": {Digest: "stale", Size: 999, MTimeNS: 1},
	}
	if _, err := applyVirtualOnly(cfg, store, local, entries, manifest, nil); err != nil {
		t.Fatal(err)
	}
	virtual, err := store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := virtual["virt.txt"]; !ok {
		t.Fatal("registry row must survive a stale-carryover pass")
	}
	if local["virt.txt"].Digest != digest("same") || local["virt.txt"].Size != 4 {
		t.Fatalf("synthesized entry must overwrite the stale one: %+v", local["virt.txt"])
	}

	// Real backing file present: registry row is dropped, real scan wins.
	if err := os.WriteFile(filepath.Join(root, "virt.txt"), []byte("same"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Correct the mtime to the remote one like a fetched file would have.
	if _, err := applyVirtualOnly(cfg, store, local, entries, manifest, nil); err != nil {
		t.Fatal(err)
	}
	virtual, err = store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := virtual["virt.txt"]; ok {
		t.Fatal("registry row must be dropped once really materialized")
	}
}

func TestEvictVirtualFiles(t *testing.T) {
	cfg, store, root := setupTest(t)
	repo := cfg.LocalRepositoryID()
	mtime := int64(1700000000000000000)
	// a.txt: untouched materialized copy (size+mtime match the baseline).
	if err := store.RecordEntry(repo, "a.txt", state.EntryState{Digest: digest("aaaa"), Size: 4, MTimeNS: mtime, Causal: "dev-a:1"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("aaaa"), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Unix(0, mtime)
	if err := os.Chtimes(filepath.Join(root, "a.txt"), when, when); err != nil {
		t.Fatal(err)
	}
	// b.txt: locally modified since the baseline.
	if err := store.RecordEntry(repo, "b.txt", state.EntryState{Digest: digest("old"), Size: 3, MTimeNS: mtime, Causal: "dev-a:1"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("new!"), 0o600); err != nil {
		t.Fatal(err)
	}

	done, failures := EvictVirtualFiles(cfg, store, []string{"a.txt", "b.txt"})
	if len(done) != 1 || done[0] != "a.txt" {
		t.Fatalf("done=%v failures=%v", done, failures)
	}
	if _, ok := failures["b.txt"]; !ok {
		t.Fatalf("modified b.txt must be refused: %v", failures)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("a.txt backing must be gone, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); err != nil {
		t.Fatalf("b.txt backing must remain: %v", err)
	}
	virtual, err := store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := virtual["a.txt"]; !ok {
		t.Fatal("a.txt must be registered virtual-only")
	}
	if _, ok := virtual["b.txt"]; ok {
		t.Fatal("b.txt must not be registered")
	}
}

func TestVirtualOnlyUnlinkPropagatesDelete(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("delete_enabled", true, false)
	repo := cfg.LocalRepositoryID()
	recordVirtualBaseline(t, store, repo, "virt.txt", digest("same"), 4, 1700000000000000000, "dev-a:1")
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("virt.txt", digest("same"), 4, 1700000000000000000, "dev-a:1")}
	// FUSE unlink of a placeholder removes the registry row (mount hook);
	// the engine then sees a tracked file missing locally and propagates
	// the deletion under the usual guards.
	if err := store.DeleteVirtualOnly(repo, "virt.txt"); err != nil {
		t.Fatal(err)
	}
	result, err := SyncOnce(cfg, store, nas, &fakeTransfer{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Deleted != 1 || len(nas.deleted) != 1 {
		t.Fatalf("unlink must propagate exactly one deletion: %+v %v", result, nas.deleted)
	}
}

func TestEvictMissingMaterializedFileNotResurrected(t *testing.T) {
	cfg, store, root := setupTest(t)
	repo := cfg.LocalRepositoryID()
	mtime := int64(1700000000000000000)
	if err := store.RecordEntry(repo, "gone.txt", state.EntryState{Digest: digest("data"), Size: 4, MTimeNS: mtime, Causal: "dev-a:1"}); err != nil {
		t.Fatal(err)
	}
	done, failures := EvictVirtualFiles(cfg, store, []string{"gone.txt"})
	if len(done) != 0 {
		t.Fatalf("missing backing must not be reported as evicted: done=%v", done)
	}
	if failures["gone.txt"] != errBackingMissing.Error() {
		t.Fatalf("missing backing must report %q, got %q", errBackingMissing.Error(), failures["gone.txt"])
	}
	if _, err := os.Stat(filepath.Join(root, "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("missing backing must stay absent: %v", err)
	}
	virtual, err := store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := virtual["gone.txt"]; ok {
		t.Fatalf("missing backing must not be resurrected as virtual_only: %+v", virtual)
	}
}

func TestEvictAlreadyVirtualOnlyIsNoOpSuccess(t *testing.T) {
	cfg, store, root := setupTest(t)
	repo := cfg.LocalRepositoryID()
	mtime := int64(1700000000000000000)
	entry := state.EntryState{Digest: digest("data"), Size: 4, MTimeNS: mtime, Causal: "dev-a:1"}
	if err := store.RecordEntry(repo, "online.txt", entry); err != nil {
		t.Fatal(err)
	}
	if err := store.SetVirtualOnly(repo, "online.txt", entry); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualMaterialized(repo, "online.txt", time.Unix(0, mtime)); err != nil {
		t.Fatal(err)
	}
	done, failures := EvictVirtualFiles(cfg, store, []string{"online.txt"})
	if len(done) != 1 || done[0] != "online.txt" || len(failures) != 0 {
		t.Fatalf("already online-only must be a no-op success: done=%v failures=%v", done, failures)
	}
	if _, err := os.Stat(filepath.Join(root, "online.txt")); !os.IsNotExist(err) {
		t.Fatalf("online-only backing must stay absent: %v", err)
	}
	virtual, _ := store.VirtualOnlySnapshot(repo)
	if got, ok := virtual["online.txt"]; !ok || got != entry {
		t.Fatalf("existing placeholder must be preserved: %+v", virtual)
	}
	if snapshot, _ := store.VirtualMaterializedSnapshot(repo); len(snapshot) != 0 {
		t.Fatalf("stale materialized row must be cleaned on no-op evict: %+v", snapshot)
	}
}

func TestEvictNilGuards(t *testing.T) {
	if done, failures := EvictVirtualFiles(nil, nil, []string{"a.txt"}); len(done) != 0 || failures["a.txt"] == "" {
		t.Fatalf("nil cfg/store must fail cleanly: done=%v failures=%v", done, failures)
	}
}

func TestEvictAndExpandPathsWithDotDotSubstring(t *testing.T) {
	cfg, store, root := setupTest(t)
	repo := cfg.LocalRepositoryID()
	mtime := int64(1700000000000000000)
	for _, name := range []string{"a..b.txt", "report..pdf"} {
		if err := store.RecordEntry(repo, name, state.EntryState{Digest: digest(name), Size: int64(len(name)), MTimeNS: mtime, Causal: "dev-a:1"}); err != nil {
			t.Fatal(err)
		}
		backing := filepath.Join(root, name)
		if err := os.WriteFile(backing, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		when := time.Unix(0, mtime)
		if err := os.Chtimes(backing, when, when); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := store.EntrySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := ExpandEvictTargets(entries, []string{"a..b.txt"}); !reflect.DeepEqual(got, []string{"a..b.txt"}) {
		t.Fatalf("ExpandEvictTargets(a..b.txt) = %v", got)
	}
	if got := ExpandEvictTargets(entries, []string{"../escape"}); len(got) != 0 {
		t.Fatalf("parent traversal must still be refused: %v", got)
	}
	done, failures := EvictVirtualFiles(cfg, store, []string{"a..b.txt", "report..pdf"})
	if len(failures) != 0 || !reflect.DeepEqual(done, []string{"a..b.txt", "report..pdf"}) {
		t.Fatalf("dot-dot substring names must evict: done=%v failures=%v", done, failures)
	}
}

func TestPinVirtualFilesRecordsBaselineAndClearsPlaceholder(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	old := state.EntryState{Digest: digest("old"), Size: 3, MTimeNS: 1700000000000000000, Causal: "dev-a:9"}
	if err := store.RecordEntry(repo, "a.txt", old); err != nil {
		t.Fatal(err)
	}
	if err := store.SetVirtualOnly(repo, "a.txt", old); err != nil {
		t.Fatal(err)
	}
	when := time.Unix(1700000100, 123)
	backing := filepath.Join(root, "a.txt")
	if err := os.WriteFile(backing, []byte("newdata"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(backing, when, when); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1700000200, 0)
	pinned, failures := PinVirtualFiles(cfg, store, []string{"a.txt"}, now)
	if len(failures) != 0 || len(pinned) != 1 || pinned[0] != "a.txt" {
		t.Fatalf("pinned=%v failures=%v", pinned, failures)
	}
	entries, err := store.EntrySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	got := entries["a.txt"]
	if got.Digest != digest("newdata") || got.Size != 7 || got.MTimeNS != when.UnixNano() {
		t.Fatalf("baseline must match downloaded backing: %+v", got)
	}
	if got.Causal != old.Causal {
		t.Fatalf("existing causal must be preserved: %q want %q", got.Causal, old.Causal)
	}
	virtual, _ := store.VirtualOnlySnapshot(repo)
	if _, ok := virtual["a.txt"]; ok {
		t.Fatalf("pinned file must leave virtual_only: %+v", virtual)
	}
	rows, _ := store.VirtualMaterializedSnapshot(repo)
	if row, ok := rows["a.txt"]; !ok || !row.Pinned {
		t.Fatalf("pinned materialized row missing: %+v", rows)
	}

	// Missing backing fails without clearing virtual_only or baseline.
	if err := store.RecordEntry(repo, "missing.txt", old); err != nil {
		t.Fatal(err)
	}
	if err := store.SetVirtualOnly(repo, "missing.txt", old); err != nil {
		t.Fatal(err)
	}
	pinned, failures = PinVirtualFiles(cfg, store, []string{"missing.txt"}, now)
	if len(pinned) != 0 || failures["missing.txt"] == "" {
		t.Fatalf("missing backing must fail: pinned=%v failures=%v", pinned, failures)
	}
	virtual, _ = store.VirtualOnlySnapshot(repo)
	if _, ok := virtual["missing.txt"]; !ok {
		t.Fatalf("failed pin must keep virtual_only: %+v", virtual)
	}
	entries, _ = store.EntrySnapshot(repo)
	if entries["missing.txt"].Digest != old.Digest {
		t.Fatalf("failed pin must not change baseline: %+v", entries["missing.txt"])
	}
}

func TestPinVirtualFilesWaitsForVirtualPassLock(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	if err := store.RecordEntry(repo, "a.txt", state.EntryState{Digest: digest("aaaa"), Size: 4, MTimeNS: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetVirtualOnly(repo, "a.txt", state.EntryState{Digest: digest("aaaa"), Size: 4, MTimeNS: 1}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("aaaa"), 0o600); err != nil {
		t.Fatal(err)
	}
	virtualPassMu.Lock()
	result := make(chan map[string]string, 1)
	go func() {
		_, failures := PinVirtualFiles(cfg, store, []string{"a.txt"}, time.Now())
		result <- failures
	}()
	select {
	case failures := <-result:
		virtualPassMu.Unlock()
		t.Fatalf("PinVirtualFiles must wait for virtualPassMu, returned early: %v", failures)
	case <-time.After(100 * time.Millisecond):
	}
	virtualPassMu.Unlock()
	select {
	case failures := <-result:
		if len(failures) != 0 {
			t.Fatalf("pin after unlock failed: %v", failures)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PinVirtualFiles did not complete after unlock")
	}
}

func TestPinTargetsRootExpandsLiveFilesAndSkipsLocal(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	old := state.EntryState{Digest: digest("old"), Size: 3, MTimeNS: 1700000000000000000, Causal: "dev-a:3"}
	for _, rel := range []string{"a.txt", "dir/b.txt"} {
		if err := store.RecordEntry(repo, rel, old); err != nil {
			t.Fatal(err)
		}
		if err := store.SetVirtualOnly(repo, rel, old); err != nil {
			t.Fatal(err)
		}
	}
	// dir/b.txt is already materialized locally and must not be downloaded.
	localB := filepath.Join(root, "dir", "b.txt")
	if err := os.MkdirAll(filepath.Dir(localB), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localB, []byte("bbbb"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls []string
	download := func(rel string) error {
		calls = append(calls, rel)
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, []byte("newa"), 0o600)
	}
	done, failures := PinTargets(cfg, store, []string{"."}, download, time.Now())
	if len(failures) != 0 || len(done) != 1 || done[0] != "." {
		t.Fatalf("done=%v failures=%v", done, failures)
	}
	if !reflect.DeepEqual(calls, []string{"a.txt"}) {
		t.Fatalf("root pin must download only missing files: calls=%v", calls)
	}
	entries, _ := store.EntrySnapshot(repo)
	if entries["a.txt"].Digest != digest("newa") || entries["a.txt"].Causal != old.Causal {
		t.Fatalf("a.txt baseline wrong: %+v", entries["a.txt"])
	}
	if entries["dir/b.txt"].Digest != digest("bbbb") {
		t.Fatalf("dir/b.txt baseline must match local backing: %+v", entries["dir/b.txt"])
	}
	virtual, _ := store.VirtualOnlySnapshot(repo)
	if len(virtual) != 0 {
		t.Fatalf("all pinned files must clear virtual_only: %+v", virtual)
	}
	rows, _ := store.VirtualMaterializedSnapshot(repo)
	for _, rel := range []string{"a.txt", "dir/b.txt"} {
		if row, ok := rows[rel]; !ok || !row.Pinned {
			t.Fatalf("%s row must be pinned: %+v", rel, rows)
		}
	}
}

// Regression: a file materialized by the mount after the local scan snapshot
// was taken (and after OnMaterialized dropped its virtual-only row) must not
// be planned as a local deletion. applyVirtualOnly sees the regular backing
// file and fingerprints it back into the local map.
func TestApplyVirtualOnlyRecoversConcurrentMaterialization(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("delete_enabled", true, false)
	repo := cfg.LocalRepositoryID()
	when := time.Unix(1700000000, 0)
	entry := state.EntryState{Digest: digest("data"), Size: 4, MTimeNS: when.UnixNano(), Causal: "dev-a:1"}
	if err := store.RecordEntry(repo, "virt.txt", entry); err != nil {
		t.Fatal(err)
	}
	// OnMaterialized removed the virtual_only row and marked it materialized
	// while the scan snapshot did not contain it yet.
	if err := store.MarkVirtualMaterialized(repo, "virt.txt", when); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "virt.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(root, "virt.txt"), when, when); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]classify.RemoteState{
		"virt.txt": {Kind: "FILE", Digest: entry.Digest, Size: 4, MTimeNS: entry.MTimeNS, Causal: entry.Causal},
	}
	entries := map[string]state.EntryState{"virt.txt": entry}
	local := map[string]localFile{} // stale scan taken before materialization
	if _, err := applyVirtualOnly(cfg, store, local, entries, manifest, nil); err != nil {
		t.Fatal(err)
	}
	got, ok := local["virt.txt"]
	if !ok || got.Digest != entry.Digest || got.Size != 4 || got.MTimeNS != entry.MTimeNS {
		t.Fatalf("materialized backing file must be recovered into local scan: %+v", local)
	}
	// And a full pass over the same state never deletes or re-uploads it.
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("virt.txt", entry.Digest, entry.Size, entry.MTimeNS, entry.Causal)}
	result, err := SyncOnce(cfg, store, nas, &fakeTransfer{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Deleted != 0 || result.Uploaded != 0 || len(nas.deleted) != 0 {
		t.Fatalf("materialized file must stay untouched on the NAS: %+v deleted=%v", result, nas.deleted)
	}
}

// Regression: with an incremental snapshot missing the freshly materialized
// file, the unchanged baseline metadata must be absorbed instead of forcing
// a complete walk (which kept CPU pinned while files were fetched).
func TestIncrementalScanAbsorbsUnchangedMaterializedFile(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	when := time.Unix(1700000000, 0)
	entry := state.EntryState{Digest: digest("data"), Size: 4, MTimeNS: when.UnixNano(), Causal: "dev-a:1"}
	if err := store.RecordEntry(repo, "virt.txt", entry); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "virt.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(root, "virt.txt"), when, when); err != nil {
		t.Fatal(err)
	}
	previous := &LocalSnapshot{
		files: map[string]localFile{}, FullAt: time.Now(), Complete: true,
	}
	entries := map[string]state.EntryState{"virt.txt": entry}
	manifest := map[string]classify.RemoteState{
		"virt.txt": {Kind: "FILE", Digest: entry.Digest, Size: 4, MTimeNS: entry.MTimeNS, Causal: entry.Causal},
	}
	files, _, mode, err := localScan(cfg, nil,
		&ScanScope{Previous: previous}, entries, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "completa" {
		t.Fatal("unchanged materialized file must not force a complete scan")
	}
	if got, ok := files["virt.txt"]; !ok || got.Digest != entry.Digest {
		t.Fatalf("materialized file must be absorbed with its baseline: %+v", files)
	}
}

func TestRecordMaterializedBaselineMissingFile(t *testing.T) {
	cfg, store, _ := setupTest(t)
	if _, err := RecordMaterializedBaseline(cfg, store, "missing.txt"); !errors.Is(err, errBackingMissing) {
		t.Fatalf("missing backing must wrap errBackingMissing, got %v", err)
	}
}

func TestDetectMaterializedCleansStaleMissingBackingRows(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	when := time.Unix(1700000000, 0)
	entry := state.EntryState{Digest: digest("data"), Size: 4, MTimeNS: when.UnixNano(), Causal: "dev-a:1"}
	for _, rel := range []string{"gone.txt", "online.txt"} {
		if err := store.RecordEntry(repo, rel, entry); err != nil {
			t.Fatal(err)
		}
		if err := store.MarkVirtualMaterialized(repo, rel, when); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetVirtualOnly(repo, "online.txt", entry); err != nil {
		t.Fatal(err)
	}
	entries, _ := store.EntrySnapshot(repo)
	if err := detectVirtualMaterializedModifications(cfg, store, entries); err != nil {
		t.Fatal(err)
	}
	rows, _ := store.VirtualMaterializedSnapshot(repo)
	if len(rows) != 0 {
		t.Fatalf("stale rows for missing backing must be deleted: %+v", rows)
	}
	virtual, _ := store.VirtualOnlySnapshot(repo)
	if _, ok := virtual["online.txt"]; !ok {
		t.Fatalf("placeholder registry must not be touched by row cleanup: %+v", virtual)
	}
}
