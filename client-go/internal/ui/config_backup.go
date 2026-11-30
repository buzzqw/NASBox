package ui

import (
	"io"
	"os"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/config"
)

func (c *clientApp) settingsConfigBackup() fyne.CanvasObject {
	title := widget.NewLabelWithStyle(tr("ui.settings.config_backup_title", nil), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	note := c.note(tr("ui.settings.config_backup_note", nil))
	export := newHintButton(tr("ui.settings.config_export", nil), theme.DocumentSaveIcon(),
		tr("ui.settings.config_export_hint", nil), widget.MediumImportance, c.onExportConfig, c.setHint)
	importButton := newHintButton(tr("ui.settings.config_import", nil), theme.FolderOpenIcon(),
		tr("ui.settings.config_import_hint", nil), widget.HighImportance, c.onImportConfig, c.setHint)
	return c.surface(container.NewVBox(title, note, buttonRows(2, export, importButton)), "")
}

func (c *clientApp) onExportConfig() {
	data, err := config.ExportConfig(c.cfg)
	if err != nil {
		dialog.ShowError(err, c.window)
		return
	}
	data = append(data, '\n')
	stamp := time.Now().Format("20060102-150405")
	fileDialog := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
		if err != nil {
			dialog.ShowError(err, c.window)
			return
		}
		if writer == nil {
			return
		}
		if _, err := writer.Write(data); err != nil {
			_ = writer.Close()
			dialog.ShowError(err, c.window)
			return
		}
		if err := writer.Close(); err != nil {
			dialog.ShowError(err, c.window)
			return
		}
		c.appendAction(tr("ui.settings.config_export_action", nil))
		dialog.ShowInformation(tr("ui.settings.config_export_done_title", nil),
			tr("ui.settings.config_export_done_body", nil), c.window)
	}, c.window)
	fileDialog.SetFileName("nasbox-config-" + stamp + ".json")
	fileDialog.Show()
}

func (c *clientApp) onImportConfig() {
	fileDialog := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil {
			dialog.ShowError(err, c.window)
			return
		}
		if reader == nil {
			return
		}
		data, readErr := io.ReadAll(reader)
		_ = reader.Close()
		if readErr != nil {
			dialog.ShowError(readErr, c.window)
			return
		}
		values, parseErr := config.ReadConfigBundle(data)
		if parseErr != nil {
			dialog.ShowError(parseErr, c.window)
			return
		}
		root, _ := values["local_root"].(string)
		nas, _ := values["nas_lan"].(string)
		if nas == "" {
			nas, _ = values["nas_wan"].(string)
		}
		mode, _ := values["sync_mode"].(string)
		body := tr("ui.settings.config_import_confirm_body", map[string]any{
			"count": len(values), "root": valueOrDash(root), "nas": valueOrDash(nas), "mode": valueOrDash(mode),
		})
		dialog.ShowConfirm(tr("ui.settings.config_import", nil), body, func(ok bool) {
			if !ok {
				return
			}
			wasPaused := c.runner != nil && c.runner.IsPaused()
			if c.runner != nil {
				c.runner.SetPaused(true)
			}
			backup, importErr := config.ImportConfig(c.cfg, data)
			if importErr != nil {
				if c.runner != nil {
					c.runner.SetPaused(wasPaused)
				}
				dialog.ShowError(importErr, c.window)
				return
			}
			message := tr("ui.settings.config_import_done_body", nil)
			if backup != "" {
				message += "\n" + tr("ui.settings.config_previous_backup", nil) + backup
			}
			c.appendAction(tr("ui.settings.config_import_action", nil))
			dialog.ShowInformation(tr("ui.settings.config_import_done_title", nil), message, c.window)
			if binary, err := os.Executable(); err == nil {
				time.AfterFunc(800*time.Millisecond, func() { c.restartSelf(binary) })
			}
		}, c.window)
	}, c.window)
	fileDialog.Show()
}
