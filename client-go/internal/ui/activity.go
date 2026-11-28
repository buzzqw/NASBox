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

// Activity used to be four tabs (Recent, Transfers, Waiting, Log) fed by the
// same event stream: the same "0 uploads, 0 downloads" line appeared in three
// of them, and only the Transfers list carried file names. It is now one
// timeline with a filter, so "what did it sync?" has one direct answer.
type activityFilter int

const (
	activityAll activityFilter = iota
	activityFiles
	activityProblems
	activityTech
)

// activityKind decides which filters an event belongs to.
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

func (c *clientApp) activityView() fyne.CanvasObject {
	c.activityRows = nil
	c.activityEvents = nil
	c.activityFilter = activityAll
	c.activityChips = map[activityFilter]*widget.Button{}

	c.activityHead = widget.NewLabel("")
	c.activityHead.Truncation = fyne.TextTruncateEllipsis
	c.activityHead.Importance = widget.LowImportance
	c.activityCount = widget.NewLabel("")
	c.activityCount.Importance = widget.LowImportance
	c.activityCount.Alignment = fyne.TextAlignTrailing
	c.activityEmpty = widget.NewLabel(tr("assurance.activity_empty", nil))
	c.activityEmpty.Importance = widget.LowImportance
	c.activityEmpty.Wrapping = fyne.TextWrapWord
	c.activityEmpty.Hide()

	c.activitySearch = widget.NewEntry()
	c.activitySearch.SetPlaceHolder(tr("ui.activity.search", nil))
	c.activitySearch.OnChanged = func(string) { c.refreshLogView() }

	c.logReload = newHintButton(tr("log.refresh_btn", nil), theme.ViewRefreshIcon(),
		tr("log.refresh_tooltip", nil), widget.LowImportance, func() {
			c.reloadLog()
			c.appendAction(tr("log.refresh_btn", nil))
		}, c.setHint)

	c.activityRetry = plainButton(lt("Riprova ora", "Retry now"), theme.ViewRefreshIcon(),
		lt("Riprova subito tutti i file in attesa", "Retry every waiting file right away"),
		widget.MediumImportance, func() {
			c.runner.RetryWaiting()
			c.appendAction(lt("Nuovo tentativo avviato per i file in attesa", "Retrying the waiting files"))
		}, c.setHint)
	c.activityRetry.Hide()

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

	chips := container.NewHBox(
		c.activityChip(activityAll, tr("ui.activity.all", nil)),
		c.activityChip(activityFiles, tr("ui.activity.files", nil)),
		c.activityChip(activityProblems, tr("ui.activity.problems", nil)),
		c.activityChip(activityTech, tr("ui.activity.tech", nil)),
		c.logReload,
	)
	header := container.NewVBox(
		container.NewBorder(nil, nil, nil, c.activityCount, c.activityHead),
		chips,
		c.activitySearch,
		container.NewHBox(c.activityRetry),
		c.tabTransferBox,
		c.activityEmpty,
	)
	c.activityBox = container.NewBorder(header, nil, nil, nil, c.activityList)
	c.setActivityFilter(activityAll)
	c.refreshActivityHead()
	c.refreshLogView()
	return c.activityBox
}

func (c *clientApp) activityChip(filter activityFilter, label string) *widget.Button {
	button := widget.NewButton(label, func() { c.setActivityFilter(filter) })
	button.Importance = widget.LowImportance
	c.activityChips[filter] = button
	return button
}

// setActivityFilter selects one chip. It replaces the old tab bar: the banner
// links and the keyboard shortcut still ask for "transfers", "waiting" and
// "log" by index, and navigate() maps them here.
func (c *clientApp) setActivityFilter(filter activityFilter) {
	c.activityFilter = filter
	for candidate, chip := range c.activityChips {
		if candidate == filter {
			chip.Importance = widget.HighImportance
		} else {
			chip.Importance = widget.LowImportance
		}
		chip.Refresh()
	}
	if c.activityRetry != nil {
		if filter == activityProblems {
			c.activityRetry.Show()
		} else {
			c.activityRetry.Hide()
		}
	}
	if c.logReload != nil {
		if filter == activityTech {
			c.logReload.Show()
		} else {
			c.logReload.Hide()
		}
	}
	// The live transfer card only makes sense where files are listed.
	if filter == activityProblems || filter == activityTech {
		c.setTabTransferActive(false)
	} else if _, active := c.transferActive(); active {
		c.setTabTransferActive(true)
	}
	if c.activityBox != nil {
		c.activityBox.Refresh()
	}
	if c.activityEmpty != nil {
		empty := tr("assurance.activity_empty", nil)
		switch filter {
		case activityFiles:
			empty = tr("ui.activity.empty_files", nil)
		case activityProblems:
			empty = tr("ui.activity.empty_problems", nil)
		case activityTech:
			empty = tr("ui.activity.empty_tech", nil)
		}
		c.activityEmpty.SetText(empty)
	}
	c.refreshActivity()
}

// refreshActivity recomputes the visible rows for the current filter.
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
	if c.activityCount != nil {
		c.activityCount.SetText(tr("ui.activity.count", map[string]any{
			"n": formatCount(len(c.activityRows)),
		}))
	}
	c.activityList.Refresh()
}

// buildActivityRows merges the three real sources (transferred files, user
// actions/problems, waiting files) into one newest-first list. The technical
// filter shows the diagnostics log instead, which keeps the raw detail.
func (c *clientApp) buildActivityRows() []logRow {
	now := time.Now()
	if c.activityFilter == activityTech {
		entries := c.logFiltered
		if c.activitySearch != nil && strings.TrimSpace(c.activitySearch.Text) == "" {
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

	rows := make([]logRow, 0, 64)
	if c.activityFilter == activityAll || c.activityFilter == activityFiles {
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
	if c.activityFilter == activityAll || c.activityFilter == activityProblems {
		for _, event := range c.activityEvents {
			if c.activityFilter == activityProblems && event.Kind != activityProblemKind {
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

	// Waiting files are pinned on top of "Problems" (and of "All"): they are
	// the one thing that needs a decision or a retry, and they have no event
	// time of their own.
	pinned := make([]logRow, 0, 8)
	if c.activityFilter == activityAll || c.activityFilter == activityProblems {
		// Deletions held back by a safety guard need a decision, not a retry.
		if held := len(engine.PendingDeletes.Paths()); held > 0 {
			pinned = append(pinned, logRow{
				Icon: theme.NewErrorThemedResource(theme.ErrorIcon()),
				Text: lt(
					fmt.Sprintf("%s file eliminati da questo PC sono ancora sul NAS: decidi dalla Home", formatCount(held)),
					fmt.Sprintf("%s files deleted from this PC are still on the NAS: decide from Home", formatCount(held))),
				When: lt("da decidere", "needs a decision"),
			})
		}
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

// refreshActivityHead is the one-line summary above the timeline: current
// state plus when the last sync completed. The 24h totals used to be repeated
// as an event on every pass; a status fact belongs here, once.
func (c *clientApp) refreshActivityHead() {
	if c.activityHead == nil {
		return
	}
	parts := []string{}
	if c.headerStatus != nil && strings.TrimSpace(c.headerStatus.Text) != "" {
		parts = append(parts, c.headerStatus.Text)
	}
	if !c.lastSyncAt.IsZero() {
		parts = append(parts, tr("ui.status.last_sync", map[string]any{
			"when": relativeTime(c.lastSyncAt, time.Now()),
		}))
	}
	c.activityHead.SetText(strings.Join(parts, " · "))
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
// under the "Problems" filter instead of scrolling away with the actions.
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
