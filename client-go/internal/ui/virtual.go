package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/engine"
	"nasbox-go/internal/remote"
	"nasbox-go/internal/transfer"
)

// virtualMountpoint is the user-visible folder of the virtual mount:
// the migrated user folder in phase-3 mode, the sibling -virtual folder
// in transitional mode.
func (c *clientApp) virtualMountpoint() string {
	if vm := c.cfg.String("virtual_mountpoint"); strings.TrimSpace(vm) != "" {
		return vm
	}
	return c.cfg.LocalRoot() + "-virtual"
}

// onBrowsePin materializes the selected file/folder into the backing
// tree ("keep on this PC"): downloads through the normal transfer
// backend, then drops the virtual-only registry rows so the engine
// treats the files as regular materialized copies from here on.
func (c *clientApp) onBrowsePin() {
	if c.selectedBrowse == "" {
		return
	}
	c.pinPath(c.joinBrowsePath(c.selectedBrowse))
}

// onBrowseFolderPin pins the folder currently shown in Browse (the
// navigation header buttons, as opposed to the selection buttons).
func (c *clientApp) onBrowseFolderPin() {
	relative := c.browsePath
	if relative == "" {
		dialog.ShowConfirm(tr("ui.virtual.pin_all_title", nil), tr("ui.virtual.pin_all_body", nil), func(ok bool) {
			if ok {
				c.pinPath("")
			}
		}, c.window)
		return
	}
	c.pinPath(relative)
}

func (c *clientApp) pinPath(relative string) {
	c.downloadMu.Lock()
	if c.downloadBusy {
		c.downloadMu.Unlock()
		return
	}
	c.downloadBusy, c.downloadPath = true, relative
	c.downloadMu.Unlock()
	if c.browsePinBtn != nil {
		c.browsePinBtn.Disable()
	}
	go func() {
		err := transfer.DownloadRemotePath(c.client, c.syncTransfers(), relative)
		if err == nil && c.store != nil {
			// Registry rows must go only AFTER the files are safely in
			// the backing tree; dropping them earlier would let a
			// concurrent pass read the absence as a deletion.
			if entries, snapErr := c.store.EntrySnapshot(c.cfg.LocalRepositoryID()); snapErr == nil {
				for _, target := range engine.ExpandEvictTargets(entries, []string{relative}) {
					_ = c.store.DeleteVirtualOnly(c.cfg.LocalRepositoryID(), target)
				}
			}
		}
		fyne.Do(func() {
			c.finishDownload()
			if err != nil {
				c.showDownloadNotice(tr("browse.download_failed_title", nil) + ": " + err.Error())
				c.appendLog(fmt.Sprintf("pin %s: %v", relative, err))
				return
			}
			c.showDownloadNotice(tr("ui.virtual.pin_done", map[string]any{"path": relative}))
			c.appendAction(tr("ui.virtual.pin_done", map[string]any{"path": relative}))
			c.refreshBrowse()
			if c.runner != nil {
				c.runner.SyncNow()
			}
		})
	}()
}

// onBrowseEvict makes the selected file/folder online-only: removes the
// backing copies without touching the NAS (see engine.EvictVirtualFiles).
func (c *clientApp) onBrowseEvict() {
	if c.selectedBrowse == "" {
		return
	}
	c.evictPath(c.joinBrowsePath(c.selectedBrowse))
}

// onBrowseFolderEvict evicts the folder currently shown in Browse.
func (c *clientApp) onBrowseFolderEvict() {
	relative := c.browsePath
	if relative == "" {
		dialog.ShowConfirm(tr("ui.virtual.evict_all_title", nil), tr("ui.virtual.evict_all_body", nil), func(ok bool) {
			if ok {
				c.evictPath("")
			}
		}, c.window)
		return
	}
	c.evictPath(relative)
}

func (c *clientApp) evictPath(relative string) {
	if !c.cfg.Bool("virtual_files") {
		c.showDownloadNotice(tr("ui.virtual.not_enabled", nil))
		c.appendLog(tr("ui.virtual.not_enabled", nil))
		return
	}
	if c.store == nil {
		return
	}
	go func() {
		entries, err := c.store.EntrySnapshot(c.cfg.LocalRepositoryID())
		if err != nil {
			fyne.Do(func() { c.showDownloadNotice(err.Error()) })
			return
		}
		targets := engine.ExpandEvictTargets(entries, []string{relative})
		done, failures := engine.EvictVirtualFiles(c.cfg, c.store, targets)
		fyne.Do(func() {
			summary := tr("ui.virtual.evict_done", map[string]any{
				"count": len(done), "failed": len(failures),
			})
			c.showDownloadNotice(summary)
			c.appendAction(summary)
			if len(failures) > 0 {
				for rel, reason := range failures {
					c.appendLog(fmt.Sprintf("evict %s: %s", rel, reason))
				}
			}
			c.refreshBrowse()
		})
	}()
}

// fileRowMenu builds the right-click menu for one Browse/Search row:
// open it, keep it on this PC, make it online-only, see its previous
// versions, or rewind just this path to a past date.
func (c *clientApp) fileRowMenu(relative string, isDir bool) []*fyne.MenuItem {
	items := []*fyne.MenuItem{}
	if isDir {
		items = append(items, fyne.NewMenuItem(tr("status.open_folder_btn", nil), func() {
			c.browseTo(relative)
		}))
	} else {
		items = append(items, fyne.NewMenuItem(tr("ui.virtual.open", nil), func() {
			c.openFile(relative)
		}))
	}
	items = append(items, fyne.NewMenuItem(tr("ui.virtual.pin", nil), func() {
		c.pinPath(relative)
	}))
	if c.cfg != nil && c.cfg.Bool("virtual_files") {
		items = append(items, fyne.NewMenuItem(tr("ui.virtual.evict", nil), func() {
			c.evictPath(relative)
		}))
	}
	if !isDir {
		items = append(items, fyne.NewMenuItem(tr("ui.versions.button", nil), func() {
			c.showFileVersions(relative)
		}))
	}
	items = append(items, fyne.NewMenuItem(tr("ui.virtual.rewind_to_date", nil), func() {
		c.showPathRewindDialog(relative)
	}))
	return items
}

// showPathRewindDialog rewinds a single path to a past date: the scoped
// counterpart of the whole-tree rewind in rewind.go. The server computes
// the preview for onlyPath, and only a successful preview enables the
// destructive restore (after confirmation).
func (c *clientApp) showPathRewindDialog(relative string) {
	relative = strings.Trim(relative, "/")
	if relative == "" || relative == "." {
		// An empty scope here would silently widen to a whole-tree
		// rewind (the server treats "" as no filter) — refuse it.
		c.appendLog("rewind: percorso vuoto, dialogo annullato")
		return
	}
	title := widget.NewLabelWithStyle(valueOrDash(relative), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.Truncation = fyne.TextTruncateEllipsis
	dateEntry := widget.NewEntry()
	dateEntry.SetPlaceHolder(tr("ui.rewind.placeholder", nil))
	result := widget.NewLabel(tr("ui.rewind.intro", nil))
	result.Wrapping = fyne.TextWrapWord

	ready := false
	var targetTS int64
	var executeBtn *widget.Button
	var previewBtn *widget.Button

	// Date picker: real journal dates for this path, from the server.
	// Typing a date in the entry below still works and wins over the pick.
	var dateOptions []remote.RewindDateOption
	dateSelect := widget.NewSelect(nil, func(string) {
		ready = false
		if executeBtn != nil {
			executeBtn.Disable()
		}
	})
	dateSelect.PlaceHolder = tr("ui.rewind.pick_date", nil)

	preview := func() {
		when, err := rewindTimeChoice(dateEntry.Text, dateSelect.Selected, dateOptions)
		if err != nil {
			ready = false
			executeBtn.Disable()
			result.SetText(tr("ui.rewind.invalid_date", nil))
			return
		}
		ready = false
		executeBtn.Disable()
		previewBtn.Disable()
		result.SetText(tr("ui.rewind.computing", nil))
		go func() {
			plan, err := c.client.RewindPlan(when.Unix(), relative)
			fyne.Do(func() {
				previewBtn.Enable()
				if err != nil {
					ready = false
					executeBtn.Disable()
					result.SetText(tr("ui.rewind.preview_failed", map[string]any{"detail": err}))
					return
				}
				if c.store == nil {
					c.appendLog(fmt.Sprintf("rewind %s: local store unavailable", relative))
					return
				}
				targetTS = plan.TargetTS
				ready = true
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
				result.SetText(summary)
				executeBtn.Enable()
			})
		}()
	}
	previewBtn = widget.NewButtonWithIcon(tr("ui.rewind.preview", nil), theme.SearchIcon(), preview)
	executeBtn = widget.NewButtonWithIcon(tr("ui.rewind.restore", nil), theme.HistoryIcon(), func() {
		if !ready {
			result.SetText(tr("ui.rewind.preview_first", nil))
			return
		}
		if c.store == nil {
			executeBtn.Disable()
			c.appendLog(fmt.Sprintf("rewind %s: local store unavailable", relative))
			return
		}
		ts := targetTS
		device := c.store.DeviceID()
		dialog.ShowConfirm(
			tr("ui.rewind.confirm_title", nil),
			tr("ui.rewind.confirm_body", nil),
			func(ok bool) {
				if !ok {
					return
				}
				executeBtn.Disable()
				go func() {
					outcome, err := c.client.RewindExecute(ts, device, relative)
					fyne.Do(func() {
						if err != nil {
							result.SetText(tr("ui.rewind.execute_failed", map[string]any{"detail": err}))
							c.appendLog(fmt.Sprintf("rewind %s: %v", relative, err))
							if ready {
								executeBtn.Enable()
							}
							return
						}
						summary := tr("ui.rewind.applied", map[string]any{
							"restored":    outcome.Restored,
							"deleted":     outcome.Deleted,
							"unavailable": outcome.Unavailable,
							"failed":      outcome.Failed,
						})
						result.SetText(summary)
						ready = false
						executeBtn.Disable()
						c.appendAction(summary)
						c.refreshBrowse()
						if c.runner != nil {
							c.runner.SyncNow()
						}
					})
				}()
			},
			c.window,
		)
	})
	executeBtn.Importance = widget.DangerImportance
	executeBtn.Disable()
	dateEntry.OnSubmitted = func(string) { preview() }
	dateEntry.OnChanged = func(string) {
		ready = false
		executeBtn.Disable()
	}

	content := container.NewVBox(
		title,
		widget.NewLabel(tr("ui.rewind.pick_date", nil)),
		container.NewHBox(minWidth(dateSelect, 260)),
		widget.NewLabel(tr("ui.rewind.or_type_date", nil)),
		container.NewHBox(minWidth(dateEntry, 240), previewBtn, executeBtn),
		result,
	)
	dlg := dialog.NewCustom(tr("ui.virtual.rewind_title", map[string]any{"path": relative}),
		tr("ui.action.close", nil), content, c.window)
	dlg.Resize(fyne.NewSize(560, 400))
	dlg.Show()
	c.fetchRewindDates(relative, func(opts []remote.RewindDateOption) {
		dateOptions = opts
		dateSelect.SetOptions(rewindDateLabels(opts))
	})
}

// mountState probes the virtual mount without ever blocking the UI on a
// dead FUSE connection: mountinfo answers instantly, and the responsive
// probe runs in its own goroutine with a hard timeout.
func (c *clientApp) mountState() (mounted, responsive bool) {
	mountpoint := c.virtualMountpoint()
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false, false
	}
	// mountinfo escapes spaces as \040; compare against both raw and escaped.
	escaped := strings.ReplaceAll(mountpoint, " ", "\\040")
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, " "+escaped+" ") {
			mounted = true
			break
		}
	}
	if !mounted {
		return false, false
	}
	done := make(chan bool, 1)
	go func() {
		_, err := os.ReadDir(mountpoint)
		done <- err == nil
	}()
	select {
	case responsive = <-done:
	case <-time.After(2 * time.Second):
		responsive = false
	}
	return mounted, responsive
}

// refreshVirtualMountLabel updates the NAS-tab mount indicator and the
// cached state the needs card reads. Safe to call from the monitor
// goroutine (it publishes via fyne.Do); the probe itself (which can take
// up to 2 s on a dead mount) always runs off the UI thread here.
func (c *clientApp) refreshVirtualMountLabel() {
	if !c.cfg.Bool("virtual_files") {
		fyne.Do(func() {
			c.virtualMountState = 0
			if c.virtualMountLabel != nil {
				c.virtualMountLabel.SetText("")
			}
			if c.virtualMountBtn != nil {
				c.virtualMountBtn.Hide()
			}
			c.refreshNeeds()
		})
		return
	}
	mounted, responsive := c.mountState()
	state := 0
	if !mounted {
		state = 1
	} else if !responsive {
		state = 2
	}
	fyne.Do(func() {
		c.virtualMountState = state
		if c.virtualMountLabel != nil {
			switch state {
			case 1:
				c.virtualMountLabel.SetText(tr("ui.virtual.mount_inactive", nil))
			case 2:
				c.virtualMountLabel.SetText(tr("ui.virtual.mount_stale", nil))
			default:
				c.virtualMountLabel.SetText(tr("ui.virtual.mount_active", map[string]any{"path": c.virtualMountpoint()}))
			}
		}
		if c.virtualMountBtn != nil {
			c.virtualMountBtn.Show()
		}
		c.refreshNeeds()
	})
}

// onVirtualMountRestart restarts the mount keeper: the systemd user
// service when present, otherwise a detached self-mount process.
func (c *clientApp) onVirtualMountRestart() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var err error
		if _, lookErr := exec.LookPath("systemctl"); lookErr == nil {
			err = exec.CommandContext(ctx, "systemctl", "--user", "restart", "nasbox-virtual.service").Run()
		} else {
			err = fmt.Errorf("systemctl non trovato")
		}
		if err != nil {
			// Fallback: detached mount of our own binary.
			if exe, exeErr := os.Executable(); exeErr == nil {
				_ = exec.CommandContext(ctx, "fusermount3", "-uz", c.virtualMountpoint()).Run()
				if setsidPath, lookErr := exec.LookPath("setsid"); lookErr == nil {
					err = exec.Command(setsidPath, exe, "mount").Start()
				} else if cmd := exec.Command(exe, "mount"); cmd != nil {
					err = cmd.Start()
					if cmd.Process != nil {
						_ = cmd.Process.Release()
					}
				}
			}
		}
		fyne.Do(func() {
			if err != nil {
				c.appendLog(fmt.Sprintf("virtual mount restart: %v", err))
			}
		})
		// Probe off the UI thread: refreshVirtualMountLabel blocks up to
		// the probe timeout (2 s) on a dead mount, so it must not run
		// inside fyne.Do. It publishes its own UI updates via fyne.Do.
		c.refreshVirtualMountLabel()
	}()
}
