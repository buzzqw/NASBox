package engine

import (
	"os"
	"path/filepath"
	"testing"

	"nasbox-go/internal/classify"
	"nasbox-go/internal/state"
)

// A fresh virtual install (empty backing tree, no baseline) must register the
// remote tree as placeholders, not download it.
func TestVirtualFreshInstallRegistersPlaceholdersWithoutDownload(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("delete_enabled", true, false)
	repo := cfg.LocalRepositoryID()
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("a.txt", digest("aaa"), 3, 1700000000000000000, "dev-a:1") +
		manifestLine("dir/b.txt", digest("bbbb"), 4, 1700000000000000000, "dev-a:2")}
	transfers := &fakeTransfer{}
	for pass := 0; pass < 2; pass++ {
		result, err := SyncOnce(cfg, store, nas, transfers)
		if err != nil {
			t.Fatal(err)
		}
		if result.Downloads != 0 || len(transfers.downloaded) != 0 || result.Uploaded != 0 || result.Deleted != 0 || len(nas.deleted) != 0 {
			t.Fatalf("pass %d: fresh virtual install must not transfer anything: %+v downloaded=%v deleted=%v",
				pass, result, transfers.downloaded, nas.deleted)
		}
	}
	virtual, err := store.VirtualOnlySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if virtual["a.txt"].Digest != digest("aaa") || virtual["dir/b.txt"].Causal != "dev-a:2" {
		t.Fatalf("remote files must be registered as placeholders: %+v", virtual)
	}
	entries, err := store.EntrySnapshot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if entries["dir/b.txt"].Digest != digest("bbbb") {
		t.Fatalf("placeholder baseline must match the remote: %+v", entries["dir/b.txt"])
	}
	if names, _ := os.ReadDir(root); len(names) != 0 {
		t.Fatalf("backing tree must stay empty, found %d entries", len(names))
	}
}

// Physical mode is unchanged: new remote files are downloaded.
func TestPhysicalModeStillDownloadsNewRemoteFiles(t *testing.T) {
	cfg, store, root := setupTest(t)
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("a.txt", digest("aaa"), 3, 1700000000000000000, "dev-a:1")}
	transfers := &fakeTransfer{onDownload: func(paths []string) {
		for _, path := range paths {
			_ = os.WriteFile(filepath.Join(root, path), []byte("aaa"), 0o600)
		}
	}}
	if _, err := SyncOnce(cfg, store, nas, transfers); err != nil {
		t.Fatal(err)
	}
	if len(transfers.downloaded) != 1 {
		t.Fatalf("physical mode must download new remote files: %v", transfers.downloaded)
	}
	virtual, err := store.VirtualOnlySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if len(virtual) != 0 {
		t.Fatalf("physical mode must not register placeholders: %+v", virtual)
	}
}

func TestRegisterNewRemotePlaceholdersSkipsKnownAndRealFiles(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	remote := func(d string) classify.RemoteState {
		return classify.RemoteState{Kind: "FILE", Digest: digest(d), Size: int64(len(d)), MTimeNS: 1700000000000000000, Causal: "dev-a:1"}
	}
	manifest := map[string]classify.RemoteState{
		"new.txt":     remote("new"),
		"known.txt":   remote("known"),
		"ondisk.txt":  remote("ondisk"),
		"scanned.txt": remote("scanned"),
		"folder":      {Kind: "DIR"},
	}
	// Known baseline, absent locally: a local deletion, left to the planner.
	entries := map[string]state.EntryState{"known.txt": {Digest: digest("known"), Size: 5}}
	// Present in the scan map: the real scan wins.
	local := map[string]localFile{"scanned.txt": {Digest: digest("other"), Size: 5}}
	// On disk but not scanned yet: never hidden behind a placeholder.
	if err := os.WriteFile(filepath.Join(root, "ondisk.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	synthesized, err := applyVirtualOnly(cfg, store, local, entries, manifest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !synthesized["new.txt"] || len(synthesized) != 1 {
		t.Fatalf("only new.txt must become a placeholder, got %v", synthesized)
	}
	if local["scanned.txt"].Digest != digest("other") {
		t.Fatal("a scanned local file must not be overwritten by a placeholder")
	}
	if _, ok := local["known.txt"]; ok {
		t.Fatal("a known path missing locally must stay a local deletion")
	}
	virtual, err := store.VirtualOnlySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if len(virtual) != 1 || virtual["new.txt"].Digest != digest("new") {
		t.Fatalf("registry must hold only new.txt: %+v", virtual)
	}
}

func TestRegisterNewRemotePlaceholdersSkipsGhostMode(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("virtual_files", true, false)
	cfg.Set("mode", "ghost", false)
	manifest := map[string]classify.RemoteState{
		"new.txt": {Kind: "FILE", Digest: digest("new"), Size: 3, Causal: "dev-a:1"},
	}
	synthesized, err := applyVirtualOnly(cfg, store, map[string]localFile{}, map[string]state.EntryState{}, manifest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(synthesized) != 0 {
		t.Fatalf("ghost mode must not register placeholders: %v", synthesized)
	}
}
