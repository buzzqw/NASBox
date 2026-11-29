package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/conflicts"
	"nasbox-go/internal/history"
	"nasbox-go/internal/i18n"
	"nasbox-go/internal/mirror"
	"nasbox-go/internal/state"
)

// The catalogue is the only reviewed source of UI text. A tr() key that does
// not exist falls back to the raw key, which is how a screen ends up showing
// "ui.action.foo" to a user.
func TestCatalogCoversEveryTranslationKey(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "i18n", "strings.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalog := map[string]map[string]string{}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	// The trailing , or ) excludes dynamic prefixes such as
	// tr("ui.recent.group_" + kind, ...) which are not keys by themselves.
	pattern := regexp.MustCompile(`tr\("([a-zA-Z0-9_.]+)"\s*[,)]`)
	files, _ := filepath.Glob("*.go")
	missing := map[string]string{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range pattern.FindAllStringSubmatch(string(content), -1) {
			if _, ok := catalog[match[1]]; !ok {
				missing[match[1]] = file
			}
		}
	}
	if len(missing) > 0 {
		t.Fatalf("%d chiavi tr() assenti dal catalogo: %v", len(missing), missing)
	}
}

// lt("it", "en") is the legacy path for strings outside the catalogue: no
// review, no test, easy to desync. It may shrink, never grow.
func TestInlineTranslationsDoNotGrow(t *testing.T) {
	const budget = 165
	count := 0
	files, _ := filepath.Glob("*.go")
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		count += strings.Count(string(content), `lt("`)
	}
	if count > budget {
		t.Fatalf("lt() è cresciuto a %d (budget %d): usa una chiave del catalogo", count, budget)
	}
}

// The Fyne driver gives a shortcut to the focused widget before the canvas, so
// a focused Entry used to swallow every global shortcut. The main menu is
// checked first: these items are what keeps Ctrl+S/F/1..5 alive while typing.
func TestMenuCarriesTheGlobalShortcuts(t *testing.T) {
	c := newTestClient(t)
	menu := c.window.MainMenu()
	if menu == nil {
		t.Fatal("nessun main menu: le scorciatoie tornano a dipendere dal focus")
	}
	have := map[string]bool{}
	for _, top := range menu.Items {
		for _, item := range top.Items {
			if item.Shortcut != nil {
				have[item.Shortcut.ShortcutName()] = true
			}
		}
	}
	ctrl := func(key fyne.KeyName) string {
		return (&desktop.CustomShortcut{KeyName: key, Modifier: fyne.KeyModifierControl}).ShortcutName()
	}
	for _, key := range []fyne.KeyName{
		fyne.KeyS, fyne.KeyP, fyne.KeyF, fyne.KeyL, fyne.KeyK,
		fyne.Key1, fyne.Key2, fyne.Key3, fyne.Key4, fyne.Key5,
	} {
		if !have[ctrl(key)] {
			t.Fatalf("scorciatoia Ctrl+%s assente dal menu", key)
		}
	}
	f5 := (&desktop.CustomShortcut{KeyName: fyne.KeyF5}).ShortcutName()
	if !have[f5] {
		t.Fatal("F5 assente dal menu")
	}
}

// The sidebar and the clickable cards must be reachable with Tab; before this
// they implemented only mouse handlers.
func TestNavigationAndCardsAreFocusable(t *testing.T) {
	c := newTestClient(t)
	if _, ok := interface{}(c.navs[sectionStatus]).(fyne.Focusable); !ok {
		t.Fatal("navButton non è focusabile")
	}
	_, card := c.kpiTile(fyne.NewStaticResource("x", nil), "x", "", func() {})
	if _, ok := card.(fyne.Focusable); !ok {
		t.Fatal("tapCard non è focusabile")
	}
}

// The hero may not say "all synced" while something is waiting for the user.
func TestBannerCannotSayAllSyncedWithPendingNeeds(t *testing.T) {
	c := newTestClient(t)
	c.confGroups = []conflicts.Group{{Original: "preventivo.txt", Candidates: []string{"a", "b"}}}
	c.receivedStatus, c.runnerLevel, c.runnerReason = true, statusOK, "tutto bene"
	c.renderStatus()
	if c.level != statusAttention {
		t.Fatalf("livello = %v, con un conflitto aperto deve essere attention", c.level)
	}
	if c.bannerTitle.Text != plainTitle(tr("ui.status.needs_title", nil)) {
		t.Fatalf("titolo = %q", c.bannerTitle.Text)
	}
	if !strings.Contains(c.bannerReason.Text, "preventivo") && !strings.Contains(c.bannerReason.Text, "conflitt") {
		t.Fatalf("motivo senza il conflitto: %q", c.bannerReason.Text)
	}
	c.confGroups = nil
	c.renderStatus()
	if c.level != statusOK {
		t.Fatalf("livello = %v, senza bisogni deve tornare ok", c.level)
	}
}

// The history filter is a value, not the visible label: changing the text of
// the option used to change which versions the list returned.
func TestHistoryFilterUsesAValueNotTheLabel(t *testing.T) {
	c := newTestClient(t)
	c.versions = []history.Version{
		{Original: "a.txt", TrashPath: "t1"},
		{Original: "b.txt", TrashPath: "t2"},
	}
	c.versionDeleted = map[string]bool{"a.txt": true}
	c.historyMode = widget.NewSelect([]string{"x", "y"}, nil)
	c.historyDeletedOnly = true
	if got := len(c.filteredVersions()); got != 1 {
		t.Fatalf("solo eliminati: %d versioni, attesa 1", got)
	}
	c.historyDeletedOnly = false
	if got := len(c.filteredVersions()); got != 2 {
		t.Fatalf("tutte le versioni: %d, attese 2", got)
	}
	i18n.SetLanguage("en")
	defer i18n.SetLanguage("it")
	if got := len(c.filteredVersions()); got != 2 {
		t.Fatalf("cambiare lingua non deve cambiare il filtro: %d", got)
	}
}

// The mirror row must show the outcome of the last pass, not a constant
// "Sincronizzato": last_sync and error were written by the engine and never
// read by the UI.
func TestMirrorStateShowsLastSyncAndError(t *testing.T) {
	recent := mirror.Mirror{Enabled: true, LastSync: float64(time.Now().Add(-2 * time.Minute).Unix())}
	if got := mirrorStateShort(recent); got == tr("mirrors.last_sync_never", nil) {
		t.Fatalf("last_sync ignorato: %q", got)
	}
	failed := mirror.Mirror{Enabled: true, Error: "permesso negato"}
	if got := mirrorStateShort(failed); got != tr("mirrors.state_error", nil) {
		t.Fatalf("errore ignorato: %q", got)
	}
	disabled := mirror.Mirror{Enabled: false, LastSync: float64(time.Now().Unix())}
	if got := mirrorStateShort(disabled); got != tr("mirrors.state_disabled", nil) {
		t.Fatalf("stato disattivato perso: %q", got)
	}
}

// Ctrl+K opens one overlay where typing filters actions and the first Enter
// runs the first item: no new tab, no mouse.
func TestPaletteFindsActionsAndRunsTheFirst(t *testing.T) {
	c := newTestClient(t)
	c.showPalette()
	if c.palette == nil || !c.palette.Visible() {
		t.Fatal("la palette non si apre")
	}
	c.paletteEntry.SetText("impostazioni")
	c.refreshPalette()
	if len(c.paletteRows) == 0 || c.paletteRows[0].title != tr("main_window.tab_settings", nil) {
		t.Fatalf("risultati = %+v", c.paletteRows)
	}
	c.runPaletteSelection()
	if c.active != sectionSettings {
		t.Fatalf("active = %v, atteso Impostazioni", c.active)
	}
	if c.palette.Visible() {
		t.Fatal("la palette deve chiudersi dopo l'azione")
	}
}

func TestPaletteSearchesTrackedFiles(t *testing.T) {
	c := newTestClient(t)
	c.searchIdx.entries = map[string]state.EntryState{
		"Documenti/Progetti/preventivo.txt": {Digest: "0123456789", Size: 10},
	}
	c.searchIdx.at = time.Now()
	c.showPalette()
	c.paletteEntry.SetText("preventivo")
	c.refreshPalette()
	found := false
	for _, row := range c.paletteRows {
		if row.title == "preventivo.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("file non trovato nella palette: %+v", c.paletteRows)
	}
}
