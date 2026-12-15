package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"nasbox-go/internal/causal"
	"nasbox-go/internal/classify"
	"nasbox-go/internal/config"
	"nasbox-go/internal/remote"
	"nasbox-go/internal/state"
)

type fakeNAS struct {
	mu             sync.Mutex
	config         map[string]string
	manifest       string
	delta          string
	revision       int
	deleted        []remote.CheckedRequest
	renames        [][2]string
	journalAppends int
	manifestCalls  int
	journalCalls   int
	callOrder      []string
}

func (f *fakeNAS) PrintConfig() (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.config, nil
}
func (f *fakeNAS) ManifestExport(since string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.manifestCalls++
	f.callOrder = append(f.callOrder, "manifest:"+since)
	if since != "" && f.delta != "" {
		return []byte(f.delta), nil
	}
	return []byte(f.manifest), nil
}
func (f *fakeNAS) JournalStatus() (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.journalCalls++
	f.callOrder = append(f.callOrder, "journal")
	revision := f.revision
	if revision == 0 {
		revision = 1
	}
	return map[string]string{"MANIFEST_REVISION": fmt.Sprint(revision)}, nil
}
func (f *fakeNAS) CheckedDelete(reqs []remote.CheckedRequest, _ string, _ string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = reqs
	out := map[string]string{}
	for _, req := range reqs {
		out[req.Path] = "DELETED"
	}
	return out, nil
}

func (f *fakeNAS) RetryPendingJournal(string) (bool, string, error) { return true, "", nil }
func (f *fakeNAS) JournalAppend(string, string, string, []remote.JournalPut) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.journalAppends++
	return true, nil
}
func (f *fakeNAS) RenameV2(src, dst, _ string, _ string, _ int64, _ int64, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renames = append(f.renames, [2]string{src, dst})
	return true, nil
}
func (f *fakeNAS) WaitForRevision(previous, _ int) (remote.RevisionWait, error) {
	return remote.RevisionWait{Result: "TIMEOUT", Revision: previous}, nil
}

type fakeTransfer struct {
	uploaded     []string
	downloaded   []string
	stagedPaths  []string
	stagedFiles  []remote.StagedFile
	stagedDevice string
	stageErr     error
	replaced     []remote.ReplaceFile
	replaceStale map[string]bool
	replaceErr   error
	replaceRunTS string
	// onDownload lets a test write the files a real download would have written.
	onDownload func(paths []string)
}

func (f *fakeTransfer) Upload(paths []string) error { f.uploaded = paths; return nil }
func (f *fakeTransfer) Download(paths []string) error {
	f.downloaded = append([]string(nil), paths...)
	if f.onDownload != nil {
		f.onDownload(paths)
	}
	return nil
}

// downloadWritingTransfer is a fakeTransfer whose downloads materialize the
// given contents, like a real backend would: the engine fingerprints
// downloaded files from disk before recording their baseline.
func downloadWritingTransfer(root string, contents map[string]string) *fakeTransfer {
	return &fakeTransfer{onDownload: func(paths []string) {
		for _, path := range paths {
			if content, ok := contents[path]; ok {
				_ = os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte(content), 0o600)
			}
		}
	}}
}
func (f *fakeTransfer) UploadStaged(paths []string, device string, files []remote.StagedFile) error {
	if f.stageErr != nil {
		return f.stageErr
	}
	f.stagedPaths = append([]string(nil), paths...)
	f.stagedFiles = append([]remote.StagedFile(nil), files...)
	f.stagedDevice = device
	return nil
}
func (f *fakeTransfer) UploadReplace(
	files []remote.ReplaceFile, _ string, _ string, runTS string,
) (remote.ReplaceResult, error) {
	result := remote.ReplaceResult{}
	if f.replaceErr != nil {
		return result, f.replaceErr
	}
	f.replaceRunTS = runTS
	for _, file := range files {
		if f.replaceStale[file.Path] {
			result.Stale = append(result.Stale, file.Path)
			continue
		}
		f.replaced = append(f.replaced, file)
		result.Replaced = append(result.Replaced, remote.JournalPut{
			Path: file.Path, Digest: file.Digest, Size: file.Size,
			MTimeNS: file.MTimeNS, Causal: file.Causal,
		})
	}
	return result, nil
}
func (f *fakeTransfer) SetContext(ctx context.Context) {}

func digest(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func setupTest(t *testing.T) (*config.Config, *state.Store, string) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	cfg := config.New("")
	cfg.Set("repository_id", "repo1", false)
	root := t.TempDir()
	cfg.Set("local_root", root, false)
	cfg.Set("delete_dir_guard_min_files", float64(1000), false)
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	marker := map[string]any{
		"version": 1, "local_root": root,
		"st_dev": info.Sys().(*syscall.Stat_t).Dev, "repository_id": "repo1",
	}
	markerPath := filepath.Join(base, "sync-daemon", "repository-marker.json")
	if err := os.MkdirAll(filepath.Dir(markerPath), 0o700); err != nil {
		t.Fatal(err)
	}
	content, _ := json.Marshal(marker)
	if err := os.WriteFile(markerPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return cfg, store, root
}

func nasConfig() map[string]string {
	return map[string]string{
		"REPOSITORY_READY": "true", "JOURNAL_READY": "true", "REPOSITORY_ID": "repo1",
	}
}

func TestExclusionMatchesNestedInternalDirectories(t *testing.T) {
	cfg, _, _ := setupTest(t)
	cfg.Set("exclude_patterns", []any{"build", ".gradle", "target"}, false)
	for _, path := range []string{
		"LoreKeep/.venv/bin/python",
		"a/node_modules/x.js",
		"sub/.git/config",
		"x/y.pyc",
		".nasbox-client-update/manifest.json",
		".nasbox-client-update-go/nasbox-go-0.17.3",
		"progetto/build/out.bin",
		"progetto/.gradle/cache",
		"tesi/capitolo.aux",
		"tesi/capitolo.synctex.gz",
	} {
		if !excluded(cfg, path) {
			t.Fatalf("expected %q to be excluded", path)
		}
	}
	if excluded(cfg, "LoreKeep/docs/readme.md") {
		t.Fatal("normal file must not be excluded")
	}
}

func TestPreviewIgnoresUpdateChannels(t *testing.T) {
	cfg, store, _ := setupTest(t)
	manifest := map[string]classify.RemoteState{}
	for i := 0; i < 40; i++ {
		path := fmt.Sprintf(".nasbox-client-update/artifact-%d", i)
		manifest[path] = classify.RemoteState{
			Kind: "FILE", Digest: strings.Repeat("a", 64), Size: 1, Causal: "7bbd9d21",
		}
	}
	report, err := Preview(cfg, store, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if report.MissingTotal != 0 || len(report.Anomalies) != 0 {
		t.Fatalf("update channel counted as a mass deletion: %+v", report)
	}
}

// An unreadable file is held back (never uploaded, never taken for deleted)
// and reported as a waiting file; the rest of the tree is still scanned.
func TestScanLocalHoldsUnreadableFileInsteadOfAborting(t *testing.T) {
	Issues = &issueBook{issues: map[string]*Issue{}, now: time.Now}
	Issues.BeginPass()
	cfg, _, root := setupTest(t)
	path := filepath.Join(root, "locked.txt")
	if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o600)
	if err := os.WriteFile(filepath.Join(root, "fine.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := scanLocal(cfg, map[string]state.Identity{}, nil)
	if err != nil {
		t.Fatalf("an unreadable file must not stop the scan: %v", err)
	}
	if _, ok := files["fine.txt"]; !ok {
		t.Fatal("readable files are still scanned")
	}
	if _, ok := files["locked.txt"]; ok || !Issues.Held("locked.txt") {
		t.Fatalf("locked.txt must be held back: files=%v held=%v", files, Issues.Held("locked.txt"))
	}
}

func TestScanLocalSkipsSymlinkInsteadOfAborting(t *testing.T) {
	cfg, _, root := setupTest(t)
	if err := os.WriteFile(filepath.Join(root, "target.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "target.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	skipped := make([]string, 0)
	files, err := scanLocal(cfg, map[string]state.Identity{}, &skipped)
	if err != nil {
		t.Fatalf("a symlink must not stop the scan: %v", err)
	}
	if _, ok := files["link.txt"]; ok {
		t.Fatal("the symlink must not be uploaded")
	}
	if _, ok := files["target.txt"]; !ok {
		t.Fatal("the regular file next to the symlink must still be scanned")
	}
	if len(skipped) != 1 || skipped[0] != "link.txt" {
		t.Fatalf("the ignored symlink must be reported, got %v", skipped)
	}
}

func TestLocalScanKeepsSkippedSymlinksAcrossIncrementalPasses(t *testing.T) {
	cfg, _, root := setupTest(t)
	writeLocal(t, root, "a.txt", "a")
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(filepath.Join(root, "a.txt"), link); err != nil {
		t.Fatal(err)
	}
	_, snapshot, _, err := localScan(cfg, map[string]state.Identity{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Skipped) != 1 || snapshot.Skipped[0] != "link.txt" {
		t.Fatalf("full scan must report the symlink, got %v", snapshot.Skipped)
	}
	// A pass that does not touch the link must still report it.
	writeLocal(t, root, "b.txt", "b")
	_, incremental, mode, err := localScan(cfg, map[string]state.Identity{},
		&ScanScope{Previous: snapshot, Dirty: []string{"b.txt"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "completa" {
		t.Fatal("expected an incremental scan")
	}
	if len(incremental.Skipped) != 1 || incremental.Skipped[0] != "link.txt" {
		t.Fatalf("incremental scan must keep the ignored symlink, got %v", incremental.Skipped)
	}
	// Removing it must drop the entry instead of keeping a stale path.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	_, after, _, err := localScan(cfg, map[string]state.Identity{},
		&ScanScope{Previous: incremental, Dirty: []string{"link.txt"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Skipped) != 0 {
		t.Fatalf("a removed symlink must not stay in the snapshot, got %v", after.Skipped)
	}
}

func TestSyncOnceDeletesMissingFileWithoutTouchingPresentOne(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("sync_mode", "push_only", false)
	cfg.Set("delete_enabled", true, false)
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BackfillIdentities("repo1", root, nil, nil); err != nil {
		t.Fatal(err)
	}
	// Under the NAS-authoritative model a deletion is only propagated when
	// the remote file is still the known baseline.
	recordBaseline(t, cfg, store, "gone.txt", digest("abc"), 1700000000000000000, "")
	manifest := fmt.Sprintf("NASBOX_MANIFEST_V1\n"+
		"keep.txt\t%s\t5\t1700000000000000000\tdev\t1700000000\t\n"+
		"gone.txt\t%s\t3\t1700000000000000000\tdev\t1700000000\t\n",
		digest("hello"), digest("abc"))
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Blocked != "" {
		t.Fatalf("unexpected block: %s", result.Blocked)
	}
	if result.Uploaded != 0 || result.Deleted != 1 {
		t.Fatalf("bad result: %+v", result)
	}
	if len(nas.deleted) != 1 || nas.deleted[0].Path != "gone.txt" {
		t.Fatalf("bad delete request: %+v", nas.deleted)
	}
}

func TestDeleteDisabledNeverDeletes(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("delete_enabled", false, false)
	manifest := fmt.Sprintf("NASBOX_MANIFEST_V1\ngone.txt\t%s\t3\t1700000000000000000\tdev\t1700000000\t\n", digest("abc"))
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}
	transfers := downloadWritingTransfer(root, map[string]string{"gone.txt": "abc"})
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Deleted != 0 || len(nas.deleted) != 0 || len(transfers.downloaded) != 1 {
		t.Fatalf("delete policy ignored: %+v deleted=%v downloads=%v", result, nas.deleted, transfers.downloaded)
	}
}

func TestPullOnlyNeverUploads(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("sync_mode", "pull_only", false)
	if err := os.WriteFile(filepath.Join(root, "local.txt"), []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n"}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 0 || len(transfers.stagedPaths) != 0 {
		t.Fatalf("pull_only uploaded: %+v %v", result, transfers.stagedPaths)
	}
}

func TestPullOnlyNeverDeletesOrRenamesRemote(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("sync_mode", "pull_only", false)
	cfg.Set("delete_enabled", true, false)
	recordBaseline(t, cfg, store, "gone.txt", digest("abc"), 1700000000000000000, "dev-a:1")
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BackfillIdentities(cfg.LocalRepositoryID(), root, nil, nil); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("gone.txt", digest("abc"), 3, 1700000000000000000, "dev-a:1")}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 0 || result.Deleted != 0 || len(nas.deleted) != 0 || len(nas.renames) != 0 ||
		len(transfers.stagedPaths) != 0 || len(transfers.stagedFiles) != 0 {
		t.Fatalf("pull_only mutated the NAS: result=%+v deletes=%v renames=%v staged=%v",
			result, nas.deleted, nas.renames, transfers.stagedPaths)
	}
}

func TestAdoptTombstoneUpdatesBaselineAndDoesNotDeleteRecreation(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("delete_enabled", true, false)
	recordBaseline(t, cfg, store, "file.txt", digest("same"), 1700000000000000000, "dev-a:1")
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		"file.txt\t\t0\t0\tdev-a\t1700000000\t\n"}
	if _, err := SyncOnce(cfg, store, nas, &fakeTransfer{}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if entries["file.txt"].Digest != "" {
		t.Fatalf("tombstone non adottato: %+v", entries["file.txt"])
	}

	nas.manifest = "NASBOX_MANIFEST_V1\n" +
		manifestLine("file.txt", digest("same"), 4, 1700000001000000000, "dev-a:2")
	result, err := SyncOnce(cfg, store, nas, downloadWritingTransfer(root, map[string]string{"file.txt": "same"}))
	if err != nil {
		t.Fatal(err)
	}
	if result.Deleted != 0 || len(nas.deleted) != 0 {
		t.Fatalf("la ricreazione NAS e' stata cancellata: %+v %v", result, nas.deleted)
	}
}

func TestAdoptFileUpdatesTombstoneBaseline(t *testing.T) {
	cfg, store, root := setupTest(t)
	recordBaseline(t, cfg, store, "file.txt", "", 0, "dev-a:1")
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("same"), 0o600); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("file.txt", digest("same"), 4, 1700000000000000000, "dev-a:2")}
	if _, err := SyncOnce(cfg, store, nas, &fakeTransfer{}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if entries["file.txt"].Digest != digest("same") || entries["file.txt"].Causal != "dev-a:2" {
		t.Fatalf("file non adottato: %+v", entries["file.txt"])
	}
}

func TestRemoteDeletionsHonorCumulativeGuardAcrossPasses(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("delete_enabled", true, false)
	cfg.Set("max_delete_files", float64(100), false)
	cfg.Set("max_delete_files_per_window", float64(3), false)
	safetyPath := filepath.Join(os.Getenv("XDG_STATE_HOME"), "sync-daemon", "delete-safety.json")
	_ = os.Remove(safetyPath)
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		recordBaseline(t, cfg, store, name, digest(name), 1700000000000000000, "dev-a:1")
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("a.txt", "", 0, 1700000001000000000, "dev-a:2") +
		manifestLine("b.txt", "", 0, 1700000001000000000, "dev-a:2")}
	first, err := SyncOnce(cfg, store, nas, &fakeTransfer{})
	if err != nil {
		t.Fatal(err)
	}
	if first.LocalDeleted != 2 {
		t.Fatalf("prima passata non ha cancellato 2 file: %+v", first)
	}

	nas.manifest = "NASBOX_MANIFEST_V1\n" +
		manifestLine("c.txt", "", 0, 1700000002000000000, "dev-a:3") +
		manifestLine("d.txt", "", 0, 1700000002000000000, "dev-a:3")
	second, err := SyncOnce(cfg, store, nas, &fakeTransfer{})
	if err != nil {
		t.Fatal(err)
	}
	if second.Blocked == "" || second.LocalDeleted != 0 {
		t.Fatalf("guardia cumulativa non applicata: %+v", second)
	}
	for _, name := range []string{"c.txt", "d.txt"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("%s cancellato nonostante la guardia: %v", name, err)
		}
	}
}

func TestPurgedTombstonesAreNotReAdoptedFromOlderManifestHistory(t *testing.T) {
	cfg, store, _ := setupTest(t)
	if err := store.SetString("tombstones:cleaned_before", "1800000000"); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("old.txt", "", 0, 1700000000000000000, "dev-a:1")}
	if _, err := SyncOnce(cfg, store, nas, &fakeTransfer{}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := entries["old.txt"]; ok {
		t.Fatal("tombstone remoto precedente alla pulizia riadottato")
	}
}

func TestPushOnlyNeverDownloads(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("sync_mode", "push_only", false)
	manifest := fmt.Sprintf("NASBOX_MANIFEST_V1\ngone.txt\t%s\t3\t1700000000000000000\tdev\t1700000000\t\n", digest("abc"))
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Downloads != 0 || len(transfers.downloaded) != 0 {
		t.Fatalf("push_only downloaded: %+v %v", result, transfers.downloaded)
	}
}

func TestSyncOnceBlocksDirectoryAnomalyBeforeAnyMutation(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("sync_mode", "push_only", false)
	cfg.Set("delete_enabled", true, false)
	cfg.Set("delete_dir_guard_min_files", float64(20), false)
	manifest := "NASBOX_MANIFEST_V1\n"
	for i := 0; i < 30; i++ {
		path := fmt.Sprintf("OptAlarm/f%d.txt", i)
		recordBaseline(t, cfg, store, path, digest("abc"), 1700000000000000000, "")
		manifest += fmt.Sprintf("%s\t%s\t3\t1700000000000000000\tdev\t1700000000\t\n", path, digest("abc"))
	}
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Blocked == "" || result.Deleted != 0 || len(transfers.stagedPaths) != 0 {
		t.Fatalf("guard did not block: %+v", result)
	}
}

func recordBaseline(
	t *testing.T, cfg *config.Config, store *state.Store,
	path, digestValue string, mtimeNS int64, causalText string,
) {
	t.Helper()
	if err := store.RecordEntry(cfg.LocalRepositoryID(), path, state.EntryState{
		Digest: digestValue, Size: int64(len(digestValue)),
		MTimeNS: mtimeNS, Causal: causalText,
	}); err != nil {
		t.Fatal(err)
	}
}

func manifestLine(path, digestValue string, size, mtimeNS int64, causalText string) string {
	return fmt.Sprintf("%s\t%s\t%d\t%d\tnas\t%d\t%s\n",
		path, digestValue, size, mtimeNS, mtimeNS/1_000_000_000, causalText)
}

// A client that missed the NAS change must converge by downloading. Its own
// unchanged baseline must never be mistaken for a local edit or a deletion.
func TestSyncOnceDownloadsRemoteChangeWithStaleLocalBaseline(t *testing.T) {
	cfg, store, root := setupTest(t)
	recordBaseline(t, cfg, store, "stale.txt", digest("base"), 1700000000000000000, "dev-a:1")
	if err := os.WriteFile(filepath.Join(root, "stale.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := "NASBOX_MANIFEST_V1\n" +
		manifestLine("stale.txt", digest("remote"), 6, 1700000100000000000, "dev-a:2")
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}
	transfers := &fakeTransfer{onDownload: func([]string) {
		// What rsync would have left on disk: the remote bytes with the remote mtime.
		full := filepath.Join(root, "stale.txt")
		_ = os.WriteFile(full, []byte("remote"), 0o600)
		when := time.Unix(1700000100, 0)
		_ = os.Chtimes(full, when, when)
	}}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Blocked != "" || result.Uploaded != 0 || result.Deleted != 0 || result.Downloads != 1 {
		t.Fatalf("stale client made the wrong decision: %+v", result)
	}
	if len(transfers.downloaded) != 1 || transfers.downloaded[0] != "stale.txt" {
		t.Fatalf("bad download: %v", transfers.downloaded)
	}
	if len(nas.deleted) != 0 || len(transfers.stagedPaths) != 0 || nas.journalAppends != 0 {
		t.Fatalf("stale client wrote to the NAS: deletes=%v uploads=%v journals=%d",
			nas.deleted, transfers.stagedPaths, nas.journalAppends)
	}
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if entries["stale.txt"].Digest != digest("remote") || entries["stale.txt"].Causal != "dev-a:2" {
		t.Fatalf("remote baseline not recorded: %+v", entries["stale.txt"])
	}
}

// A causal local edit wins over a concurrent remote edit and is published
// through staging with the clock produced by Observe - not a second increment.
func TestSyncOnceReplacesExistingFileWithObservedCausal(t *testing.T) {
	cfg, store, root := setupTest(t)
	recordBaseline(t, cfg, store, "edit.txt", digest("base"), 1700000000000000000, "dev-a:1")
	localPath := filepath.Join(root, "edit.txt")
	if err := os.WriteFile(localPath, []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := "NASBOX_MANIFEST_V1\n" +
		manifestLine("edit.txt", digest("remote"), 6, 1700000000000000000, "dev-a:1")
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 1 || result.Downloads != 0 || result.Deleted != 0 || result.Blocked != "" {
		t.Fatalf("local causal edit was not uploaded: %+v", result)
	}
	// The NAS already holds edit.txt: staging-publish would refuse it, so it
	// must be overwritten with the planned NAS version as precondition.
	if len(transfers.stagedPaths) != 0 {
		t.Fatalf("existing file sent to staging: %v", transfers.stagedPaths)
	}
	if len(transfers.replaced) != 1 {
		t.Fatalf("existing file not replaced: %+v", transfers.replaced)
	}
	replacement := transfers.replaced[0]
	if replacement.ExpectedDigest != digest("remote") || replacement.ExpectedSize != 6 {
		t.Fatalf("precondition is not the planned NAS version: %+v", replacement)
	}
	if !strings.HasSuffix(transfers.replaceRunTS, "Z") || len(transfers.replaceRunTS) != len("2026-11-24--21-56-55-123456Z") {
		t.Fatalf("history suffix must use the shared run_ts format: %q", transfers.replaceRunTS)
	}
	staged := replacement.StagedFile
	if staged.Path != "edit.txt" || staged.Digest != digest("local") || staged.Size != 5 {
		t.Fatalf("bad staged file: %+v", staged)
	}
	version, ok := causal.Parse(staged.Causal)
	if !ok {
		t.Fatalf("staged causal is invalid: %q", staged.Causal)
	}
	base, _ := causal.Parse("dev-a:1")
	if !version.Dominates(base) {
		t.Fatalf("staged causal %q does not dominate baseline", staged.Causal)
	}
	info, err := os.Stat(localPath)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := store.Observe(cfg.LocalRepositoryID(), "edit.txt", store.DeviceID(), state.Observation{
		Digest: staged.Digest, Size: staged.Size, MTimeNS: info.ModTime().UnixNano(), Present: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if observed != staged.Causal {
		t.Fatalf("clock bumped twice: staged %q, observed %q", staged.Causal, observed)
	}
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if entries["edit.txt"].Causal != staged.Causal || entries["edit.txt"].Digest != staged.Digest {
		t.Fatalf("baseline not committed after publish: %+v", entries["edit.txt"])
	}
}

// A pass with a brand-new file and an edited existing file uses staging for
// the first and a precondition overwrite for the second (2026-11-24: mixing
// them made staging-publish reject the whole batch on every pass).
func TestSyncOnceSplitsNewAndExistingUploads(t *testing.T) {
	cfg, store, root := setupTest(t)
	recordBaseline(t, cfg, store, "CLAUDE.md", digest("old"), 1700000000000000000, "dev-a:1")
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("new text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nuovo.txt"), []byte("ciao"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := "NASBOX_MANIFEST_V1\n" +
		manifestLine("CLAUDE.md", digest("old"), 3, 1700000000000000000, "dev-a:1")
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(transfers.stagedPaths, ",") != "nuovo.txt" {
		t.Fatalf("staging must only receive new files: %v", transfers.stagedPaths)
	}
	if len(transfers.replaced) != 1 || transfers.replaced[0].Path != "CLAUDE.md" ||
		transfers.replaced[0].ExpectedDigest != digest("old") {
		t.Fatalf("existing file not replaced with precondition: %+v", transfers.replaced)
	}
	if result.Uploaded != 2 {
		t.Fatalf("both uploads must be counted: %+v", result)
	}
}

// If the NAS changed after planning, the overwrite is skipped and the local
// baseline is left untouched so the next pass re-plans (conflict handling).
func TestSyncOnceStaleReplacementKeepsBaseline(t *testing.T) {
	cfg, store, root := setupTest(t)
	recordBaseline(t, cfg, store, "doc.txt", digest("old"), 1700000000000000000, "dev-a:1")
	if err := os.WriteFile(filepath.Join(root, "doc.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := "NASBOX_MANIFEST_V1\n" +
		manifestLine("doc.txt", digest("old"), 3, 1700000000000000000, "dev-a:1")
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}
	transfers := &fakeTransfer{replaceStale: map[string]bool{"doc.txt": true}}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 0 || result.Stale != 1 {
		t.Fatalf("stale overwrite must be skipped and reported: %+v", result)
	}
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if entries["doc.txt"].Digest != digest("old") {
		t.Fatalf("baseline must stay on the old version: %+v", entries["doc.txt"])
	}
}

// Remote deletions are accepted only when the remote file is still the
// baseline. A changed remote wins instead.
func TestSyncOnceDeletesRemoteOnlyWhenBaselineUnchanged(t *testing.T) {
	t.Run("unchanged baseline", func(t *testing.T) {
		cfg, store, _ := setupTest(t)
		cfg.Set("delete_enabled", true, false)
		recordBaseline(t, cfg, store, "gone.txt", digest("base"), 1700000000000000000, "dev-a:1")
		nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
			manifestLine("gone.txt", digest("base"), 5, 1700000000000000000, "dev-a:1")}
		transfers := &fakeTransfer{}
		result, err := SyncOnce(cfg, store, nas, transfers)
		if err != nil {
			t.Fatal(err)
		}
		if result.Deleted != 1 || len(nas.deleted) != 1 || nas.deleted[0].Path != "gone.txt" {
			t.Fatalf("baseline deletion refused: %+v %v", result, nas.deleted)
		}
		entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
		if err != nil {
			t.Fatal(err)
		}
		if entries["gone.txt"].Digest != "" || entries["gone.txt"].Causal == "" {
			t.Fatalf("tombstone not recorded: %+v", entries["gone.txt"])
		}
	})
	t.Run("changed remote wins", func(t *testing.T) {
		cfg, store, root := setupTest(t)
		cfg.Set("delete_enabled", true, false)
		recordBaseline(t, cfg, store, "gone.txt", digest("base"), 1700000000000000000, "dev-a:1")
		nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
			manifestLine("gone.txt", digest("new"), 3, 1700000100000000000, "dev-a:2")}
		// A real download writes the file; the baseline fingerprint is now
		// hashed from disk, so the fake must do the same.
		transfers := &fakeTransfer{onDownload: func(paths []string) {
			for _, path := range paths {
				_ = os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte("new"), 0o600)
			}
		}}
		result, err := SyncOnce(cfg, store, nas, transfers)
		if err != nil {
			t.Fatal(err)
		}
		if result.Deleted != 0 || len(nas.deleted) != 0 || result.Downloads != 1 {
			t.Fatalf("stale local delete removed a changed remote file: %+v %v", result, nas.deleted)
		}
	})
}

// A known tombstone baseline is not the same as no baseline: when a one-way
// mirror recreates a file that the NAS deleted, the copy must be uploaded
// instead of being deleted again on every pass (a CPU-heavy feedback loop).
func TestSyncOnceUploadsLocalRecreationAfterRemoteTombstone(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("delete_enabled", true, false)
	recordBaseline(t, cfg, store, "recreated.txt", "", 0, "")
	if err := os.WriteFile(filepath.Join(root, "recreated.txt"), []byte("contenuto"), 0o600); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("recreated.txt", "", 0, 1700000000000000000, "")}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Uploaded != 1 || result.LocalDeleted != 0 {
		t.Fatalf("ricreazione locale non caricata o file cancellato: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(root, "recreated.txt")); err != nil {
		t.Fatalf("il file locale non doveva essere cancellato: %v", err)
	}
}

// The rename already moved the file to its new local path: it must not also be
// uploaded to that path, which would create a second version and bump the clock.
func TestSyncOnceRenameTargetIsNotUploadedTwice(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("delete_enabled", true, false)
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BackfillIdentities(cfg.LocalRepositoryID(), root, nil, nil); err != nil {
		t.Fatal(err)
	}
	recordBaseline(t, cfg, store, "old.txt", digest("abc"), 1700000000000000000, "dev-a:1")
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("old.txt", digest("abc"), 3, 1700000000000000000, "dev-a:1")}
	transfers := &fakeTransfer{}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatal(err)
	}
	if result.Renames != 1 || result.Uploaded != 0 || result.Deleted != 0 {
		t.Fatalf("bad rename result: %+v", result)
	}
	if len(nas.renames) != 1 || nas.renames[0] != [2]string{"old.txt", "new.txt"} {
		t.Fatalf("rename not requested: %v", nas.renames)
	}
	if len(transfers.stagedPaths) != 0 || len(transfers.stagedFiles) != 0 {
		t.Fatalf("rename target was queued for upload: %v", transfers.stagedPaths)
	}
	if len(nas.deleted) != 0 || nas.journalAppends != 0 {
		t.Fatalf("rename must not fall back to delete/upload: %v %d", nas.deleted, nas.journalAppends)
	}
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if entries["old.txt"].Digest != "" || entries["old.txt"].Causal == "" {
		t.Fatalf("rename source tombstone missing: %+v", entries["old.txt"])
	}
	if entries["new.txt"].Digest != digest("abc") || entries["new.txt"].Causal != entries["old.txt"].Causal {
		t.Fatalf("rename target baseline not moved: %+v", entries["new.txt"])
	}
}

// A failed publish must not promote the local observation to a baseline: the
// next pass has to retry with the identical causal.
func TestSyncOnceStagingFailureLeavesBaselineUnchanged(t *testing.T) {
	Issues = &issueBook{issues: map[string]*Issue{}, now: time.Now}
	cfg, store, root := setupTest(t)
	if err := os.WriteFile(filepath.Join(root, "pending.txt"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n"}
	transfers := &fakeTransfer{stageErr: errors.New("publish rifiutato")}
	result, err := SyncOnce(cfg, store, nas, transfers)
	if err != nil {
		t.Fatalf("a file the NAS refuses must not abort the pass: %v", err)
	}
	if result.Problems != 1 || Issues.Count() != 1 {
		t.Fatalf("the refused file must be waiting for a retry: %+v", result)
	}
	if result.Uploaded != 0 {
		t.Fatalf("failed upload counted as success: %+v", result)
	}
	entries, err := store.EntrySnapshot(cfg.LocalRepositoryID())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("baseline recorded before publish: %+v", entries)
	}
}

func TestSelectiveExcludesAreAnchoredFolderPrefixes(t *testing.T) {
	cfg := config.New("")
	cfg.Set("selective_sync_excludes", []any{"Documenti/Progetti", "Foto", "Archivio [2024]"}, false)
	for path, want := range map[string]bool{
		"Documenti/Progetti":           true,
		"Documenti/Progetti/a.txt":     true,
		"Documenti/Progetti/sub/b.txt": true,
		"Documenti/ProgettiX/c.txt":    false,
		"Foto/mare.jpg":                true,
		"Lavoro/Foto/ufficio.jpg":      false,
		"Archivio [2024]/fattura.pdf":  true,
		"Archivio 2/fattura.pdf":       false,
		"Documenti/altro.txt":          false,
	} {
		if got := excluded(cfg, path); got != want {
			t.Errorf("excluded(%q) = %v, want %v", path, got, want)
		}
	}
}

type fakeStateReader struct {
	ConfigSource
	states map[string]remote.FileState
}

func (f fakeStateReader) FileStatesCurrent(paths []string) (map[string]remote.FileState, error) {
	out := map[string]remote.FileState{}
	for _, path := range paths {
		if state, ok := f.states[path]; ok {
			out[path] = state
		} else {
			out[path] = remote.FileState{Kind: "ABSENT"}
		}
	}
	return out, nil
}

// A rename onto a path the NAS already holds is refused by the server; the
// plan must fall back to a plain missing path instead of aborting every pass.
func TestDropRenamesOntoExistingFiles(t *testing.T) {
	report := classify.Report{
		MissingTotal: 2,
		Renames: []classify.Rename{
			{Missing: "old/a.png", Local: "new/a.png"},
			{Missing: "old/b.png", Local: "new/b.png"},
		},
	}
	client := fakeStateReader{states: map[string]remote.FileState{"new/a.png": {Kind: "FILE"}}}
	got := dropRenamesOntoExistingFiles(client, report)
	if len(got.Renames) != 1 || got.Renames[0].Missing != "old/b.png" {
		t.Fatalf("renames: %+v", got.Renames)
	}
	if len(got.Unexplained) != 1 || got.Unexplained[0] != "old/a.png" {
		t.Fatalf("unexplained: %+v", got.Unexplained)
	}
}

// The tombstone-baseline fix must stay narrow: a path the client has never
// seen (no entry at all) is still "unknown local history", so a NAS deletion
// wins and the local copy is removed. Only a known tombstone baseline turns
// the local file into a legitimate re-creation to upload.
func TestSyncOnceUnknownLocalFileStillLosesToRemoteTombstone(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("delete_enabled", true, false)
	if err := os.WriteFile(filepath.Join(root, "unknown.txt"), []byte("contenuto"), 0o600); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n" +
		manifestLine("unknown.txt", "", 0, 1700000000000000000, "")}
	result, err := SyncOnce(cfg, store, nas, &fakeTransfer{})
	if err != nil {
		t.Fatal(err)
	}
	if result.LocalDeleted != 1 || result.Uploaded != 0 {
		t.Fatalf("storia sconosciuta: attesa cancellazione locale, ottenuto %+v", result)
	}
}
