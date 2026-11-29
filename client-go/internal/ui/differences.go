package ui

import (
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/integrity"
)

// buildDifferencesPane is the list opened by the "Differences found" tile on
// the home page. It shows the paths of the last integrity audit, not the
// integrity settings: those stay in Settings for people who want to tune them.
func (c *clientApp) buildDifferencesPane() fyne.CanvasObject {
	c.diffSummary = widget.NewLabel("")
	c.diffSummary.Wrapping = fyne.TextWrapWord
	c.diffList = newRowList(
		func() int { return len(c.diffEntries) }, 220, 150,
		func(id int, row *listRow) {
			if id >= len(c.diffEntries) {
				return
			}
			diff := c.diffEntries[id]
			row.icon.SetResource(theme.WarningIcon())
			name, folder := splitPath(diff.Path)
			row.name.SetText(name + "  —  " + folder)
			row.meta.SetText(diff.Detail)
		},
	)
	run := newHintButton(tr("audit.run_now", nil), theme.ViewRefreshIcon(),
		tr("audit.run_now_tooltip", nil), widget.LowImportance, c.onAudit, c.setHint)
	c.refreshDifferences()
	return container.NewBorder(
		container.NewVBox(
			c.sectionTitle("", tr("ui.differences.note", nil)),
			c.diffSummary,
		),
		buttonRows(1, run), nil, nil, c.diffList,
	)
}

// refreshDifferences reloads the last report from disk. It is cheap (a small
// local JSON file) and runs after every audit through refreshStats.
func (c *clientApp) refreshDifferences() {
	reports := integrity.Load()
	entries := []integrity.Difference(nil)
	summary := tr("audit.never", nil)
	if len(reports) > 0 {
		last := reports[len(reports)-1]
		entries = last.Differences
		when := relativeTime(time.Unix(int64(last.FinishedAt), 0), time.Now())
		if len(entries) == 0 {
			summary = tr("audit.ok", map[string]any{
				"when":     when,
				"files":    formatCount(last.FilesChecked),
				"duration": fmt.Sprintf("%.0f", last.Duration),
			})
		} else {
			summary = tr("audit.differences", map[string]any{
				"when":  when,
				"count": formatCount(len(entries)),
			})
		}
	}
	c.diffEntries = entries
	if c.diffSummary != nil {
		c.diffSummary.SetText(summary)
	}
	if c.diffList != nil {
		c.diffList.Refresh()
	}
	c.refreshNeeds()
}
