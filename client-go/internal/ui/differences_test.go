package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDifferencesTabListsLastAudit(t *testing.T) {
	c := newTestClient(t)
	if len(c.fileTabs.Items) != 4 || c.fileTabs.Items[3].Text != tr("main_window.tab_differences", nil) {
		t.Fatalf("la scheda Differenze manca o non e' l'ultima: %d schede", len(c.fileTabs.Items))
	}

	dir := filepath.Join(os.Getenv("XDG_STATE_HOME"), "sync-daemon")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	report := fmt.Sprintf(`{"reports":[{"status":"differences","started_at":%d,"finished_at":%d,`+
		`"duration_seconds":3,"files_checked":12,"differences":[`+
		`{"path":"Documenti/a.txt","detail":"content_mismatch"},`+
		`{"path":"Foto/b.jpg","detail":"missing_local"}]}]}`,
		time.Now().Add(-time.Hour).Unix(), time.Now().Unix())
	if err := os.WriteFile(filepath.Join(dir, "integrity-audit.json"), []byte(report), 0o600); err != nil {
		t.Fatal(err)
	}

	c.refreshDifferences()
	if len(c.diffEntries) != 2 {
		t.Fatalf("differenze caricate = %d, attese 2", len(c.diffEntries))
	}
	if !strings.Contains(c.diffSummary.Text, "2 differenze") {
		t.Fatalf("riepilogo = %q", c.diffSummary.Text)
	}

	// The home tile leads to the list, not to the integrity settings.
	c.navigate(sectionFiles, filesTabDifferences)
	if c.active != sectionFiles || c.fileTabs.SelectedIndex() != 3 {
		t.Fatalf("il tile apre %v/tab %d, atteso File/Differenze", c.active, c.fileTabs.SelectedIndex())
	}
}

func TestDifferencesTabWithoutAudit(t *testing.T) {
	c := newTestClient(t)
	c.refreshDifferences()
	if len(c.diffEntries) != 0 {
		t.Fatalf("senza audit la lista deve essere vuota: %d", len(c.diffEntries))
	}
	if !strings.Contains(c.diffSummary.Text, "mai eseguito") {
		t.Fatalf("riepilogo = %q", c.diffSummary.Text)
	}
}
