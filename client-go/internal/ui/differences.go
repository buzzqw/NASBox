package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/integrity"
	"nasbox-go/internal/transfer"
)

// buildDifferencesPane shows what the last integrity audit found, in plain
// language and with a way to act on each entry. The audit compares the files
// on this PC with the digest the NAS recorded, so a difference is not
// necessarily an error: it can be a local change not uploaded yet, a stale
// report, or an old report that still lists folders the audit now excludes
// (.git, update channels). The raw report used to be shown as-is, which told
// the user nothing and offered no action.
func (c *clientApp) buildDifferencesPane() fyne.CanvasObject {
	c.diffSummary = widget.NewLabel("")
	c.diffSummary.Wrapping = fyne.TextWrapWord
	c.diffExplained = widget.NewLabel(tr("ui.differences.explain", nil))
	c.diffExplained.Wrapping = fyne.TextWrapWord
	c.diffExplained.Importance = widget.LowImportance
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
			row.meta.SetText(differenceKindShort(diff.Detail))
		},
	)
	c.diffList.OnSelected = func(id widget.ListItemID) {
		if int(id) < len(c.diffEntries) {
			c.showDifferenceDialog(c.diffEntries[id])
		}
		c.diffList.UnselectAll()
	}
	run := newHintButton(tr("audit.run_now", nil), theme.ViewRefreshIcon(),
		tr("audit.run_now_tooltip", nil), widget.LowImportance, c.onAudit, c.setHint)
	c.refreshDifferences()
	return container.NewBorder(
		container.NewVBox(
			c.diffSummary,
			c.diffExplained,
		),
		buttonRows(1, run), nil, nil, c.diffList,
	)
}

// differenceKindText translates the two codes the audit writes into a
// sentence a user can act on.
func differenceKindText(detail string) string {
	switch detail {
	case "missing_local":
		return tr("ui.differences.kind_missing", nil)
	case "content_mismatch", "":
		return tr("ui.differences.kind_content", nil)
	default:
		return detail
	}
}

// differenceKindShort is the one-line label used in the list; the dialog uses
// the full sentence.
func differenceKindShort(detail string) string {
	switch detail {
	case "missing_local":
		return tr("ui.differences.kind_missing_short", nil)
	case "content_mismatch", "":
		return tr("ui.differences.kind_content_short", nil)
	default:
		return detail
	}
}

// refreshDifferences reloads the last report from disk, hides internal paths
// and stale acknowledgements, and explains the outcome.
func (c *clientApp) refreshDifferences() {
	reports := integrity.Load()
	entries := make([]integrity.Difference, 0)
	hidden := 0
	summary := tr("audit.never", nil)
	when := ""
	stale := false
	if len(reports) > 0 {
		last := reports[len(reports)-1]
		finished := time.Unix(int64(last.FinishedAt), 0)
		c.diffAt = finished.Format("02/01 15:04")
		when = c.diffAt
		stale = time.Since(finished) > 24*time.Hour
		for _, diff := range last.Differences {
			// Old reports (and the Python client) did not apply the current
			// exclusions: hide .git, update channels, trash and the user's own
			// exclude patterns instead of asking about them.
			if integrity.IsExcludedBy(c.cfg, diff.Path) {
				hidden++
				continue
			}
			if c.ignoredDiffs[diff.Path] {
				continue
			}
			entries = append(entries, diff)
		}
		switch {
		case len(entries) == 0 && hidden > 0:
			summary = tr("ui.differences.none_real", map[string]any{
				"when": when, "count": formatCount(hidden),
			})
		case len(entries) == 0:
			summary = tr("audit.ok", map[string]any{
				"when":     when,
				"files":    formatCount(last.FilesChecked),
				"duration": fmt.Sprintf("%.0f", last.Duration),
			})
		default:
			summary = tr("ui.differences.summary", map[string]any{
				"when": when, "count": formatCount(len(entries)),
			})
			if hidden > 0 {
				summary += " · " + tr("ui.differences.hidden", map[string]any{"count": formatCount(hidden)})
			}
			if stale {
				summary += " · " + tr("ui.differences.stale", nil)
			}
		}
	}
	c.diffEntries = entries
	c.diffHidden = hidden
	if c.diffSummary != nil {
		c.diffSummary.SetText(summary)
	}
	if c.diffExplained != nil {
		if len(entries) > 0 {
			c.diffExplained.Show()
		} else {
			c.diffExplained.Hide()
		}
	}
	if c.diffList != nil {
		c.diffList.Refresh()
	}
	c.refreshNeeds()
}

// showDifferenceDialog explains one difference and offers the four honest
// ways out: verify it, take the NAS copy, send the local copy, or ignore it.
func (c *clientApp) showDifferenceDialog(diff integrity.Difference) {
	title := widget.NewLabelWithStyle(diff.Path, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.Wrapping = fyne.TextWrapWord
	kind := widget.NewLabel(differenceKindText(diff.Detail))
	kind.Wrapping = fyne.TextWrapWord
	local := widget.NewLabel(c.localFileDescription(diff.Path))
	local.Wrapping = fyne.TextWrapWord
	nas := widget.NewLabel(tr("ui.differences.nas_reading", nil))
	nas.Wrapping = fyne.TextWrapWord
	result := widget.NewLabel("")
	result.Wrapping = fyne.TextWrapWord

	verify := plainButton(tr("ui.differences.verify", nil), theme.ConfirmIcon(),
		tr("ui.differences.verify_hint", nil), widget.MediumImportance, func() {
			result.SetText(tr("ui.differences.verifying", nil))
			go func() {
				message := c.verifyDifference(diff.Path)
				fyne.Do(func() { result.SetText(message) })
			}()
		}, c.setHint)
	download := plainButton(tr("ui.differences.download", nil), theme.DownloadIcon(),
		tr("ui.differences.download_hint", nil), widget.MediumImportance, func() {
			c.startDownload(diff.Path)
		}, c.setHint)
	upload := plainButton(tr("ui.differences.upload", nil), theme.UploadIcon(),
		tr("ui.differences.upload_hint", nil), widget.MediumImportance, func() {
			localPath := filepath.Join(c.cfg.LocalRoot(), filepath.FromSlash(diff.Path))
			c.uploadPairs([]transfer.LocalUpload{{Local: localPath, Remote: diff.Path}})
		}, c.setHint)
	open := plainButton(tr("status.open_folder_btn", nil), theme.FolderOpenIcon(),
		tr("ui.differences.open_hint", nil), widget.LowImportance, func() {
			c.openContainingFolder(diff.Path)
		}, c.setHint)
	ignore := plainButton(tr("ui.differences.ignore", nil), theme.CancelIcon(),
		tr("ui.differences.ignore_hint", nil), widget.LowImportance, func() {
			if c.ignoredDiffs == nil {
				c.ignoredDiffs = map[string]bool{}
			}
			c.ignoredDiffs[diff.Path] = true
			c.refreshDifferences()
		}, c.setHint)

	content := container.NewVBox(
		title, kind, local, nas, result,
		container.NewHBox(verify, download, upload),
		container.NewHBox(open, ignore),
	)
	content.Resize(fyne.NewSize(560, content.MinSize().Height))
	dialog.ShowCustom(tr("ui.differences.detail_title", nil), tr("ui.action.close", nil), content, c.window)

	// Ask the NAS for its current copy in the background: one file only, so the
	// audit does not have to be repeated to see sizes and dates.
	go func() {
		states, err := c.client.FileStatesCurrent([]string{diff.Path})
		text := tr("ui.differences.nas_unknown", nil)
		if err == nil {
			if state, ok := states[diff.Path]; ok && state.Kind == "FILE" {
				text = tr("ui.differences.nas_state", map[string]any{
					"size": humanBytes(state.Size),
					"when": time.Unix(0, state.MTimeNS).Format("02/01 15:04"),
				})
			}
		}
		fyne.Do(func() { nas.SetText(text) })
	}()
}

// localFileDescription is "Su questo PC: 12 KB, 24/11 14:07" or the reason it
// cannot be read.
func (c *clientApp) localFileDescription(relative string) string {
	info, err := os.Stat(filepath.Join(c.cfg.LocalRoot(), filepath.FromSlash(relative)))
	if err != nil {
		return tr("ui.differences.local_missing", nil)
	}
	return tr("ui.differences.local_state", map[string]any{
		"size": humanBytes(info.Size()),
		"when": info.ModTime().Format("02/01 15:04"),
	})
}

// verifyDifference recomputes the local digest and compares it with the digest
// the NAS records now, without repeating the whole audit.
func (c *clientApp) verifyDifference(relative string) string {
	localPath := filepath.Join(c.cfg.LocalRoot(), filepath.FromSlash(relative))
	localDigest, err := integrity.HashFile(localPath)
	if err != nil {
		return tr("ui.differences.verify_local_error", map[string]any{"detail": err.Error()})
	}
	nasDigest, known, err := c.client.ManifestDigest(relative)
	if err != nil {
		return tr("ui.differences.verify_nas_error", map[string]any{"detail": err.Error()})
	}
	switch {
	case !known:
		return tr("ui.differences.verify_not_on_nas", nil)
	case nasDigest == localDigest:
		if c.ignoredDiffs == nil {
			c.ignoredDiffs = map[string]bool{}
		}
		c.ignoredDiffs[relative] = true
		return tr("ui.differences.verify_same", nil)
	default:
		return tr("ui.differences.verify_diff", nil)
	}
}
