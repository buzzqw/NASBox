package ui

import (
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"

	"nasbox-go/internal/remote"
)

// Rewind controls live in the History header (files.go): a date/time
// entry, a read-only preview computed by the server, and an execute
// button that only works on the previewed target after confirmation.

func (c *clientApp) onRewindPreview() {
	if c.rewindEntry == nil || c.rewindResult == nil {
		return
	}
	when, err := remote.ParseRewindTime(c.rewindEntry.Text)
	if err != nil {
		c.rewindReady = false
		c.rewindResult.SetText(tr("ui.rewind.invalid_date", nil))
		return
	}
	c.rewindResult.SetText(tr("ui.rewind.computing", nil))
	go func() {
		plan, err := c.client.RewindPlan(when.Unix(), "")
		fyne.Do(func() {
			if err != nil {
				c.rewindReady = false
				c.rewindResult.SetText(tr("ui.rewind.preview_failed", map[string]any{"detail": err}))
				return
			}
			c.rewindAt = plan.TargetTS
			c.rewindReady = true
			summary := tr("ui.rewind.preview_summary", map[string]any{
				"when":        when.In(time.Local).Format("2006-01-02 15:04"),
				"restore":     len(plan.Restores),
				"delete":      len(plan.Deletes),
				"unavailable": len(plan.Unavailable),
			})
			samples := []string{}
			for _, op := range plan.Restores {
				if len(samples) >= 6 {
					break
				}
				samples = append(samples, "↩ "+op.Path)
			}
			for _, p := range plan.Deletes {
				if len(samples) >= 6 {
					break
				}
				samples = append(samples, "✕ "+p)
			}
			if len(samples) > 0 {
				summary += "\n" + strings.Join(samples, "\n")
			}
			if len(plan.Unavailable) > 0 {
				summary += "\n" + tr("ui.rewind.unavailable_note", nil)
			}
			c.rewindResult.SetText(summary)
		})
	}()
}

func (c *clientApp) onRewindExecute() {
	if c.rewindResult == nil {
		return
	}
	if !c.rewindReady {
		c.rewindResult.SetText(tr("ui.rewind.preview_first", nil))
		return
	}
	dialog.ShowConfirm(
		tr("ui.rewind.confirm_title", nil),
		tr("ui.rewind.confirm_body", nil),
		func(ok bool) {
			if !ok {
				return
			}
			go func() {
				result, err := c.client.RewindExecute(c.rewindAt, c.store.DeviceID(), "")
				fyne.Do(func() {
					if err != nil {
						c.rewindResult.SetText(tr("ui.rewind.execute_failed", map[string]any{"detail": err}))
						c.appendLog(fmt.Sprintf("rewind: %v", err))
						return
					}
					summary := tr("ui.rewind.applied", map[string]any{
						"restored":    result.Restored,
						"deleted":     result.Deleted,
						"unavailable": result.Unavailable,
						"failed":      result.Failed,
					})
					c.rewindResult.SetText(summary)
					c.rewindReady = false
					c.appendAction(summary)
					c.refreshHistory()
					c.refreshBrowse()
					if c.runner != nil {
						c.runner.SyncNow()
					}
				})
			}()
		},
		c.window,
	)
}
