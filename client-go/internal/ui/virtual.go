package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"

	"nasbox-go/internal/engine"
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
			c.refreshVirtualMountLabel()
		})
	}()
}
