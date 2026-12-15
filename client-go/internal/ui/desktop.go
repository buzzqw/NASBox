package ui

import (
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/integration"
	"nasbox-go/internal/ipc"
)

// startDesktopIntegration serves the local control socket (file-manager
// menus, "nasbox-go show", a second launch) and opens a queued request.
func (c *clientApp) startDesktopIntegration() func() {
	stop, err := ipc.Serve(func(command, argument string) string {
		switch command {
		case "show":
			fyne.Do(c.showWindow)
			return "ok"
		case "versions":
			fyne.Do(func() {
				c.showWindow()
				c.showFileVersions(argument)
			})
			return "ok"
		case "rewind":
			if !validRewindPathArgument(argument) {
				return "percorso rewind non valido"
			}
			argument = strings.Trim(strings.TrimSpace(argument), "/")
			fyne.Do(func() {
				c.showWindow()
				c.showPathRewindDialog(argument)
			})
			return "ok"
		case "sync":
			c.onSync()
			return "ok"
		case "status":
			return c.trayStatusText()
		case "quit":
			fyne.Do(func() {
				if c.fyneApp != nil {
					c.fyneApp.Quit()
				}
			})
			return "ok"
		}
		return "comando sconosciuto"
	})
	if err != nil {
		c.appendLog("controllo locale non disponibile: " + err.Error())
		stop = func() {}
	}
	if pending := strings.TrimSpace(os.Getenv("NASBOX_OPEN_VERSIONS")); pending != "" {
		_ = os.Unsetenv("NASBOX_OPEN_VERSIONS")
		fyne.Do(func() {
			c.showWindow()
			c.showFileVersions(pending)
		})
	}
	if pending := strings.TrimSpace(os.Getenv("NASBOX_OPEN_REWIND")); pending != "" {
		_ = os.Unsetenv("NASBOX_OPEN_REWIND")
		if validRewindPathArgument(pending) {
			fyne.Do(func() {
				c.showWindow()
				c.showPathRewindDialog(pending)
			})
		}
	}
	return stop
}

// validRewindPathArgument accepts only slash-separated paths relative to
// the synced root, mirroring the server's rewind path validation: absolute
// paths, "." / ".." components and internal directories are refused, so a
// queued or IPC rewind request can never silently widen to the whole tree
// (or escape the root).
func validRewindPathArgument(argument string) bool {
	argument = strings.TrimSpace(argument)
	if argument == "" || strings.HasPrefix(argument, "/") || filepath.IsAbs(argument) {
		return false
	}
	argument = strings.Trim(argument, "/")
	if argument == "" || argument == "." {
		return false
	}
	for _, component := range strings.Split(filepath.ToSlash(argument), "/") {
		switch component {
		case "", ".", "..", ".sync-trash", ".sync-partial", ".nasbox-staging", ".~tmp~", ".nasbox-root", "@eaDir":
			return false
		}
	}
	return true
}

// emblemsEnabled: on by default, "go_emblems": false turns them off.
func (c *clientApp) emblemsEnabled() bool {
	value, ok := c.cfg.Get("go_emblems").(bool)
	return !ok || value
}

// updateFolderEmblem shows the sync state on the NASBox folder itself, in
// the file manager (only when the state changes; gio runs in background).
func (c *clientApp) updateFolderEmblem(level statusLevel) {
	if !c.emblemsEnabled() || c.cfg.LocalRoot() == "" {
		return
	}
	emblem := ""
	switch level {
	case statusOK:
		emblem = integration.EmblemSynced
	case statusProgress:
		emblem = integration.EmblemSyncing
	case statusAttention, statusBlocked, statusOffline:
		emblem = integration.EmblemProblem
	default:
		return
	}
	c.emblemMu.Lock()
	changed := emblem != c.lastEmblem
	c.lastEmblem = emblem
	c.emblemMu.Unlock()
	if changed {
		root := c.cfg.LocalRoot()
		go integration.SetEmblem(root, emblem)
	}
}

// markConflictCopies puts the "important" emblem on conflict copies so they
// stand out in the file manager. Copies that are no longer conflicts get
// their emblem cleared and leave the marked set: previously the set only
// ever grew, so resolved files kept the "important" emblem forever.
func (c *clientApp) markConflictCopies(paths []string) {
	if !c.emblemsEnabled() {
		return
	}
	root := c.cfg.LocalRoot()
	current := make(map[string]bool, len(paths))
	for _, relative := range paths {
		current[relative] = true
	}
	c.emblemMu.Lock()
	if c.marked == nil {
		c.marked = map[string]bool{}
	}
	todo := []string{}
	for _, relative := range paths {
		if !c.marked[relative] {
			c.marked[relative] = true
			todo = append(todo, filepath.Join(root, filepath.FromSlash(relative)))
		}
	}
	stale := []string{}
	for relative := range c.marked {
		if !current[relative] {
			delete(c.marked, relative)
			stale = append(stale, filepath.Join(root, filepath.FromSlash(relative)))
		}
	}
	c.emblemMu.Unlock()
	if len(todo) > 0 {
		go func() {
			for _, path := range todo {
				integration.SetEmblem(path, integration.EmblemProblem)
			}
		}()
	}
	if len(stale) > 0 {
		go func() {
			for _, path := range stale {
				integration.SetEmblem(path, "")
			}
		}()
	}
}

// settingsDesktop is the "Integrazione con il desktop" group in Settings.
func (c *clientApp) settingsDesktop() fyne.CanvasObject {
	state := widget.NewLabel("")
	state.Wrapping = fyne.TextWrapWord
	var toggle *widget.Button
	refresh := func() {
		if integration.Installed() {
			state.SetText(tr("ui.desktop.menu_on", nil))
			toggle.SetText(tr("ui.desktop.menu_remove", nil))
			toggle.Importance = widget.MediumImportance
		} else {
			state.SetText(tr("ui.desktop.menu_off", nil))
			toggle.SetText(tr("ui.desktop.menu_add", nil))
			toggle.Importance = widget.HighImportance
		}
		toggle.Refresh()
	}
	toggle = widget.NewButtonWithIcon("", theme.FolderOpenIcon(), func() {
		var result integration.Result
		var err error
		if integration.Installed() {
			result, err = integration.Remove()
		} else {
			binary, exeErr := os.Executable()
			if exeErr != nil {
				err = exeErr
			} else {
				result, err = integration.Install(binary)
			}
		}
		if err != nil {
			c.appendAction(tr("ui.desktop.failed", map[string]any{"detail": err.Error()}))
		} else if len(result.Changed) > 0 {
			c.appendAction(tr("ui.desktop.done", map[string]any{"list": strings.Join(result.Changed, ", ")}))
		}
		refresh()
	})
	refresh()
	emblems := widget.NewCheck("", func(on bool) {
		c.persistSetting("go_emblems", on)
		if on {
			c.emblemMu.Lock()
			c.lastEmblem = ""
			c.emblemMu.Unlock()
			c.updateFolderEmblem(c.level)
		} else {
			go integration.SetEmblem(c.cfg.LocalRoot(), "")
		}
	})
	emblems.SetChecked(c.emblemsEnabled())
	return c.listGroup(tr("ui.desktop.title", nil), tr("ui.desktop.subtitle", nil),
		c.boolSetting(tr("ui.settings.notify_desktop", nil), "desktop_notifications"),
		container.NewBorder(nil, nil, nil, toggle, state),
		container.NewBorder(nil, nil, emblems, nil, c.note(tr("ui.desktop.emblems", nil))))
}
