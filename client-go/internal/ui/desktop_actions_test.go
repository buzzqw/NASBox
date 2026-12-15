package ui

import (
	"strings"
	"testing"

	"nasbox-go/internal/remote"
)

func TestValidRelativeActionPath(t *testing.T) {
	valid := []string{
		"a.txt",
		"docs/a b.txt",
		"Note e allegati/2026/preventivo (1).pdf",
		"cartella/sottocartella",
		"report..pdf",
		"a..b/c..d.txt",
	}
	for _, path := range valid {
		if !validRelativeActionPath(path, false) {
			t.Errorf("validRelativeActionPath(%q, false) = false, want true", path)
		}
		if !validRelativeActionPath(path, true) {
			t.Errorf("validRelativeActionPath(%q, true) = false, want true", path)
		}
	}
	invalid := []string{
		"", " ", ".", "..", "../escape", "docs/../a.txt",
		"/etc/passwd", "/",
		"docs//a.txt", "docs/./a.txt",
		".sync-trash/a.txt", "docs/.sync-trash/a.txt", ".~tmp~/x",
		"a\nb.txt", "a\tb.txt", "bad\x00name", "bad\x1bname",
	}
	for _, path := range invalid {
		if validRelativeActionPath(path, false) {
			t.Errorf("validRelativeActionPath(%q, false) = true, want false", path)
		}
	}
	for _, path := range invalid {
		want := path == "."
		if got := validRelativeActionPath(path, true); got != want {
			t.Errorf("validRelativeActionPath(%q, true) = %v, want %v", path, got, want)
		}
	}
	if validRewindPathArgument("docs/a.txt") != true || validRewindPathArgument("../x") != false || validRewindPathArgument(".") != false {
		t.Fatal("rewind validator must share the action path rules and reject root")
	}
}

func TestDesktopHandlerRejectsBadPathsAndDisabledVirtualMode(t *testing.T) {
	c := newTestClient(t)
	for _, command := range []string{"versions", "rewind", "pin", "evict", "reveal"} {
		for _, bad := range []string{"", "..", "../x", "/etc/passwd", "a/../b", ".sync-trash/x", "a\nb"} {
			reply := c.handleDesktopCommand(command, bad)
			if reply == "ok" {
				t.Fatalf("%s %q was accepted", command, bad)
			}
		}
	}
	// Root "." is accepted only by tree-wide pin/evict, never by rewind,
	// versions or reveal (which operate on a single path).
	for _, command := range []string{"versions", "rewind", "reveal"} {
		if reply := c.handleDesktopCommand(command, "."); reply == "ok" || !strings.Contains(reply, "non valido") {
			t.Fatalf("%s root must be rejected as invalid path: %q", command, reply)
		}
	}
	for _, command := range []string{"pin", "evict"} {
		reply := c.handleDesktopCommand(command, ".")
		if strings.Contains(reply, "non valido") {
			t.Fatalf("%s root must pass path validation: %q", command, reply)
		}
	}
	// Valid path but virtual mode disabled: pin/evict must fail cleanly
	// without scheduling a transfer.
	for _, command := range []string{"pin", "evict"} {
		for _, path := range []string{"docs/a.txt", "."} {
			reply := c.handleDesktopCommand(command, path)
			if reply == "ok" || !strings.Contains(reply, "virtuale") {
				t.Fatalf("%s %s in physical mode = %q", command, path, reply)
			}
		}
	}
	if reply := c.handleDesktopCommand("unknown", "x"); reply == "ok" {
		t.Fatal("unknown command accepted")
	}
}

func TestDesktopHandlerRejectsMutationsInGhostMode(t *testing.T) {
	c := newTestClient(t)
	c.cfg.Set("virtual_files", true, false)
	c.cfg.Set("mode", "ghost", false)
	for _, command := range []string{"pin", "evict", "rewind"} {
		for _, path := range []string{"docs/a.txt", "."} {
			reply := c.handleDesktopCommand(command, path)
			if reply == "ok" || !strings.Contains(reply, "ghost") {
				t.Fatalf("%s %q in ghost mode = %q", command, path, reply)
			}
		}
	}
	// Also refuse when only the runtime ghost flag is set.
	c.cfg.Set("mode", "normal", false)
	c.ghost = true
	for _, command := range []string{"pin", "evict", "rewind"} {
		reply := c.handleDesktopCommand(command, "docs/a.txt")
		if reply == "ok" || !strings.Contains(reply, "ghost") {
			t.Fatalf("%s in runtime ghost mode = %q", command, reply)
		}
	}
}

func TestPathRewindDialogRefusedInGhostMode(t *testing.T) {
	c := newTestClient(t)
	c.cfg.Set("mode", "ghost", false)
	c.showPathRewindDialog("docs/a.txt")
	if n := len(c.window.Canvas().Overlays().List()); n != 0 {
		t.Fatalf("ghost mode must not open path rewind dialog, overlays=%d", n)
	}
	c.cfg.Set("mode", "normal", false)
	c.ghost = true
	c.showPathRewindDialog("docs/a.txt")
	if n := len(c.window.Canvas().Overlays().List()); n != 0 {
		t.Fatalf("runtime ghost mode must not open path rewind dialog, overlays=%d", n)
	}
}

func TestParseOpenCommandsQueueAndLegacy(t *testing.T) {
	queue := `[{"command":"versions","argument":"a.txt"},{"command":"reveal","argument":"docs/b.txt"}]`
	commands := parseOpenCommands(queue, "legacy.txt", "legacy-rewind")
	if len(commands) != 2 || commands[0].Command != "versions" || commands[0].Argument != "a.txt" ||
		commands[1].Command != "reveal" || commands[1].Argument != "docs/b.txt" {
		t.Fatalf("queue commands = %+v", commands)
	}
	legacy := parseOpenCommands("not json", "old.txt", "dir/rewind.txt")
	if len(legacy) != 2 || legacy[0] != (desktopCommand{Command: "versions", Argument: "old.txt"}) ||
		legacy[1] != (desktopCommand{Command: "rewind", Argument: "dir/rewind.txt"}) {
		t.Fatalf("legacy commands = %+v", legacy)
	}
	if got := parseOpenCommands("", "", ""); len(got) != 0 {
		t.Fatalf("empty = %+v", got)
	}
}

func TestRevealInBrowseSelectsFileAndEntersFolder(t *testing.T) {
	c := newTestClient(t)
	c.browsePath = "docs"
	c.browseEntries = []remote.BrowseEntry{
		{Name: "altro.txt", Kind: "FILE"},
		{Name: "con note.txt", Kind: "FILE"},
		{Name: "Sub", Kind: "DIR"},
	}
	c.pendingReveal = "docs/con note.txt"
	c.applyPendingReveal()
	if c.selectedBrowse != "con note.txt" || c.pendingReveal != "" {
		t.Fatalf("selected=%q pending=%q", c.selectedBrowse, c.pendingReveal)
	}

	// revealInBrowse on a file already in the current folder selects it
	// immediately through the real entry point.
	c.selectedBrowse = ""
	c.revealInBrowse("docs/altro.txt")
	if c.active != sectionFiles || c.selectedBrowse != "altro.txt" || c.pendingReveal != "" {
		t.Fatalf("active=%v selected=%q pending=%q", c.active, c.selectedBrowse, c.pendingReveal)
	}

	// A folder target navigates into it.
	c.browseLoader = func(path string) ([]remote.BrowseEntry, error) {
		return []remote.BrowseEntry{}, nil
	}
	c.revealInBrowse("docs/Sub")
	if c.browsePath != "docs/Sub" || c.pendingReveal != "" {
		t.Fatalf("folder reveal browsePath=%q pending=%q", c.browsePath, c.pendingReveal)
	}
}
