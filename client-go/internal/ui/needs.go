package ui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/engine"
)

// "Cosa richiede te" is the one place that answers the question the hero banner
// used to answer wrongly: the app could say "Tutto sincronizzato" with three
// conflicts and a pending deletion decision on screen. Every source that needs
// a decision is summarised here, with the action that resolves it.

type need struct {
	icon         fyne.Resource
	text         string
	action       string // empty: the decision lives in the card below (held deletes)
	onTap        func() // used by the row button and by the banner when it is first
	secondary    string
	secondaryTap func()
}

// needText picks the singular or plural catalogue entry.
func needText(key string, count int) string {
	if count == 1 {
		return tr(key+"_one", nil)
	}
	return tr(key, map[string]any{"count": formatCount(count)})
}

// needs lists what waits for the user, most urgent first. It reads only UI
// state and must be called on the UI thread.
func (c *clientApp) needs() []need {
	rows := make([]need, 0, 4)
	if count := len(c.confGroups); count > 0 {
		rows = append(rows, need{
			icon: theme.WarningIcon(), text: needText("ui.needs.conflicts", count),
			action: tr("ui.needs.resolve", nil),
			onTap:  func() { c.navigate(sectionFiles, filesTabConflicts) },
		})
	}
	if count := len(engine.PendingDeletes.Paths()); count > 0 {
		rows = append(rows, need{
			icon: theme.DeleteIcon(), text: needText("ui.needs.held", count),
			onTap: func() { c.showSection(sectionStatus) },
		})
	}
	if count := len(engine.Issues.Snapshot()); count > 0 {
		rows = append(rows, need{
			icon: theme.ViewRefreshIcon(), text: needText("ui.needs.waiting", count),
			action:    tr("ui.needs.retry", nil),
			onTap:     func() { c.runner.RetryWaiting() },
			secondary: lt("Vedi elenco", "See list"),
			secondaryTap: func() {
				c.navigate(sectionActivity, activityTimeline)
			},
		})
	}
	if c.cfg.Bool("virtual_files") && c.virtualMountState > 0 {
		key := "ui.virtual.mount_inactive"
		if c.virtualMountState == 2 {
			key = "ui.virtual.mount_stale"
		}
		rows = append(rows, need{
			icon: theme.WarningIcon(), text: tr(key, nil),
			action: tr("ui.virtual.mount_restart", nil),
			onTap:  c.onVirtualMountRestart,
		})
	}
	if count := len(c.diffEntries); count > 0 {
		text := needText("ui.needs.differences", count)
		if c.diffAt != "" {
			text += " · " + tr("ui.needs.report_when", map[string]any{"when": c.diffAt})
		}
		rows = append(rows, need{
			icon: theme.ConfirmIcon(), text: text,
			action:       tr("ui.needs.see", nil),
			onTap:        func() { c.navigate(sectionFiles, filesTabDifferences) },
			secondary:    tr("ui.needs.rerun", nil),
			secondaryTap: c.onAudit,
		})
	}
	return rows
}

// needsSummary is the sentence shown in the hero when something needs the user.
func (c *clientApp) needsSummary() string {
	rows := c.needs()
	if len(rows) == 0 {
		return ""
	}
	parts := make([]string, 0, len(rows))
	for _, row := range rows {
		parts = append(parts, row.text)
	}
	return strings.Join(parts, " · ")
}

// firstNeed is the banner action: it opens the first (most urgent) item.
func (c *clientApp) firstNeed() {
	for _, row := range c.needs() {
		if row.onTap != nil {
			row.onTap()
			return
		}
	}
}

// buildNeedsCard creates the card once; refreshNeeds fills and shows it.
func (c *clientApp) buildNeedsCard() fyne.CanvasObject {
	c.needsTitle = widget.NewLabelWithStyle(tr("ui.needs.title", nil),
		fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	c.needsHint = c.note(tr("ui.needs.hint", nil))
	c.needsHint.Importance = widget.LowImportance
	c.needsRows = container.NewVBox()
	card := c.surface(container.NewVBox(c.needsTitle, c.needsHint, c.needsRows), theme.ColorNameWarning)
	c.needsCard = container.NewVBox(card)
	c.needsCard.Hide()
	return c.needsCard
}

// refreshNeeds rebuilds the rows and lets the hero reflect them. Every source
// of "needs" calls it when it changes, so the two can never disagree.
func (c *clientApp) refreshNeeds() {
	if c.needsRows == nil {
		return
	}
	rows := c.needs()
	objects := make([]fyne.CanvasObject, 0, len(rows)*2)
	for index, row := range rows {
		if index > 0 {
			objects = append(objects, widget.NewSeparator())
		}
		icon := widget.NewIcon(theme.NewPrimaryThemedResource(row.icon))
		label := widget.NewLabel(row.text)
		label.Wrapping = fyne.TextWrapWord
		var right fyne.CanvasObject
		buttons := make([]fyne.CanvasObject, 0, 2)
		if row.action != "" && row.onTap != nil {
			buttons = append(buttons, plainButton(row.action, nil, "", widget.LowImportance, row.onTap, c.setHint))
		}
		if row.secondary != "" && row.secondaryTap != nil {
			buttons = append(buttons, plainButton(row.secondary, nil, "", widget.LowImportance, row.secondaryTap, c.setHint))
		}
		if len(buttons) > 0 {
			right = container.NewHBox(buttons...)
		}
		objects = append(objects, container.NewBorder(nil, nil, icon, right, label))
	}
	c.needsRows.Objects = objects
	c.needsRows.Refresh()
	if len(rows) == 0 {
		c.needsCard.Hide()
	} else {
		c.needsCard.Show()
	}
	if c.homeBox != nil {
		c.homeBox.Refresh()
	}
	c.renderStatus()
}
