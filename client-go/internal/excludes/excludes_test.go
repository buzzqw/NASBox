package excludes

import "testing"

// LibreOffice, OpenOffice and Word keep their lock/owner files next to the
// document. They must never be treated as user content: an audit that ignored
// this rule kept reporting them as "missing locally" forever.
func TestStaticMatchesOfficeLockFiles(t *testing.T) {
	cases := map[string]bool{
		".~lock.Basic-Fantasy-RPG-Rules.odt#":      true,
		"basicF-ITA/.~lock.Basic-Fantasy-RPG.odt#": true,
		"docs/sub/.~lock.report.docx#":             true,
		"~$report.docx":                            true,
		"notes.txt":                                false,
		"basicF-ITA/Basic-Fantasy-RPG-Rules.odt":   false,
		"backup/rules.odt.bak":                     false,
		".~lock":                                   false,
	}
	for path, want := range cases {
		if got := Static(path); got != want {
			t.Errorf("Static(%q) = %v, want %v", path, got, want)
		}
	}
}

// The matcher must keep matching the other always-on rules after the list was
// moved out of the engine, including whole components at any depth.
func TestStaticMatchesComponentsAtAnyDepth(t *testing.T) {
	cases := map[string]bool{
		"build/out.bin":             true,
		"repo/dist/app.js":          true,
		"repo/.venv/lib/python.pyc": true,
		"repo/notes~":               true,
		"repo/.DS_Store":            true,
		"repo/src/main.go":          false,
		"rebuild/notes.txt":         false,
	}
	for path, want := range cases {
		if got := Static(path); got != want {
			t.Errorf("Static(%q) = %v, want %v", path, got, want)
		}
	}
}
