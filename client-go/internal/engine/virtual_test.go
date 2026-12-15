package engine

import (
	"os"
	"path/filepath"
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
