package engine

import (
	"os"
	"path/filepath"
	"testing"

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
