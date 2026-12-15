package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasbox-go/internal/integrity"
)

func TestDifferencesTabListsLastAudit(t *testing.T) {
	c := newTestClient(t)
	// Files is a single browse pane now: there are no file tabs, and the
	// Differences pane is built only when its dialog opens.
	if c.fileTabs != nil {
		t.Fatal("Files deve essere una singola vista, senza schede")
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

	c.showDifferencesDialog()
	c.refreshDifferences()
	if len(c.diffEntries) != 2 {
		t.Fatalf("differenze caricate = %d, attese 2", len(c.diffEntries))
	}
	if !strings.Contains(c.diffSummary.Text, "2") || !strings.Contains(c.diffSummary.Text, "controllare") {
		t.Fatalf("riepilogo = %q", c.diffSummary.Text)
	}

	// The home tile leads to the list, not to the integrity settings: it
	// shows Files and opens the Differences dialog.
	c.navigate(sectionFiles, filesTabDifferences)
	if c.active != sectionFiles {
		t.Fatalf("il tile apre %v, atteso File", c.active)
	}
	if len(c.window.Canvas().Overlays().List()) == 0 {
		t.Fatal("navigate verso Differenze deve aprire il dialogo")
	}
}

func TestDifferencesTabWithoutAudit(t *testing.T) {
	c := newTestClient(t)
	c.showDifferencesDialog()
	c.refreshDifferences()
	if len(c.diffEntries) != 0 {
		t.Fatalf("senza audit la lista deve essere vuota: %d", len(c.diffEntries))
	}
	if !strings.Contains(c.diffSummary.Text, "mai eseguito") {
		t.Fatalf("riepilogo = %q", c.diffSummary.Text)
	}
}

// An old report can still list folders that today's audit excludes (.git, the
// update channels, the trash). They must be hidden and counted, not presented
// as problems the user has to solve.
func TestDifferencesHideInternalPathsAndExplain(t *testing.T) {
	c := newTestClient(t)
	dir := filepath.Join(os.Getenv("XDG_STATE_HOME"), "sync-daemon")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	report := fmt.Sprintf(`{"reports":[{"status":"differences","started_at":%d,"finished_at":%d,`+
		`"duration_seconds":3,"files_checked":12,"differences":[`+
		`{"path":".git/COMMIT_EDITMSG","detail":"content_mismatch"},`+
		`{"path":"exitto/.git/HEAD","detail":"content_mismatch"},`+
		`{"path":".nasbox-client-update/sync_client","detail":"content_mismatch"},`+
		`{"path":"Documenti/reale.txt","detail":"content_mismatch"},`+
		`{"path":"Foto/mancante.jpg","detail":"missing_local"}]}]}`,
		time.Now().Add(-time.Hour).Unix(), time.Now().Unix())
	if err := os.WriteFile(filepath.Join(dir, "integrity-audit.json"), []byte(report), 0o600); err != nil {
		t.Fatal(err)
	}
	c.showDifferencesDialog()
	c.refreshDifferences()
	if len(c.diffEntries) != 2 {
		t.Fatalf("differenze visibili = %d, attese 2 (le interne vanno nascoste)", len(c.diffEntries))
	}
	if c.diffHidden != 3 {
		t.Fatalf("voci interne nascoste = %d, attese 3", c.diffHidden)
	}
	if !strings.Contains(c.diffSummary.Text, "3") || !strings.Contains(c.diffSummary.Text, "interne") {
		t.Fatalf("il riepilogo non dice quante voci interne ha ignorato: %q", c.diffSummary.Text)
	}
	if differenceKindText("content_mismatch") == "content_mismatch" {
		t.Fatal("il codice grezzo non deve arrivare all'utente")
	}
	// The needs card carries the report date so an old report cannot look live.
	found := false
	for _, row := range c.needs() {
		if strings.Contains(row.text, c.diffAt) {
			found = true
		}
	}
	if !found {
		t.Fatalf("la riga Cosa richiede te non cita il referto (%q): %+v", c.diffAt, c.needs())
	}
}

// "Ignore all" must empty the list immediately, not after the next audit.
func TestDifferencesIgnoreAllEmptiesTheList(t *testing.T) {
	c := newTestClient(t)
	c.diffEntries = []integrity.Difference{
		{Path: "Documenti/a.txt", Detail: "content_mismatch"},
		{Path: "Foto/b.jpg", Detail: "missing_local"},
	}
	c.ignoredDiffs = map[string]bool{}
	c.ignoreAllDifferences()
	if len(c.diffEntries) != 0 {
		t.Fatalf("dopo Ignora tutti restano %d voci", len(c.diffEntries))
	}
}
