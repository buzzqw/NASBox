package ui

import (
	"encoding/json"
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

// desktopCommand is one queued file-manager request passed to a freshly
// started GUI through NASBOX_OPEN_QUEUE.
type desktopCommand struct {
	Command  string `json:"command"`
	Argument string `json:"argument"`
}

// parseOpenCommands decodes the cold-start queue, falling back to the legacy
// single-command variables NASBOX_OPEN_VERSIONS / NASBOX_OPEN_REWIND when the
// queue is absent or unusable.
func parseOpenCommands(queueRaw, versionsRaw, rewindRaw string) []desktopCommand {
	if raw := strings.TrimSpace(queueRaw); raw != "" {
		var queued []desktopCommand
		if err := json.Unmarshal([]byte(raw), &queued); err == nil {
			commands := make([]desktopCommand, 0, len(queued))
			for _, item := range queued {
				item.Command = strings.TrimSpace(item.Command)
				if item.Command == "" {
					continue
				}
				commands = append(commands, item)
			}
			if len(commands) > 0 {
				return commands
			}
		}
	}
	commands := []desktopCommand{}
	if pending := strings.TrimSpace(versionsRaw); pending != "" {
		commands = append(commands, desktopCommand{Command: "versions", Argument: pending})
	}
	if pending := strings.TrimSpace(rewindRaw); pending != "" {
		commands = append(commands, desktopCommand{Command: "rewind", Argument: pending})
	}
	return commands
}

// startDesktopIntegration serves the local control socket (file-manager
// menus, "nasbox-go show", a second launch) and replays queued cold-start
// requests.
func (c *clientApp) startDesktopIntegration() func() {
	stop, err := ipc.Serve(c.handleDesktopCommand)
	if err != nil {
		c.appendLog("controllo locale non disponibile: " + err.Error())
		stop = func() {}
	}
	queueRaw := os.Getenv("NASBOX_OPEN_QUEUE")
	versionsRaw := os.Getenv("NASBOX_OPEN_VERSIONS")
	rewindRaw := os.Getenv("NASBOX_OPEN_REWIND")
	_ = os.Unsetenv("NASBOX_OPEN_QUEUE")
	_ = os.Unsetenv("NASBOX_OPEN_VERSIONS")
	_ = os.Unsetenv("NASBOX_OPEN_REWIND")
	for _, pending := range parseOpenCommands(queueRaw, versionsRaw, rewindRaw) {
		c.handleDesktopCommand(pending.Command, pending.Argument)
	}
	return stop
}

// handleDesktopCommand validates one IPC/queued file-manager command and
// schedules it on the Fyne goroutine. Validation errors are returned as text
// (single line: the IPC protocol replies with one line).
func (c *clientApp) handleDesktopCommand(command, argument string) string {
	switch command {
	case "show":
		fyne.Do(c.showWindow)
		return "ok"
	case "versions":
		if !validRelativeActionPath(argument, false) {
			return "percorso versioni non valido"
		}
		relative := normalizeActionArgument(argument)
		fyne.Do(func() {
			c.showWindow()
			c.showFileVersions(relative)
		})
		return "ok"
	case "rewind":
		if c.ghostMode() {
			return "modalità ghost: rewind non consentito"
		}
		if !validRewindPathArgument(argument) {
			return "percorso rewind non valido"
		}
		relative := normalizeActionArgument(argument)
		fyne.Do(func() {
			c.showWindow()
			c.showPathRewindDialog(relative)
		})
		return "ok"
	case "pin":
		if c.ghostMode() {
			return "modalità ghost: il pin non è consentito"
		}
		if !validRelativeActionPath(argument, true) {
			return "percorso pin non valido"
		}
		if !c.cfg.Bool("virtual_files") {
			return "la modalità virtuale non è attiva su questo PC"
		}
		if c.store == nil {
			return "stato locale non disponibile"
		}
		relative := normalizeActionArgument(argument)
		fyne.Do(func() { c.pinPath(relative) })
		return "ok"
	case "evict":
		if c.ghostMode() {
			return "modalità ghost: evict non consentito"
		}
		if !validRelativeActionPath(argument, true) {
			return "percorso evict non valido"
		}
		if !c.cfg.Bool("virtual_files") {
			return "la modalità virtuale non è attiva su questo PC"
		}
		if c.store == nil {
			return "stato locale non disponibile"
		}
		relative := normalizeActionArgument(argument)
		fyne.Do(func() { c.evictPath(relative) })
		return "ok"
	case "reveal":
		if !validRelativeActionPath(argument, false) {
			return "percorso reveal non valido"
		}
		relative := normalizeActionArgument(argument)
		fyne.Do(func() {
			c.showWindow()
			c.revealInBrowse(relative)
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
}

func normalizeActionArgument(argument string) string {
	return strings.Trim(strings.TrimSpace(argument), "/")
}

// validRelativeActionPath accepts only slash-separated paths relative to
// the synced root: absolute paths, empty/"."/".." components, control
// characters and internal directories are refused, so a queued or IPC
// request can never silently escape the root. The root itself (".") is
// accepted only when allowRoot is true (tree-wide pin/evict, never rewind
// or per-path dialogs).
func validRelativeActionPath(argument string, allowRoot bool) bool {
	argument = strings.TrimSpace(argument)
	if argument == "" || strings.HasPrefix(argument, "/") || filepath.IsAbs(argument) {
		return false
	}
	for _, r := range argument {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	argument = strings.Trim(argument, "/")
	if argument == "" {
		return false
	}
	if argument == "." {
		return allowRoot
	}
	for _, component := range strings.Split(filepath.ToSlash(argument), "/") {
		switch component {
		case "", ".", "..", ".sync-trash", ".sync-partial", ".nasbox-staging", ".~tmp~", ".nasbox-root", "@eaDir":
			return false
		}
	}
	return true
}

// validRewindPathArgument is the shared validator used by the rewind path
// dialog entry point; whole-tree rewind uses the history dialog instead.
func validRewindPathArgument(argument string) bool {
	return validRelativeActionPath(argument, false)
}

// ghostMode reports whether this app must stay consultation-only.
func (c *clientApp) ghostMode() bool {
	return c.ghost || (c.cfg != nil && c.cfg.Ghost())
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
