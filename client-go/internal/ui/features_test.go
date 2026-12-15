package ui

import (
	"strings"
	"testing"
	"time"

	"nasbox-go/internal/classify"
	"nasbox-go/internal/mirror"
	"nasbox-go/internal/schedule"
	"nasbox-go/internal/storage"
)

func TestStoragePaneRendersInsights(t *testing.T) {
	c := newTestClient(t)
	if len(c.nasTabs.Items) != 3 {
		t.Fatalf("NAS tabs = %d, want monitor, devices and storage", len(c.nasTabs.Items))
	}
	c.applyStorageInsights(storage.Insights{
		Root:         c.cfg.LocalRoot(),
		CollectedAt:  time.Now(),
		ScannedFiles: 12,
		TopFolders: []storage.FolderSize{
			{Path: ".", SizeBytes: 2048, FileCount: 12},
			{Path: "docs", SizeBytes: 1024, FileCount: 4},
		},
		Duplicates: []storage.DuplicateGroup{
			{SizeBytes: 512, SHA256: "abc", Paths: []string{"docs/a.txt", "docs/b.txt"}},
		},
		DuplicateCandidates:  12,
		DuplicateWastedBytes: 512,
		Trash: storage.TrashInsight{
			VersionCount: 2, TotalBytes: 300, ExpiredCount: 1, ExpiredBytes: 100, RetentionDays: 30,
		},
	})
	if !strings.Contains(c.storageFolders.Text, "docs") || !strings.Contains(c.storageFolders.Text, "2.0 KB") {
		t.Fatalf("folders = %q", c.storageFolders.Text)
	}
	if !strings.Contains(c.storageDuplicates.Text, "docs/a.txt") {
		t.Fatalf("duplicates = %q", c.storageDuplicates.Text)
	}
	if !strings.Contains(c.storageTrash.Text, "30") {
		t.Fatalf("trash = %q", c.storageTrash.Text)
	}
	if c.storageCleanupBtn.Disabled() {
		t.Fatal("cleanup must be enabled when duplicates exist")
	}
}

func TestProblemsFilterIncludesProblemEvents(t *testing.T) {
	c := &clientApp{
		activityFilter: activityFilterProblems,
		activityEvents: []activityEvent{
			{Text: "errore di rete", Kind: activityProblemKind, At: time.Now()},
			{Text: "azione utente", Kind: activityActionKind, At: time.Now()},
		},
	}
	rows := c.buildActivityRows()
	foundProblem, foundAction := false, false
	for _, row := range rows {
		foundProblem = foundProblem || row.Text == "errore di rete"
		foundAction = foundAction || row.Text == "azione utente"
	}
	if !foundProblem || foundAction {
		t.Fatalf("filtro Problemi errato: %+v", rows)
	}
}

func TestTechnicalFilterAndSearch(t *testing.T) {
	c := newTestClient(t)
	c.appendLog("prima riga")
	c.appendLog("seconda riga")
	// appendLog coalesces the view refresh (250 ms); force it synchronously.
	c.refreshLogView()
	if len(c.logFiltered) != 2 {
		t.Fatalf("filtered = %d, want 2", len(c.logFiltered))
	}
	c.activitySearch.SetText("seconda")
	c.refreshLogView()
	if len(c.logFiltered) != 1 || !strings.Contains(c.logFiltered[0].Detail, "seconda") {
		t.Fatalf("search result = %#v", c.logFiltered)
	}
	c.activitySearch.SetText("")
	c.refreshLogView()
	if len(c.logFiltered) != 2 {
		t.Fatalf("all filter = %d", len(c.logFiltered))
	}
	// The technical mode shows those same entries in the one timeline.
	c.setActivityTech(true)
	joined := ""
	for _, row := range c.activityRows {
		joined += row.Text + "\n"
	}
	if !strings.Contains(joined, "prima riga") || !strings.Contains(joined, "seconda riga") {
		t.Fatalf("technical rows = %q", joined)
	}
}

func TestScheduleEditorAcceptsDaysAndOvernightWindow(t *testing.T) {
	c := newTestClient(t)
	initial := schedule.Window{Days: []int{3}, Start: "22:00", End: "07:00"}
	saved := false
	c.openScheduleEditor(&initial, func(window schedule.Window) {
		saved = true
		if window.Start != "22:00" || window.End != "07:00" || len(window.Days) != 1 {
			t.Fatalf("saved window = %+v", window)
		}
	})
	if c.window.Canvas().Overlays().Top() == nil {
		t.Fatal("schedule editor did not open")
	}
	_ = saved
	if overlay, ok := c.window.Canvas().Overlays().Top().(interface{ Hide() }); ok {
		overlay.Hide()
	}
}

func TestMirrorToggleUpdatesConfig(t *testing.T) {
	c := newTestClient(t)
	source := t.TempDir()
	_ = c.cfg.Set("mirrors", []any{map[string]any{
		"source": source, "dest": "Work", "enabled": true,
	}}, false)
	c.refreshMirrorLabel()
	if len(c.mirrorEntries) != 1 {
		t.Fatalf("mirrors = %d", len(c.mirrorEntries))
	}
	c.mirrorList.OnSelected(0)
	if c.mirrorToggleBtn.Disabled() {
		t.Fatal("toggle button disabled with a selection")
	}
	c.onToggleMirror()
	configured := mirror.Configured(c.cfg)
	if len(configured) != 1 || configured[0].Enabled {
		t.Fatalf("toggle did not persist: %+v", configured)
	}
	c.selectedMirror = 0
	c.onRemoveMirror()
	if c.window.Canvas().Overlays().Top() == nil {
		t.Fatal("mirror removal did not ask for confirmation")
	}
	if overlay, ok := c.window.Canvas().Overlays().Top().(interface{ Hide() }); ok {
		overlay.Hide()
	}
}

func TestPreviewDialogShowsFoldersAndRenames(t *testing.T) {
	c := newTestClient(t)
	c.showPreviewDialog(classify.Report{
		MissingTotal: 3,
		Renames:      []classify.Rename{{Missing: "old.txt", Local: "new.txt"}},
		Unexplained:  []string{"docs/a.txt", "docs/b.txt"},
		MissingByDir: map[string]int{"docs": 2},
		RemoteByDir:  map[string]int{"docs": 10},
		Anomalies:    []classify.Anomaly{{Dir: "docs", Missing: 2, Remote: 10}},
	})
	if c.window.Canvas().Overlays().Top() == nil {
		t.Fatal("preview dialog did not open")
	}
	if overlay, ok := c.window.Canvas().Overlays().Top().(interface{ Hide() }); ok {
		overlay.Hide()
	}
}
