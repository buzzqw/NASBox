package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
)

// Dialog wrappers for the panes that used to be Files tabs. Files is now a
// single browse pane; navigate() deep links open these dialogs instead, so
// no capability is lost. Each dialog is built once and tracked: reopening
// raises the existing instance (and refreshes it) instead of stacking
// copies that would reassign the shared pane widget fields.

// showConflictsDialog opens the conflicts pane as a dialog.
func (c *clientApp) showConflictsDialog() {
	if c.window == nil {
		return
	}
	if c.conflictsDlg != nil {
		c.refreshConflicts()
		c.conflictsDlg.Show()
		return
	}
	dlg := dialog.NewCustom(tr("main_window.tab_conflicts", nil), tr("ui.action.close", nil), c.buildConflictPane(), c.window)
	dlg.Resize(fyne.NewSize(760, 540))
	dlg.SetOnClosed(func() { c.conflictsDlg = nil })
	c.conflictsDlg = dlg
	c.refreshConflicts()
	dlg.Show()
}

// showDifferencesDialog opens the differences pane as a dialog, refreshed
// from the latest audit report before it is shown.
func (c *clientApp) showDifferencesDialog() {
	if c.window == nil {
		return
	}
	if c.differencesDlg != nil {
		c.refreshDifferences()
		c.differencesDlg.Show()
		return
	}
	dlg := dialog.NewCustom(tr("main_window.tab_differences", nil), tr("ui.action.close", nil), c.buildDifferencesPane(), c.window)
	dlg.Resize(fyne.NewSize(760, 540))
	dlg.SetOnClosed(func() { c.differencesDlg = nil })
	c.differencesDlg = dlg
	c.refreshDifferences()
	dlg.Show()
}

// showHistoryDialog opens the history pane as a dialog and reloads the
// version list once it is shown.
func (c *clientApp) showHistoryDialog() {
	if c.window == nil {
		return
	}
	if c.historyDlg != nil {
		c.refreshHistory()
		c.historyDlg.Show()
		return
	}
	dlg := dialog.NewCustom(tr("main_window.tab_history", nil), tr("ui.action.close", nil), c.buildHistoryPane(), c.window)
	dlg.Resize(fyne.NewSize(760, 540))
	dlg.SetOnClosed(func() { c.historyDlg = nil })
	c.historyDlg = dlg
	dlg.Show()
	c.refreshHistory()
}
