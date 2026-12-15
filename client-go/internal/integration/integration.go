// Package integration adds NASBox to the desktop's file managers: a set of
// context menu actions (versions, keep on this PC, online-only, open in
// NASBox, rewind to a date) for Thunar, Nautilus, Nemo, Dolphin and Caja,
// plus status emblems on the NASBox folder and on conflict copies.
// Everything is per-user, reversible (Remove) and best-effort: a file manager
// that is not installed is simply skipped.
package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The original single-action identifiers are kept for compatibility with
// existing installations and callers.
const (
	actionID   = "nasbox-go-versions"
	actionName = "NASBox: versioni precedenti"
	actionHelp = "Mostra e ripristina le versioni precedenti del file (su questo PC e sul NAS)"
)

// desktopAction describes one file-manager context menu entry.
type desktopAction struct {
	ID   string
	Name string
	Help string
	Icon string
	// Command is the nasbox-go invocation tail, with %F standing for the
	// selected paths. Shell scripts replace %F with "$@".
	Command string
}

var actions = []desktopAction{
	{
		ID:      actionID,
		Name:    actionName,
		Help:    actionHelp,
		Icon:    "folder-sync",
		Command: "versions %F",
	},
	{
		ID:      "nasbox-go-pin",
		Name:    "NASBox: tieni su questo PC",
		Help:    "Scarica e tieni una copia disponibile anche offline su questo PC",
		Icon:    "folder-download",
		Command: "pin %F",
	},
	{
		ID:      "nasbox-go-evict",
		Name:    "NASBox: solo online (libera spazio)",
		Help:    "Rimuove la copia locale mantenendo il file sul NAS",
		Icon:    "folder-remote",
		Command: "evict %F",
	},
	{
		ID:      "nasbox-go-reveal",
		Name:    "Apri in NASBox",
		Help:    "Apri la cartella NASBox e seleziona l'elemento",
		Icon:    "folder-open",
		Command: "reveal %F",
	},
	{
		ID:      "nasbox-go-rewind",
		Name:    "NASBox: riporta a una data…",
		Help:    "Ripristina questo file o cartella allo stato di una data passata",
		Icon:    "view-history",
		Command: "rewind --path %F",
	},
}

func actionByID(id string) desktopAction {
	for _, action := range actions {
		if action.ID == id {
			return action
		}
	}
	return actions[0]
}

// Result reports what Install/Remove changed, per file manager.
type Result struct {
	Changed []string
	Skipped []string
}

func home() string {
	if value, err := os.UserHomeDir(); err == nil {
		return value
	}
	return os.Getenv("HOME")
}

func configHome() string {
	if value := os.Getenv("XDG_CONFIG_HOME"); value != "" {
		return value
	}
	return filepath.Join(home(), ".config")
}

func dataHome() string {
	if value := os.Getenv("XDG_DATA_HOME"); value != "" {
		return value
	}
	return filepath.Join(home(), ".local", "share")
}

// present reports whether a file manager is installed (binary on PATH).
var present = func(binary string) bool {
	_, err := exec.LookPath(binary)
	return err == nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

// desktopExecQuote quotes one argument for a .desktop / .nemo_action Exec
// line. The Desktop Entry specification uses double quotes and escapes
// backslash, backtick, dollar sign and double quote with a backslash.
func desktopExecQuote(value string) string {
	escaped := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"`", "\\`",
		`$`, `\$`,
	).Replace(value)
	return `"` + escaped + `"`
}

func writeFile(path, content string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".nasbox-tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Install adds the context-menu entries to every installed file manager.
// binary is the absolute path of the nasbox-go executable.
func Install(binary string) (Result, error) {
	result := Result{}
	steps := []struct {
		name, binary string
		apply        func(string) error
	}{
		{"Thunar", "thunar", installThunar},
		{"Nautilus", "nautilus", installNautilus},
		{"Nemo", "nemo", installNemo},
		{"Dolphin", "dolphin", installDolphin},
		{"Caja", "caja", installCaja},
	}
	for _, step := range steps {
		if !present(step.binary) {
			result.Skipped = append(result.Skipped, step.name)
			continue
		}
		if err := step.apply(binary); err != nil {
			return result, fmt.Errorf("%s: %w", step.name, err)
		}
		result.Changed = append(result.Changed, step.name)
	}
	return result, nil
}

// Remove undoes Install everywhere (files that do not exist are ignored).
func Remove() (Result, error) {
	result := Result{}
	if changed, err := removeThunar(); err != nil {
		return result, fmt.Errorf("Thunar: %w", err)
	} else if changed {
		result.Changed = append(result.Changed, "Thunar")
	}
	managers := []struct {
		name  string
		paths []string
	}{
		{"Nautilus", nautilusScripts()},
		{"Nemo", nemoActions()},
		{"Dolphin", []string{dolphinMenu()}},
		{"Caja", cajaScripts()},
	}
	for _, manager := range managers {
		changed := false
		for _, path := range manager.paths {
			if err := os.Remove(path); err == nil {
				changed = true
			} else if !os.IsNotExist(err) {
				return result, fmt.Errorf("%s: %w", manager.name, err)
			}
		}
		if changed {
			result.Changed = append(result.Changed, manager.name)
		}
	}
	return result, nil
}

// Installed reports whether at least one entry is installed.
func Installed() bool {
	for _, paths := range [][]string{nautilusScripts(), cajaScripts(), nemoActions()} {
		for _, path := range paths {
			if _, err := os.Stat(path); err == nil {
				return true
			}
		}
	}
	if _, err := os.Stat(dolphinMenu()); err == nil {
		return true
	}
	content, err := os.ReadFile(thunarFile())
	return err == nil && thunarHasOurs(string(content))
}

func thunarHasOurs(text string) bool {
	for {
		start := strings.Index(text, "<unique-id>")
		if start < 0 {
			return false
		}
		rest := text[start+len("<unique-id>"):]
		end := strings.Index(rest, "</unique-id>")
		if end < 0 {
			return false
		}
		if strings.HasPrefix(strings.TrimSpace(rest[:end]), "nasbox-go-") {
			return true
		}
		text = rest[end+len("</unique-id>"):]
	}
}

// ---------------------------------------------------------------- Thunar

func thunarFile() string { return filepath.Join(configHome(), "Thunar", "uca.xml") }

func thunarBlockIsOurs(block string) bool {
	start := strings.Index(block, "<unique-id>")
	if start < 0 {
		return false
	}
	rest := block[start+len("<unique-id>"):]
	end := strings.Index(rest, "</unique-id>")
	if end < 0 {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(rest[:end]), "nasbox-go-")
}

// withoutOurThunarAction removes every <action> block carrying one of our
// unique-ids (the nasbox-go- prefix), leaving the user's own actions
// byte-for-byte untouched.
func withoutOurThunarAction(text string) string {
	var out strings.Builder
	rest := text
	for {
		start := strings.Index(rest, "<action>")
		if start < 0 {
			out.WriteString(rest)
			return out.String()
		}
		end := strings.Index(rest[start:], "</action>")
		if end < 0 {
			out.WriteString(rest)
			return out.String()
		}
		end += start + len("</action>")
		block := rest[start:end]
		if thunarBlockIsOurs(block) {
			// Keep the user's whitespace before the block untouched (it may
			// belong to the indentation of </actions>); drop only the block
			// and the single newline that was generated after it.
			out.WriteString(rest[:start])
			rest = rest[end:]
			if strings.HasPrefix(rest, "\n") {
				rest = rest[1:]
			}
			continue
		}
		out.WriteString(rest[:end])
		rest = rest[end:]
	}
}

func thunarBlock(action desktopAction, binary string) string {
	command := fmt.Sprintf("%s %s", shellQuote(binary), action.Command)
	return fmt.Sprintf(`<action>
	<icon>%s</icon>
	<name>%s</name>
	<submenu></submenu>
	<unique-id>%s</unique-id>
	<command>%s</command>
	<description>%s</description>
	<range>*</range>
	<patterns>*</patterns>
	<other-files/>
	<text-files/>
	<image-files/>
	<audio-files/>
	<video-files/>
</action>
`, action.Icon, xmlEscape(action.Name), action.ID, xmlEscape(command), xmlEscape(action.Help))
}

func installThunar(binary string) error {
	path := thunarFile()
	content, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		content = []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<actions>\n</actions>\n")
	} else if err != nil {
		return err
	} else {
		backup := path + ".nasbox-backup"
		if _, statErr := os.Stat(backup); os.IsNotExist(statErr) {
			if err := os.WriteFile(backup, content, 0o644); err != nil {
				return err
			}
		}
	}
	text := withoutOurThunarAction(string(content))
	end := strings.LastIndex(text, "</actions>")
	if end < 0 {
		return fmt.Errorf("uca.xml non riconosciuto")
	}
	var blocks strings.Builder
	for _, action := range actions {
		blocks.WriteString(thunarBlock(action, binary))
	}
	text = text[:end] + blocks.String() + text[end:]
	return writeFile(path, text, 0o644)
}

func removeThunar() (bool, error) {
	path := thunarFile()
	content, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	text := withoutOurThunarAction(string(content))
	if text == string(content) {
		return false, nil
	}
	return true, writeFile(path, text, 0o644)
}

func xmlEscape(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(value)
}

// ------------------------------------------------- Nautilus / Caja scripts

// managedScriptName prefixes generated Nautilus/Caja script filenames so they
// can never collide with (or be removed as if they were) a user script.
func managedScriptName(action desktopAction) string {
	return "nasbox-go-" + action.Name
}

func nautilusScriptPath(action desktopAction) string {
	return filepath.Join(dataHome(), "nautilus", "scripts", managedScriptName(action))
}

func nautilusScripts() []string {
	paths := make([]string, 0, len(actions))
	for _, action := range actions {
		paths = append(paths, nautilusScriptPath(action))
	}
	return paths
}

func nautilusScript() string { return nautilusScriptPath(actions[0]) }

func cajaScriptPath(action desktopAction) string {
	return filepath.Join(configHome(), "caja", "scripts", managedScriptName(action))
}

func cajaScripts() []string {
	paths := make([]string, 0, len(actions))
	for _, action := range actions {
		paths = append(paths, cajaScriptPath(action))
	}
	return paths
}

func cajaScript() string { return cajaScriptPath(actions[0]) }

const percentDecodeShellFunc = `# Decode %XX bytes in a URI path (a literal % not followed by two hex
# digits is kept). Works byte-wise so UTF-8 sequences survive.
_percent_decode() {
  _dec_s=$1
  _dec_out=
  while [ -n "$_dec_s" ]; do
    case "$_dec_s" in
      %[0-9A-Fa-f][0-9A-Fa-f]*)
        _dec_tail=${_dec_s#%}
        _dec_hex=${_dec_tail%"${_dec_tail#??}"}
        _dec_oct=$(printf '%03o' "$((0x$_dec_hex))")
        _dec_ch=$(printf "\\$_dec_oct"x)
        _dec_out=$_dec_out${_dec_ch%x}
        _dec_s=${_dec_s#%??}
        ;;
      *)
        _dec_out=$_dec_out${_dec_s%"${_dec_s#?}"}
        _dec_s=${_dec_s#?}
        ;;
    esac
  done
  printf '%sx' "$_dec_out"
}
`

// scriptBody writes a POSIX sh script that reads every selected path from the
// file manager's newline-separated environment variable (or its URI list),
// percent-decodes only the URI fallback, keeps spaces intact and forwards all
// paths as separate arguments to the CLI. The decode loop runs in the right
// side of a pipeline and execs there, so positional arguments accumulate
// inside the same subshell.
func scriptBody(action desktopAction, binary, pathsVar, urisVar string) string {
	shellArgs := strings.TrimSuffix(action.Command, " %F")
	var b strings.Builder
	fmt.Fprintf(&b, "#!/bin/sh\n# %s (installato da NASBox)\n", action.Help)
	b.WriteString("# nasbox-go-managed-script\n")
	b.WriteString(percentDecodeShellFunc)
	fmt.Fprintf(&b, "_list=\n_is_uri=0\nif [ -n \"${%s:-}\" ]; then\n  _list=$%s\nelif [ -n \"${%s:-}\" ]; then\n  _list=$%s\n  _is_uri=1\nfi\n",
		pathsVar, pathsVar, urisVar, urisVar)
	b.WriteString(`printf '%s\n' "$_list" | {
  set --
  while IFS= read -r p; do
    [ -n "$p" ] || continue
    if [ "$_is_uri" -eq 1 ]; then
      case "$p" in
        file://*) p=${p#file://} ;;
      esac
      p=$(_percent_decode "$p")
      p=${p%x}
    fi
    [ -n "$p" ] || continue
    set -- "$@" "$p"
  done
  if [ "$#" -eq 0 ]; then
    echo "Nessun file selezionato" >&2
    exit 1
  fi
`)
	fmt.Fprintf(&b, "  exec %s %s \"$@\"\n", shellQuote(binary), shellArgs)
	b.WriteString("}\n")
	return b.String()
}

func installNautilus(binary string) error {
	for _, action := range actions {
		body := scriptBody(action, binary, "NAUTILUS_SCRIPT_SELECTED_FILE_PATHS", "NAUTILUS_SCRIPT_SELECTED_URIS")
		if err := writeFile(nautilusScriptPath(action), body, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func installCaja(binary string) error {
	for _, action := range actions {
		body := scriptBody(action, binary, "CAJA_SCRIPT_SELECTED_FILE_PATHS", "CAJA_SCRIPT_SELECTED_URIS")
		if err := writeFile(cajaScriptPath(action), body, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// --------------------------------------------------------------- Nemo

func nemoActionPath(action desktopAction) string {
	return filepath.Join(dataHome(), "nemo", "actions", action.ID+".nemo_action")
}

func nemoActions() []string {
	paths := make([]string, 0, len(actions))
	for _, action := range actions {
		paths = append(paths, nemoActionPath(action))
	}
	return paths
}

func nemoAction() string { return nemoActionPath(actions[0]) }

func installNemo(binary string) error {
	for _, action := range actions {
		content := fmt.Sprintf(`[Nemo Action]
Name=%s
Comment=%s
Exec=%s %s
Icon-Name=%s
Selection=m
Extensions=any;
`, action.Name, action.Help, desktopExecQuote(binary), action.Command, action.Icon)
		if err := writeFile(nemoActionPath(action), content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ------------------------------------------------------------- Dolphin

func dolphinMenu() string {
	return filepath.Join(dataHome(), "kio", "servicemenus", actionID+".desktop")
}

func installDolphin(binary string) error {
	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Service\n")
	b.WriteString("MimeType=application/octet-stream;all/allfiles;inode/directory;\n")
	b.WriteString("X-KDE-ServiceTypes=KonqPopupMenu/Plugin\n")
	names := make([]string, 0, len(actions))
	for _, action := range actions {
		names = append(names, dolphinActionKey(action))
	}
	fmt.Fprintf(&b, "Actions=%s;\n", strings.Join(names, ";"))
	for _, action := range actions {
		fmt.Fprintf(&b, "\n[Desktop Action %s]\n", dolphinActionKey(action))
		fmt.Fprintf(&b, "Name=%s\n", action.Name)
		fmt.Fprintf(&b, "Icon=%s\n", action.Icon)
		fmt.Fprintf(&b, "Exec=%s %s\n", desktopExecQuote(binary), action.Command)
	}
	return writeFile(dolphinMenu(), b.String(), 0o755)
}

func dolphinActionKey(action desktopAction) string {
	return strings.TrimPrefix(action.ID, "nasbox-go-")
}

// ------------------------------------------------------------- Emblems

// Emblem names from the freedesktop icon naming spec, available in the
// common icon themes and shown by Thunar, Nautilus, Nemo and Caja.
const (
	EmblemSynced  = "emblem-default"
	EmblemSyncing = "emblem-synchronizing"
	EmblemProblem = "emblem-important"
)

var runGio = func(args ...string) error {
	command := exec.Command("gio", args...)
	done := make(chan error, 1)
	if err := command.Start(); err != nil {
		return err
	}
	go func() { done <- command.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		return fmt.Errorf("gio non risponde")
	}
}

// SetEmblem marks a file or folder with one emblem ("" clears it). Silently
// does nothing when gio/GVFS metadata is unavailable.
func SetEmblem(path, emblem string) {
	if !present("gio") {
		return
	}
	if emblem == "" {
		_ = runGio("set", "-t", "unset", path, "metadata::emblems")
		return
	}
	_ = runGio("set", "-t", "stringv", path, "metadata::emblems", emblem)
}
