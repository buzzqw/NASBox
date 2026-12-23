package ui

import (
	"math"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// The window opens 980 px wide and the sidebar takes about 235: a wider File
// tab makes the whole window jump when it is opened.
func TestFilesTabFitsTheDefaultWindow(t *testing.T) {
	c := newTestClient(t)
	for _, selected := range []string{"", "preventivo.txt"} {
		c.selectedBrowse = selected
		c.updateBrowseSelection()
		if width := c.browseSide.MinSize().Width; width > 720 {
			t.Errorf("selezione %q: larghezza minima %.0f, massimo 720", selected, width)
		}
	}
}

func TestFileActionsAppearOnlyWithASelection(t *testing.T) {
	c := newTestClient(t)
	c.selectedBrowse, c.downloadNotice = "", ""
	c.updateBrowseSelection()
	if c.browseSelection.Visible() {
		t.Fatal("azioni sul file visibili senza selezione")
	}
	c.selectedBrowse = "preventivo.txt"
	c.updateBrowseSelection()
	if !c.browseSelection.Visible() || !c.browseActions.Visible() {
		t.Fatal("azioni sul file nascoste dopo la selezione")
	}
	// A download outcome stays readable even with nothing selected.
	c.selectedBrowse, c.downloadNotice = "", "Scaricato"
	c.updateBrowseSelection()
	if !c.browseSelection.Visible() || c.browseActions.Visible() {
		t.Fatal("l'esito va mostrato senza le azioni sul file")
	}
}

func menuLabels(items []*fyne.MenuItem) string {
	labels := []string{}
	for _, item := range items {
		labels = append(labels, item.Label)
	}
	return strings.Join(labels, "|")
}

func TestBrowseMenusKeepEveryAction(t *testing.T) {
	c := newTestClient(t)
	_ = c.cfg.Set("virtual_files", true, false)
	c.selectedBrowse = "preventivo.txt"
	file := menuLabels(c.browseMoreMenu())
	for _, key := range []string{"browse.rename_btn", "browse.delete_btn", "ui.virtual.pin", "ui.virtual.evict"} {
		if !strings.Contains(file, tr(key, nil)) {
			t.Errorf("menu del file senza %q: %s", tr(key, nil), file)
		}
	}
	if folder := c.browseFolderMenu(); len(folder) != 4 {
		t.Errorf("menu della cartella: %s", menuLabels(folder))
	}
}

func TestHumanBytesUsesTerabytes(t *testing.T) {
	if got := humanBytes(4020000000000); got != "3.7 TB" {
		t.Fatalf("humanBytes = %q, atteso 3.7 TB", got)
	}
}

func luminance(t *testing.T, name fyne.ThemeColorName, dark bool) float64 {
	t.Helper()
	variant := theme.VariantLight
	if dark {
		variant = theme.VariantDark
	}
	r, g, b, _ := newNAStheme(variant).Color(name, variant).RGBA()
	linear := func(value uint32) float64 {
		v := float64(value) / 0xffff
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// Secondary text uses the "disabled" color: it must stay readable.
func TestSecondaryTextContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		text, back := luminance(t, theme.ColorNameDisabled, dark), luminance(t, theme.ColorNameBackground, dark)
		ratio := (max(text, back) + 0.05) / (min(text, back) + 0.05)
		if ratio < 4.5 {
			t.Errorf("scuro=%v: contrasto %.2f, minimo 4.5", dark, ratio)
		}
	}
}

// Showing the technical sections must lay the sidebar out again, otherwise
// their entries are drawn on top of the others.
func TestAdvancedNavigationEntriesDoNotOverlap(t *testing.T) {
	c := newTestClient(t)
	c.setAdvanced(false, false)
	c.navBox.Resize(fyne.NewSize(210, 400))
	c.setAdvanced(true, false)
	last := float32(-1)
	for index, object := range c.navBox.Objects {
		if !object.Visible() {
			continue
		}
		if object.Size().Height == 0 || object.Position().Y <= last {
			t.Errorf("voce %d sovrapposta: y=%v altezza=%v", index, object.Position().Y, object.Size().Height)
		}
		last = object.Position().Y
	}
}

func TestRowStatusIconGetsItsOwnSpace(t *testing.T) {
	newTestClient(t)
	list := newRowList(func() int { return 1 }, 200, 100, func(_ int, row *listRow) {
		row.setStatus(browseIcon(browseStatusConflict, false))
	})
	object := list.CreateItem()
	object.Resize(fyne.NewSize(500, 38))
	list.UpdateItem(0, object)
	if size := findListRow(object).status.Size(); size.Width == 0 || size.Height == 0 {
		t.Fatalf("icona di stato senza spazio: %v", size)
	}
}
