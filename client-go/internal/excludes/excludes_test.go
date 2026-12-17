package excludes

import (
	"os"
	"path/filepath"
	"testing"
)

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

// A *.log or *.out next to its .tex/.ltx document is a LaTeX by-product the
// sync scan skips; the audit must skip it too, or it reports the same file
// forever. Without the document it is a real log and stays syncable.
func TestLatexBuildLogFollowsItsDocument(t *testing.T) {
	root := t.TempDir()
	for _, relative := range []string{"doc.tex", "doc.log", "doc.out", "slides/paper.ltx", "slides/paper.log", "notes/other.log"} {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]bool{
		"doc.log":          true,
		"doc.out":          true,
		"slides/paper.log": true,
		"notes/other.log":  false,
		"notes/other.out":  false,
		"doc.tex":          false,
		"notes/report.txt": false,
	}
	for path, want := range cases {
		if got := LatexBuildLog(root, path); got != want {
			t.Errorf("LatexBuildLog(%q) = %v, want %v", path, got, want)
		}
	}
	if LatexBuildLog("", "doc.log") {
		t.Error("without a local root a .log must not be treated as a LaTeX by-product")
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
