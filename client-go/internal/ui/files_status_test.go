package ui

import (
	"os"
	"path/filepath"
	"testing"

	"nasbox-go/internal/config"
	"nasbox-go/internal/conflicts"
	"nasbox-go/internal/remote"
	"nasbox-go/internal/transfer"
)

func TestBrowseFileStatus(t *testing.T) {
	root := t.TempDir()
	cfg := config.New("")
	if err := cfg.Set("local_root", root, false); err != nil {
		t.Fatal(err)
	}
	c := &clientApp{cfg: cfg}
	entry := remote.BrowseEntry{Name: "a.txt", Kind: "FILE", Size: 3}

	if got := c.browseFileStatus("a.txt", entry); got.Label != tr("ui.file.status_remote_only", nil) || got.Kind != browseStatusOnlineOnly || got.Icon == nil {
		t.Fatalf("missing local file: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := c.browseFileStatus("a.txt", entry); got.Label != tr("ui.file.status_synced", nil) || got.Warning || got.Kind != browseStatusSynced || got.Icon == nil {
		t.Fatalf("same size: %+v", got)
	}
	entry.Size = 4
	if got := c.browseFileStatus("a.txt", entry); got.Label != tr("ui.file.status_not_synced", nil) || !got.Warning || got.Kind != browseStatusError {
		t.Fatalf("different size: %+v", got)
	}

	c.ghost = true
	entry.Size = 3
	if got := c.browseFileStatus("a.txt", entry); got.Label != tr("ui.file.status_available", nil) {
		t.Fatalf("ghost mode: %+v", got)
	}
	c.ghost = false

	c.confGroups = []conflicts.Group{{Original: "a.txt"}}
	if got := c.browseFileStatus("a.txt", entry); got.Label != tr("ui.file.status_conflict", nil) || !got.Warning || got.Kind != browseStatusConflict {
		t.Fatalf("conflict: %+v", got)
	}
	c.confGroups = nil

	c.progressMu.Lock()
	c.progress = transfer.Progress{File: "a.txt", Total: 1, Upload: true}
	c.progressMu.Unlock()
	if got := c.browseFileStatus("a.txt", entry); got.Label != tr("ui.file.status_uploading", nil) || got.Kind != browseStatusSyncing || got.Icon == nil {
		t.Fatalf("uploading: %+v", got)
	}
	c.progressMu.Lock()
	c.progress = transfer.Progress{File: "a.txt", Total: 1, Upload: false}
	c.progressMu.Unlock()
	if got := c.browseFileStatus("a.txt", entry); got.Label != tr("ui.file.status_downloading", nil) || got.Kind != browseStatusSyncing || got.Icon == nil {
		t.Fatalf("downloading: %+v", got)
	}
}

func TestRefreshConflictsSkipsExcludedTrees(t *testing.T) {
	c := newTestClient(t)
	root := c.cfg.LocalRoot()
	write := func(rel, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.cfg.Set("exclude_patterns", []any{"sync-daemon/"}, false); err != nil {
		t.Fatal(err)
	}
	write("docs/report.txt", "original")
	write("docs/report (conflitto da pc2 abcdef12).txt", "copy")
	write(".git/refs/heads/master (conflitto da pc2 abcdef12)", "copy")
	write("sync-daemon/.git/refs/heads/master (conflitto da pc2 abcdef12)", "copy")

	c.refreshConflicts()
	if len(c.confGroups) != 1 || c.confGroups[0].Original != "docs/report.txt" {
		t.Fatalf("conflicts in excluded paths were reported: %+v", c.confGroups)
	}
	if c.conflictBanner == nil || !c.conflictBanner.Visible() || c.conflictBannerLbl.Text != tr("ui.needs.conflicts_one", nil) {
		t.Fatalf("banner should show one conflict: visible=%v text=%q", c.conflictBanner != nil && c.conflictBanner.Visible(), c.conflictBannerLbl.Text)
	}
	c.confGroups = nil
	c.updateConflictBanner()
	if c.conflictBanner.Visible() {
		t.Fatal("banner should hide without conflicts")
	}
}

func TestConflictSelectionPrefersExistingCopy(t *testing.T) {
	c := newTestClient(t)
	c.buildConflictPane()
	candidate := "doc.txt (conflitto da pc2 abcdef12).txt"
	if err := os.WriteFile(filepath.Join(c.cfg.LocalRoot(), filepath.FromSlash(candidate)), []byte("copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.selectConflictGroup(conflicts.Group{Original: "doc.txt", Candidates: []string{candidate}})
	if c.selectedConflict != candidate {
		t.Fatalf("selected = %q, want existing copy %q", c.selectedConflict, candidate)
	}
	if c.keepBothBtn.Disabled() {
		t.Fatal("Keep both should be enabled for a conflict copy")
	}
}

func TestBrowseFileStatusSkipsDirectoriesAndFinishedTransfers(t *testing.T) {
	c := &clientApp{cfg: config.New("")}
	if got := c.browseFileStatus("dir", remote.BrowseEntry{Kind: "DIR"}); got.Label != "" {
		t.Fatalf("directory status: %+v", got)
	}
	c.progressMu.Lock()
	c.progress = transfer.Progress{File: "a.txt", Total: 1, Finished: true}
	c.progressMu.Unlock()
	if got, _ := c.browseTransferStatus("a.txt"); got != "" {
		t.Fatalf("finished transfer: %q", got)
	}
}
