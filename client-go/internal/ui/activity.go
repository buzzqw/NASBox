package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/diagnostics"
	"nasbox-go/internal/engine"
)

// Activity is one timeline: the files that moved, the user's own actions and
// the few things that need a decision, newest first. Problems are pinned on
// top, so there is no filter to choose and no state to switch: what moved is
// the list, what needs you is the first row. The technical log is one click
// away and is never mixed into the everyday view.

// activityKind decides which rows can be pinned as "needs attention".
type activityKind int

const (
	activityActionKind activityKind = iota
	activityProblemKind
	activitySyncKind
)

// activityEvent is a user action, a problem or a completed sync. Transferred
// files are not duplicated here: they already live in c.recent, which is
// persisted in events.jsonl and survives restarts.
type activityEvent struct {
	Text string
	Path string
	Icon fyne.Resource
	Kind activityKind
	At   time.Time
}

const maxActivityEvents = 300

// Activity filters. "Everything" is the default; the others narrow the same
// timeline instead of hiding it behind a different screen.
const (
	activityFilterAll = iota
	activityFilterTransfers
	activityFilterWaiting
	activityFilterProblems
)

func (c *clientApp) activityView() fyne.CanvasObject {
	c.activityRows = nil
	c.activityEvents = nil
	c.activityTech = false

	c.activityEmpty = widget.NewLabel(tr("assurance.activity_empty", nil))
	c.activityEmpty.Importance = widget.LowImportance
	c.activityEmpty.Wrapping = fyne.TextWrapWord
	c.activityEmpty.Hide()

	c.activitySearch = widget.NewEntry()
	c.activitySearch.SetPlaceHolder(tr("ui.activity.search", nil))
	c.activitySearch.OnChanged = func(string) { c.refreshLogView() }

	c.activityRetry = plainButton(lt("Riprova ora", "Retry now"), theme.ViewRefreshIcon(),
		lt("Riprova subito tutti i file in attesa", "Retry every waiting file right away"),
		widget.MediumImportance, func() {
			c.runner.RetryWaiting()
			c.appendAction(lt("Nuovo tentativo avviato per i file in attesa", "Retrying the waiting files"))
		}, c.setHint)
	c.activityRetry.Hide()

	c.logReload = newHintButton(tr("log.refresh_btn", nil), theme.ViewRefreshIcon(),
		tr("log.refresh_tooltip", nil), widget.LowImportance, func() {
			c.reloadLog()
			c.appendAction(tr("log.refresh_btn", nil))
		}, c.setHint)
	c.logReload.Hide()

	labels := []string{
		tr("ui.activity.all", nil), tr("ui.activity.transfers", nil),
		tr("ui.activity.waiting", nil), tr("ui.activity.problems", nil),
	}
	c.activityFilterSelect = widget.NewSelect(labels, func(selected string) {
		for index, label := range labels {
			if label == selected {
				c.activityFilter = index
			}
		}
		c.refreshActivity()
	})
	c.activityFilterSelect.SetSelected(labels[activityFilterAll])

	c.activityToggle = plainButton(tr("ui.activity.tech", nil), theme.ListIcon(),
		tr("ui.activity.tech_hint", nil), widget.LowImportance,
		func() { c.setActivityTech(!c.activityTech) }, c.setHint)

	// The live transfer card appears at the top only while data is moving.
	c.tabTransfer = newTransferView()
	c.tabTransferIdle = widget.NewLabel(tr("ui.transfer.idle", nil))
	c.tabTransferIdle.Importance = widget.LowImportance
	c.tabTransferPane = c.surface(c.tabTransfer.content, "")
	c.tabTransferBox = container.NewVBox()

	c.activityList = newRowList(
		func() int { return len(c.activityRows) }, 220, 160,
		func(id int, row *listRow) {
			if id >= len(c.activityRows) {
				return
			}
			item := c.activityRows[id]
			row.icon.SetResource(item.Icon)
			row.name.SetText(item.Text)
			row.meta.SetText(item.When)
		},
	)
	c.activityList.OnSelected = func(id widget.ListItemID) {
		if int(id) < len(c.activityRows) && c.activityRows[id].Path != "" {
			c.openContainingFolder(c.activityRows[id].Path)
		}
		c.activityList.UnselectAll()
	}

	// One toolbar: search on the left, and on the right only the controls that
	// apply right now (retry if files are waiting, reload in the technical
	// log). The old chip row, the summary line and the item counter are gone:
	// they repeated what the sidebar and the list already say.
	toolbar := container.NewBorder(nil, nil, nil,
		container.NewHBox(minWidth(c.activityFilterSelect, 150), c.activityRetry, c.logReload, c.activityToggle),
		c.activitySearch)
	header := container.NewVBox(toolbar, c.tabTransferBox, c.activityEmpty)
	c.activityBox = container.NewBorder(header, nil, nil, nil, c.activityList)
	c.updateActivityTools()
	c.refreshLogView()
	return c.activityBox
}

// setActivityTech switches the same list between the everyday timeline and the
// raw technical log. It replaces the old "Tecnici" chip and the separate Log
// tab with a single toggle.
func (c *clientApp) setActivityTech(on bool) {
	c.activityTech = on
	if c.activityToggle != nil {
		if on {
			c.activityToggle.SetText(lt("Attività", "Activity"))
			c.activityToggle.SetIcon(theme.NavigateBackIcon())
		} else {
			c.activityToggle.SetText(tr("ui.activity.tech", nil))
			c.activityToggle.SetIcon(theme.ListIcon())
		}
	}
	c.updateActivityTools()
	if on {
		c.setTabTransferActive(false)
	} else if _, active := c.transferActive(); active {
		c.setTabTransferActive(true)
	}
	if c.activityEmpty != nil {
		if on {
			c.activityEmpty.SetText(tr("ui.activity.empty_tech", nil))
		} else {
			c.activityEmpty.SetText(tr("assurance.activity_empty", nil))
		}
	}
	c.refreshLogView()
	if c.activityBox != nil {
		c.activityBox.Refresh()
	}
}

// updateActivityTools shows only the controls that make sense right now.
func (c *clientApp) updateActivityTools() {
	if c.activityRetry != nil {
		if !c.activityTech && len(engine.Issues.Snapshot()) > 0 {
			c.activityRetry.Show()
		} else {
			c.activityRetry.Hide()
		}
	}
	if c.logReload != nil {
		if c.activityTech {
			c.logReload.Show()
		} else {
			c.logReload.Hide()
		}
	}
	if c.activityFilterSelect != nil {
		if c.activityTech {
			c.activityFilterSelect.Hide()
		} else {
			c.activityFilterSelect.Show()
		}
	}
}

// refreshActivity recomputes the visible rows.
func (c *clientApp) refreshActivity() {
	if c.activityList == nil {
		return
	}
	c.activityRows = c.buildActivityRows()
	if c.activityEmpty != nil {
		if len(c.activityRows) == 0 {
			c.activityEmpty.Show()
		} else {
			c.activityEmpty.Hide()
		}
	}
	if c.activityBox != nil {
		c.activityBox.Refresh()
	}
	c.activityList.Refresh()
}

// buildActivityRows merges the real sources (transferred files, user actions,
// waiting files) into one newest-first list, with the things that need a
// decision pinned on top. The technical mode shows the diagnostics log.
func (c *clientApp) buildActivityRows() []logRow {
	now := time.Now()
	if c.activityTech {
		entries := c.logFiltered
		if c.activitySearch == nil || strings.TrimSpace(c.activitySearch.Text) == "" {
			entries = c.logEntries
		}
		return buildLogRows(entries, now)
	}
	query := ""
	if c.activitySearch != nil {
		query = strings.ToLower(strings.TrimSpace(c.activitySearch.Text))
	}
	match := func(text string) bool {
		return query == "" || strings.Contains(strings.ToLower(text), query)
	}

	filter := c.activityFilter
	showTransfers := filter == activityFilterAll || filter == activityFilterTransfers
	showEvents := filter == activityFilterAll || filter == activityFilterProblems
	showProblems := filter == activityFilterAll || filter == activityFilterProblems
	showWaiting := filter == activityFilterAll || filter == activityFilterWaiting ||
		filter == activityFilterProblems

	rows := make([]logRow, 0, 64)
	if showTransfers {
		for _, item := range c.recent {
			name, folder := splitPath(item.Path)
			text := name + "  —  " + folder
			if !match(text) {
				continue
			}
			rows = append(rows, logRow{
				Icon: recentIcon(item.Kind), Text: text,
				When: relativeTime(item.At, now), Path: item.Path, At: item.At,
			})
		}
	}
	if showEvents {
		for _, event := range c.activityEvents {
			if filter == activityFilterProblems && event.Kind != activityProblemKind {
				continue
			}
			if !match(event.Text) {
				continue
			}
			rows = append(rows, logRow{
				Icon: event.Icon, Text: event.Text,
				When: relativeTime(event.At, now), Path: event.Path, At: event.At,
			})
		}
	}

	// Pinned on top: the one thing that needs a decision or a retry, and it
	// has no event time of its own.
	pinned := make([]logRow, 0, 8)
	if held := len(engine.PendingDeletes.Paths()); held > 0 && showProblems {
		pinned = append(pinned, logRow{
			Icon: theme.NewErrorThemedResource(theme.ErrorIcon()),
			Text: lt(
				fmt.Sprintf("%s file eliminati da questo PC sono ancora sul NAS: decidi dalla Home", formatCount(held)),
				fmt.Sprintf("%s files deleted from this PC are still on the NAS: decide from Home", formatCount(held))),
			When: lt("da decidere", "needs a decision"),
		})
	}
	if showWaiting {
		for _, issue := range engine.Issues.Snapshot() {
			text := issue.Path + "  —  " + humanIssueReason(issue)
			if !match(text) {
				continue
			}
			pinned = append(pinned, logRow{
				Icon: theme.NewWarningThemedResource(theme.WarningIcon()),
				Text: text, When: issueRetryText(issue, now), Path: issue.Path,
			})
		}
	}

	sort.SliceStable(rows, func(i, j int) bool { return rows[i].At.After(rows[j].At) })
	return append(pinned, rows...)
}

// recordActivity adds one event to the timeline.
func (c *clientApp) recordActivity(kind activityKind, icon fyne.Resource, text, path string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	event := activityEvent{Text: text, Path: path, Icon: icon, Kind: kind, At: time.Now()}
	fyne.Do(func() {
		c.activityEvents = append([]activityEvent{event}, c.activityEvents...)
		if len(c.activityEvents) > maxActivityEvents {
			c.activityEvents = c.activityEvents[:maxActivityEvents]
		}
		c.refreshActivity()
	})
}

// appendActivity records a user action ("paused", "folder copied", ...).
func (c *clientApp) appendActivity(line string) {
	c.recordActivity(activityActionKind, theme.InfoIcon(), line, "")
}

// appendProblem records something that needs attention, so it stays visible
// above the moving files instead of scrolling away with them.
func (c *clientApp) appendProblem(line string) {
	c.recordActivity(activityProblemKind, theme.NewErrorThemedResource(theme.ErrorIcon()), line, "")
}

// appendSync records a completed pass that moved at least one file. Passes
// that moved nothing are not recorded at all (see engine.Runner.emitCounts).
func (c *clientApp) appendSync(line string) {
	c.recordActivity(activitySyncKind, theme.ViewRefreshIcon(), line, "")
}

// logSearchFilter applies the search box to the technical entries.
func (c *clientApp) logSearchFilter() []diagnostics.Entry {
	query := ""
	if c.activitySearch != nil {
		query = c.activitySearch.Text
	}
	return diagnostics.Filter(c.logEntries, "", query)
}
