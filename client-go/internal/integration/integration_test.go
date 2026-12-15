package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T, installed ...string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	old := present
	set := map[string]bool{}
	for _, name := range installed {
		set[name] = true
	}
	present = func(binary string) bool { return set[binary] }
	t.Cleanup(func() { present = old })
}

func TestThunarInstallKeepsUserActionsAndIsIdempotent(t *testing.T) {
	setup(t, "thunar")
	original := `<?xml version="1.0" encoding="UTF-8"?>
<actions>
<action>
	<icon>utilities-terminal</icon>
	<name>Apri terminale qui</name>
	<unique-id>1234</unique-id>
	<command>exo-open --working-directory %f --launch TerminalEmulator</command>
</action>
</actions>
`
	path := thunarFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		result, err := Install("/home/u/.local/bin/nasbox-go")
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Changed) != 1 || result.Changed[0] != "Thunar" {
			t.Fatalf("result %+v", result)
		}
	}
	content, _ := os.ReadFile(path)
	text := string(content)
	for _, action := range actions {
		if strings.Count(text, "<unique-id>"+action.ID+"</unique-id>") != 1 {
			t.Fatalf("action %s must be present exactly once:\n%s", action.ID, text)
		}
	}
	if strings.Count(text, "<action>") != len(actions)+1 {
		t.Fatalf("expected user action + %d generated actions:\n%s", len(actions), text)
	}
	if !strings.Contains(text, "Apri terminale qui") || !strings.Contains(text, "'/home/u/.local/bin/nasbox-go' versions %F") {
		t.Fatalf("user actions lost or bad command:\n%s", text)
	}
	if !strings.Contains(text, "'/home/u/.local/bin/nasbox-go' rewind --path %F") {
		t.Fatalf("rewind command missing:\n%s", text)
	}
	if backup, _ := os.ReadFile(path + ".nasbox-backup"); string(backup) != original {
		t.Fatal("original uca.xml must be backed up")
	}
	if !Installed() {
		t.Fatal("Installed must detect the Thunar actions")
	}
	if _, err := Remove(); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if strings.Contains(string(after), "nasbox-go-") || !strings.Contains(string(after), "Apri terminale qui") {
		t.Fatalf("remove must drop only our actions:\n%s", after)
	}
}

func TestInstallSkipsMissingFileManagers(t *testing.T) {
	setup(t, "nemo", "dolphin")
	result, err := Install("/opt/nasbox-go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(result.Changed, ",") != "Nemo,Dolphin" {
		t.Fatalf("changed %v", result.Changed)
	}
	if _, err := os.Stat(nautilusScript()); !os.IsNotExist(err) {
		t.Fatal("no Nautilus entry without Nautilus")
	}
	content, _ := os.ReadFile(nemoAction())
	if !strings.Contains(string(content), `Exec="/opt/nasbox-go" versions %F`) {
		t.Fatalf("nemo action:\n%s", content)
	}
	for _, action := range actions {
		if _, err := os.Stat(nemoActionPath(action)); err != nil {
			t.Fatalf("nemo action %s missing: %v", action.ID, err)
		}
	}
	dolphin, _ := os.ReadFile(dolphinMenu())
	text := string(dolphin)
	if strings.Count(text, "[Desktop Action ") != len(actions) {
		t.Fatalf("dolphin must have %d actions:\n%s", len(actions), text)
	}
	if strings.Count(text, `Exec="/opt/nasbox-go" `) != len(actions) {
		t.Fatalf("dolphin exec lines:\n%s", text)
	}
	for _, action := range actions {
		if !strings.Contains(text, action.Name) {
			t.Fatalf("dolphin missing %q:\n%s", action.Name, text)
		}
	}
	removed, _ := Remove()
	if len(removed.Changed) != 2 || Installed() {
		t.Fatalf("remove %+v", removed)
	}
	for _, action := range actions {
		if _, err := os.Stat(nemoActionPath(action)); !os.IsNotExist(err) {
			t.Fatalf("nemo action %s not removed", action.ID)
		}
	}
	if _, err := os.Stat(dolphinMenu()); !os.IsNotExist(err) {
		t.Fatal("dolphin menu not removed")
	}
}

func TestAllManagersInstallAllActionsIdempotently(t *testing.T) {
	setup(t, "thunar", "nautilus", "nemo", "dolphin", "caja")
	if _, err := Install("/opt/nasbox-go"); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("/opt/nasbox-go"); err != nil {
		t.Fatal(err)
	}
	if !Installed() {
		t.Fatal("Installed must be true after install")
	}
	for _, action := range actions {
		for _, path := range []string{nautilusScriptPath(action), cajaScriptPath(action), nemoActionPath(action)} {
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			text := string(content)
			if strings.Contains(text, "head -n 1") {
				t.Fatalf("%s still uses head -n1:\n%s", path, text)
			}
			if strings.Contains(path, ".nemo_action") {
				if !strings.Contains(text, `Exec="/opt/nasbox-go" `+action.Command) {
					t.Fatalf("%s bad exec:\n%s", path, text)
				}
				continue
			}
			shellArgs := strings.TrimSuffix(action.Command, " %F")
			if !strings.Contains(text, "exec '/opt/nasbox-go' "+shellArgs+` "$@"`) {
				t.Fatalf("%s bad exec:\n%s", path, text)
			}
			if !strings.Contains(text, `while IFS= read -r p; do`) || !strings.Contains(text, `set -- "$@" "$p"`) {
				t.Fatalf("%s does not forward every selected path:\n%s", path, text)
			}
		}
	}
	result, err := Remove()
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Changed) != 5 || Installed() {
		t.Fatalf("remove %+v installed=%v", result, Installed())
	}
	for _, action := range actions {
		for _, path := range []string{nautilusScriptPath(action), cajaScriptPath(action), nemoActionPath(action)} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("%s not removed", path)
			}
		}
	}
}

func TestScriptForwardsAllPathsWithSpacesAndURIs(t *testing.T) {
	setup(t, "nautilus")
	binDir := t.TempDir()
	binary := filepath.Join(binDir, "fake-nasbox")
	script := "#!/bin/sh\nfor arg in \"$@\"; do printf '%s\\n' \"$arg\"; done\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(binary); err != nil {
		t.Fatal(err)
	}
	path := nautilusScriptPath(actionByID("nasbox-go-pin"))
	run := func(env []string) string {
		t.Helper()
		cmd := exec.Command("sh", path)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("script failed: %v", err)
		}
		return string(out)
	}
	got := run([]string{"NAUTILUS_SCRIPT_SELECTED_FILE_PATHS=file one \nfile two"})
	if got != "pin\nfile one \nfile two\n" {
		t.Fatalf("paths args = %q", got)
	}
	got = run([]string{"NAUTILUS_SCRIPT_SELECTED_URIS=file:///home/u/a%20b.txt\nfile:///home/u/c%23d.txt"})
	if got != "pin\n/home/u/a b.txt\n/home/u/c#d.txt\n" {
		t.Fatalf("uri args = %q", got)
	}
	// Direct file paths are raw filesystem paths, never percent-decoded.
	got = run([]string{"NAUTILUS_SCRIPT_SELECTED_FILE_PATHS=Perché %20.txt\n100%25 #1.txt"})
	if got != "pin\nPerché %20.txt\n100%25 #1.txt\n" {
		t.Fatalf("raw paths were altered: %q", got)
	}
	// URIs decode UTF-8 bytes, &, %, tab and literal % sequences.
	uris := strings.Join([]string{
		"file:///home/u/Perch%C3%A9.txt",
		"file:///home/u/c%23d%26e.txt",
		"file:///home/u/100%25.txt",
		"file:///home/u/tab%09name.txt",
		"file:///home/u/100%zz.txt",
		"file:///home/u/incomplete%2",
		"file:///home/u/%2520",
	}, "\n")
	got = run([]string{"NAUTILUS_SCRIPT_SELECTED_URIS=" + uris})
	want := "pin\n/home/u/Perché.txt\n/home/u/c#d&e.txt\n/home/u/100%.txt\n/home/u/tab\tname.txt\n/home/u/100%zz.txt\n/home/u/incomplete%2\n/home/u/%20\n"
	if got != want {
		t.Fatalf("decoded uri args = %q, want %q", got, want)
	}
	// FILE_PATHS wins over URIS when both are present, without decoding.
	got = run([]string{
		"NAUTILUS_SCRIPT_SELECTED_FILE_PATHS=/home/u/raw%20name.txt",
		"NAUTILUS_SCRIPT_SELECTED_URIS=file:///home/u/uri%20name.txt",
	})
	if got != "pin\n/home/u/raw%20name.txt\n" {
		t.Fatalf("paths priority = %q", got)
	}
}

func TestThunarPreservesExactUserFormattingAcrossInstallAndRemove(t *testing.T) {
	setup(t, "thunar")
	original := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<actions>\n" +
		"  <action>\n" +
		"    <icon>utilities-terminal</icon>\n" +
		"    <name>Apri terminale qui</name>\n" +
		"    <unique-id>custom-id</unique-id>\n" +
		"    <command>echo \"hi\"</command>\n" +
		"  </action>   \n" +
		"\n" +
		"  </actions>\n"
	path := thunarFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("/opt/nasbox-go"); err != nil {
		t.Fatal(err)
	}
	installed, _ := os.ReadFile(path)
	if !strings.Contains(string(installed), "  </actions>") && !strings.Contains(string(installed), "</actions>") {
		t.Fatalf("installed file lost closing tag:\n%s", installed)
	}
	if _, err := Remove(); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != original {
		t.Fatalf("remove changed user formatting:\n--- want ---\n%q\n--- got ---\n%q", original, string(after))
	}
}

func TestNautilusCajaScriptNamesArePrefixedAndUserScriptsSurvive(t *testing.T) {
	setup(t, "nautilus", "caja")
	oldNautilus := filepath.Join(dataHome(), "nautilus", "scripts", actions[0].Name)
	oldCaja := filepath.Join(configHome(), "caja", "scripts", actions[0].Name)
	for _, path := range []string{oldNautilus, oldCaja} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho user\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Install("/opt/nasbox-go"); err != nil {
		t.Fatal(err)
	}
	for _, action := range actions {
		if name := filepath.Base(nautilusScriptPath(action)); !strings.HasPrefix(name, "nasbox-go-") || !strings.Contains(name, action.Name) {
			t.Fatalf("nautilus script name = %q", name)
		}
		if name := filepath.Base(cajaScriptPath(action)); !strings.HasPrefix(name, "nasbox-go-") || !strings.Contains(name, action.Name) {
			t.Fatalf("caja script name = %q", name)
		}
	}
	if _, err := Remove(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{oldNautilus, oldCaja} {
		content, err := os.ReadFile(path)
		if err != nil || string(content) != "#!/bin/sh\necho user\n" {
			t.Fatalf("pre-existing user script %s was altered/removed: %q, %v", path, content, err)
		}
	}
}

func TestDesktopExecQuotingForNemoAndDolphin(t *testing.T) {
	if got := desktopExecQuote("/opt/nasbox-go"); got != `"/opt/nasbox-go"` {
		t.Fatalf("simple quote = %q", got)
	}
	input := "/opt/nas box/a\"b\\c`d$e"
	want := "\"/opt/nas box/a\\\"b\\\\c\\`d\\$e\""
	if got := desktopExecQuote(input); got != want {
		t.Fatalf("desktopExecQuote = %q, want %q", got, want)
	}

	setup(t, "nemo", "dolphin")
	binary := filepath.Join(t.TempDir(), "dir with spaces", "nas\"box\\go")
	if _, err := Install(binary); err != nil {
		t.Fatal(err)
	}
	quoted := desktopExecQuote(binary)
	if !strings.Contains(quoted, `\"`) || !strings.Contains(quoted, `\\`) || !strings.HasPrefix(quoted, `"`) {
		t.Fatalf("binary with quote/backslash not escaped: %q", quoted)
	}
	nemo, _ := os.ReadFile(nemoAction())
	if !strings.Contains(string(nemo), "Exec="+quoted+" versions %F") {
		t.Fatalf("nemo exec quoting:\n%s", nemo)
	}
	dolphin, _ := os.ReadFile(dolphinMenu())
	if !strings.Contains(string(dolphin), "Exec="+quoted+" versions %F") {
		t.Fatalf("dolphin exec quoting:\n%s", dolphin)
	}
	if strings.Contains(string(nemo), "Exec='") || strings.Contains(string(dolphin), "Exec='") {
		t.Fatalf("single-quote Exec still present")
	}
}
