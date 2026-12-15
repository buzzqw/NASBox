package ui

import (
	"image/color"
	"path"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// The command palette (Ctrl+K) is the single entry point to the whole app:
// type a few letters of a file, a folder or an action and press Enter. It is
// an overlay, not a new section, so the everyday interface stays clean.
//
// It reuses the same local search index as "Browse NAS" (no request to the
// NAS) and a short list of actions that already exist in the menus.

type paletteRow struct {
	icon   fyne.Resource
	title  string
	detail string
	run    func()
}

// palettePanelWidth / Height keep the overlay the same size on every page.
const (
	palettePanelWidth  = 640
	palettePanelHeight = 430
)

func (c *clientApp) buildPalette() *fyne.Container {
	c.paletteEntry = widget.NewEntry()
	c.paletteEntry.SetPlaceHolder(tr("ui.palette.placeholder", nil))
	c.paletteEntry.OnChanged = func(string) { c.refreshPalette() }
	c.paletteEntry.OnSubmitted = func(string) { c.runPaletteSelection() }
	closeBtn := plainButton(tr("ui.palette.close", nil), theme.CancelIcon(), "",
		widget.LowImportance, c.hidePalette, c.setHint)
	header := container.NewBorder(nil, nil, nil, closeBtn, c.paletteEntry)

	c.paletteList = newRowList(
		func() int { return len(c.paletteRows) }, 240, 240,
		func(id int, row *listRow) {
			if id >= len(c.paletteRows) {
				return
			}
			item := c.paletteRows[id]
			row.icon.SetResource(item.icon)
			row.name.SetText(item.title)
			row.meta.SetText(item.detail)
		},
	)
	c.paletteList.OnSelected = func(id widget.ListItemID) {
		if int(id) < len(c.paletteRows) {
			c.runPaletteRow(int(id))
		}
		c.paletteList.UnselectAll()
	}
	footer := c.note(tr("ui.palette.hint", nil))
	footer.Importance = widget.LowImportance
	body := container.NewBorder(header, footer, nil, nil, c.paletteList)
	panel := c.surface(container.NewPadded(body), "")

	dim := canvas.NewRectangle(color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 0x99})
	centered := container.NewCenter(container.NewGridWrap(
		fyne.NewSize(palettePanelWidth, palettePanelHeight), panel))
	stack := container.NewStack(dim, centered)
	stack.Hide()
	return stack
}

// showPalette opens the overlay with the cursor already in the search field.
func (c *clientApp) showPalette() {
	if c.palette == nil {
		return
	}
	c.paletteOpen = true
	if c.paletteEntry != nil {
		c.paletteEntry.SetText("")
	}
	c.refreshPalette()
	c.palette.Show()
	if c.window != nil && c.window.Canvas() != nil && c.paletteEntry != nil {
		c.window.Canvas().Focus(c.paletteEntry)
	}
}

func (c *clientApp) hidePalette() {
	if c.palette == nil {
		return
	}
	c.paletteOpen = false
	c.palette.Hide()
	if c.paletteEntry != nil {
		c.paletteEntry.SetText("")
	}
}

// refreshPalette rebuilds the rows for the current query: actions first, then
// matching files (or the recent ones when the field is empty).
func (c *clientApp) refreshPalette() {
	if c.paletteEntry == nil || c.paletteList == nil {
		return
	}
	query := strings.TrimSpace(c.paletteEntry.Text)
	rows := c.paletteActions(query)
	if query == "" {
		rows = append(rows, c.paletteRecent()...)
	} else {
		rows = append(rows, c.paletteFiles(query)...)
	}
	c.paletteRows = rows
	c.paletteList.Refresh()
}

// runPaletteSelection executes the first row: the natural target of Enter.
func (c *clientApp) runPaletteSelection() {
	if len(c.paletteRows) == 0 {
		return
	}
	c.runPaletteRow(0)
}

func (c *clientApp) runPaletteRow(index int) {
	if index < 0 || index >= len(c.paletteRows) {
		return
	}
	run := c.paletteRows[index].run
	c.hidePalette()
	if run != nil {
		run()
	}
}

// paletteActions lists the app verbs, filtered by the query.
func (c *clientApp) paletteActions(query string) []paletteRow {
	action := tr("ui.palette.action", nil)
	goTo := tr("ui.palette.goto", nil)
	rows := []paletteRow{
		{theme.ViewRefreshIcon(), tr("ui.action.sync_short", nil), action, c.onSync},
		{theme.MediaPauseIcon(), tr("ui.menu.pause_resume", nil), action, c.onPause},
		{theme.FolderOpenIcon(), tr("status.open_folder_btn", nil), action, c.openLocalFolder},
		{theme.SearchIcon(), tr("ui.menu.search", nil), action, c.focusSearch},
		{theme.HistoryIcon(), tr("ui.nav.activity", nil), goTo, func() { c.showSection(sectionActivity) }},
		{theme.FolderIcon(), tr("ui.nav.files", nil), goTo, func() { c.showSection(sectionFiles) }},
		{theme.WarningIcon(), tr("main_window.tab_conflicts", nil), goTo, func() { c.navigate(sectionFiles, filesTabConflicts) }},
		{theme.HistoryIcon(), tr("main_window.tab_history", nil), goTo, func() { c.navigate(sectionFiles, filesTabHistory) }},
		{theme.ConfirmIcon(), tr("main_window.tab_differences", nil), goTo, func() { c.navigate(sectionFiles, filesTabDifferences) }},
		{theme.StorageIcon(), tr("ui.nav.nas", nil), goTo, func() { c.showSection(sectionNAS) }},
		{theme.SettingsIcon(), tr("main_window.tab_settings", nil), goTo, func() { c.showSection(sectionSettings) }},
		{theme.ConfirmIcon(), tr("audit.run_now", nil), action, c.onAudit},
		{theme.ContentAddIcon(), tr("ui.action.add_mirror", nil), action, c.onAddMirror},
		{theme.DownloadIcon(), tr("ui.action.check_update", nil), action, c.onCheckUpdate},
		{theme.DocumentSaveIcon(), tr("ui.settings.config_export", nil), action, c.onExportConfig},
	}
	// Contextual actions: only when they can actually do something, so
	// the palette never lists no-ops.
	if c.cfg.Bool("virtual_files") {
		rows = append(rows, paletteRow{theme.ViewRefreshIcon(), tr("ui.virtual.mount_restart", nil), action, c.onVirtualMountRestart})
	}
	if c.selectedBrowse != "" {
		rows = append(rows,
			paletteRow{theme.DownloadIcon(), tr("ui.virtual.pin", nil), action, c.onBrowsePin},
			paletteRow{theme.StorageIcon(), tr("ui.virtual.evict", nil), action, c.onBrowseEvict},
		)
	}
	return filterPalette(rows, query)
}

// paletteFiles searches the same local index as Browse NAS.
func (c *clientApp) paletteFiles(query string) []paletteRow {
	entries, _, _ := c.currentSearchIndex()
	hits := searchEntries(entries, query, 6)
	rows := make([]paletteRow, 0, len(hits))
	for _, hit := range hits {
		relative := hit.Path
		name := path.Base(relative)
		folder := path.Dir(relative)
		if folder == "." {
			folder = ""
		}
		rows = append(rows, paletteRow{
			icon: theme.FileIcon(), title: name, detail: folder,
			run: func() { c.openContainingFolder(relative) },
		})
	}
	return rows
}

// paletteRecent offers the last touched files when the field is still empty.
func (c *clientApp) paletteRecent() []paletteRow {
	rows := make([]paletteRow, 0, 5)
	for _, item := range c.recent {
		if len(rows) >= 5 {
			break
		}
		relative := item.Path
		name, folder := splitPath(relative)
		rows = append(rows, paletteRow{
			icon: recentIcon(item.Kind), title: name, detail: folder,
			run: func() { c.openContainingFolder(relative) },
		})
	}
	return rows
}

// filterPalette keeps the rows whose title or detail contains every word of
// the query, using the same accent-insensitive matching as the file search.
func filterPalette(rows []paletteRow, query string) []paletteRow {
	words := strings.Fields(normalizeSearch(query))
	if len(words) == 0 {
		return rows
	}
	out := make([]paletteRow, 0, len(rows))
	for _, row := range rows {
		haystack := normalizeSearch(row.title + " " + row.detail)
		matched := true
		for _, word := range words {
			if !strings.Contains(haystack, word) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, row)
		}
	}
	return out
}
