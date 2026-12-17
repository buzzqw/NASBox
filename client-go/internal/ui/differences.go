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
	c.diffProgress = widget.NewLabel("")
	c.diffProgress.Wrapping = fyne.TextWrapWord
	c.diffProgress.Importance = widget.LowImportance
	c.diffProgress.Hide()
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
	resolveAll := newHintButton(tr("ui.differences.resolve_all", nil), theme.ConfirmIcon(),
		tr("ui.differences.resolve_all_hint", nil), widget.HighImportance, c.showBulkDifferenceDialog, c.setHint)
	run := newHintButton(tr("audit.run_now", nil), theme.ViewRefreshIcon(),
		tr("audit.run_now_tooltip", nil), widget.MediumImportance, c.onAudit, c.setHint)
	syncNow := newHintButton(tr("ui.action.sync_short", nil), theme.ViewRefreshIcon(),
		tr("ui.differences.sync_hint", nil), widget.LowImportance, c.onSync, c.setHint)
	c.refreshDifferences()
	return container.NewBorder(
		container.NewVBox(
			c.diffSummary,
			c.diffExplained,
			c.diffProgress,
		),
		buttonRows(3, resolveAll, run, syncNow), nil, nil, c.diffList,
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
			text := tr("ui.differences.explain", nil)
			if stale {
				text = tr("ui.differences.explain_stale", map[string]any{"when": when})
			}
			c.diffExplained.SetText(text)
			c.diffExplained.Show()
		} else {
			c.diffExplained.Hide()
		}
	}
	if c.diffProgress != nil && !c.auditRunning {
		c.diffProgress.Hide()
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
			c.markDifferencesResolved([]string{diff.Path})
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
		fyne.Do(func() { c.markDifferencesResolved([]string{relative}) })
		return tr("ui.differences.verify_same", nil)
	default:
		return tr("ui.differences.verify_diff", nil)
	}
}

// showBulkDifferenceDialog is the "what do I do with all of these?" answer:
// re-run the audit, let the normal sync decide, force one side, or ignore the
// report. It exists because a list of 93 files with only per-row actions is
// not a solution.
func (c *clientApp) showBulkDifferenceDialog() {
	count := len(c.diffEntries)
	if count == 0 {
		return
	}
	body := widget.NewLabel(tr("ui.differences.bulk_body", map[string]any{"count": formatCount(count)}))
	body.Wrapping = fyne.TextWrapWord
	var dlg *dialog.CustomDialog
	content := container.NewVBox(
		body,
		plainButton(tr("ui.differences.bulk_sync", nil), theme.ViewRefreshIcon(),
			tr("ui.differences.bulk_sync_hint", nil), widget.HighImportance, func() {
				dlg.Hide()
				c.onSync()
			}, c.setHint),
		plainButton(tr("ui.differences.bulk_upload", nil), theme.UploadIcon(),
			tr("ui.differences.bulk_upload_hint", nil), widget.MediumImportance, func() {
				dlg.Hide()
				c.confirmBulkUpload()
			}, c.setHint),
		plainButton(tr("ui.differences.bulk_download", nil), theme.DownloadIcon(),
			tr("ui.differences.bulk_download_hint", nil), widget.MediumImportance, func() {
				dlg.Hide()
				c.confirmBulkDownload()
			}, c.setHint),
		plainButton(tr("ui.differences.ignore_all", nil), theme.CancelIcon(),
			tr("ui.differences.ignore_all_hint", nil), widget.LowImportance, func() {
				dlg.Hide()
				c.ignoreAllDifferences()
			}, c.setHint),
	)
	dlg = dialog.NewCustom(tr("ui.differences.bulk_title", nil), tr("ui.action.close", nil), content, c.window)
	dlg.Resize(fyne.NewSize(560, content.MinSize().Height+120))
	dlg.Show()
}

// bulkUploads builds the local/remote pairs that can actually be uploaded.
func (c *clientApp) bulkUploads() []transfer.LocalUpload {
	uploads := make([]transfer.LocalUpload, 0, len(c.diffEntries))
	for _, diff := range c.diffEntries {
		local := filepath.Join(c.cfg.LocalRoot(), filepath.FromSlash(diff.Path))
		if info, err := os.Stat(local); err == nil && info.Mode().IsRegular() {
			uploads = append(uploads, transfer.LocalUpload{Local: local, Remote: diff.Path})
		}
	}
	return uploads
}

func (c *clientApp) confirmBulkUpload() {
	uploads := c.bulkUploads()
	if len(uploads) == 0 {
		dialog.ShowInformation(tr("ui.differences.bulk_upload", nil),
			tr("ui.differences.nothing_to_upload", nil), c.window)
		return
	}
	paths := make([]string, 0, len(uploads))
	for _, upload := range uploads {
		paths = append(paths, upload.Remote)
	}
	dialog.ShowConfirm(tr("ui.differences.bulk_upload_title", map[string]any{"count": formatCount(len(uploads))}),
		tr("ui.differences.bulk_upload_body", map[string]any{"count": formatCount(len(uploads))}),
		func(ok bool) {
			if !ok {
				return
			}
			c.uploadBatch(uploads, 0, func(success bool) {
				if success {
					c.markDifferencesResolved(paths)
				}
			})
		}, c.window)
}

func (c *clientApp) confirmBulkDownload() {
	paths := make([]string, 0, len(c.diffEntries))
	for _, diff := range c.diffEntries {
		paths = append(paths, diff.Path)
	}
	if len(paths) == 0 {
		return
	}
	dialog.ShowConfirm(tr("ui.differences.bulk_download_title", map[string]any{"count": formatCount(len(paths))}),
		tr("ui.differences.bulk_download_body", map[string]any{"count": formatCount(len(paths))}),
		func(ok bool) {
			if !ok {
				return
			}
			c.downloadDifferences(paths)
		}, c.window)
}

// downloadDifferences takes the NAS copy of every listed file, one after the
// other (the backend fetches one path at a time), and reports the outcome.
func (c *clientApp) downloadDifferences(paths []string) {
	if c.diffProgress != nil {
		c.diffProgress.SetText(tr("ui.differences.bulk_progress", map[string]any{
			"done": "0", "total": formatCount(len(paths)),
		}))
		c.diffProgress.Show()
	}
	go func() {
		failed := 0
		resolved := make([]string, 0, len(paths))
		for index, path := range paths {
			fyne.Do(func() {
				if c.diffProgress != nil {
					c.diffProgress.SetText(tr("ui.differences.bulk_progress", map[string]any{
						"done": formatCount(index + 1), "total": formatCount(len(paths)),
					}))
				}
			})
			if err := transfer.DownloadRemotePath(c.client, c.syncTransfers(), path); err != nil {
				failed++
				continue
			}
			resolved = append(resolved, path)
		}
		fyne.Do(func() {
			if c.diffProgress != nil {
				c.diffProgress.Hide()
			}
			c.appendAction(tr("ui.differences.bulk_download_done", map[string]any{
				"count": formatCount(len(resolved)), "failed": formatCount(failed),
			}))
			c.markDifferencesResolved(resolved)
			c.refreshBrowse()
			c.refreshStats()
		})
	}()
}

// ignoreAllDifferences hides the current report entries until the next audit.
func (c *clientApp) ignoreAllDifferences() {
	paths := make([]string, 0, len(c.diffEntries))
	for _, diff := range c.diffEntries {
		paths = append(paths, diff.Path)
	}
	c.markDifferencesResolved(paths)
}

// markDifferencesResolved retires the entries we just fixed (or ignored), so
// the list reflects the action immediately instead of waiting for an audit.
// The retirement is also written to the last report on disk: keeping it only
// in memory brought the same entries back at every GUI restart, which made
// a resolved warning look unresolvable. The next audit writes a fresh
// report, so anything that really is still different is listed again.
func (c *clientApp) markDifferencesResolved(paths []string) {
	if c.ignoredDiffs == nil {
		c.ignoredDiffs = map[string]bool{}
	}
	for _, path := range paths {
		c.ignoredDiffs[path] = true
	}
	_ = integrity.RetireDifferences(paths)
	c.refreshDifferences()
}
