package engine

import (
	"os"
	"path/filepath"
	"testing"

	"nasbox-go/internal/config"
)

// A *.log or *.out is a LaTeX by-product only when its document is in the same
// folder: an application log must keep syncing.
func TestLatexBuildLogFollowsItsDocument(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "doc.tex", "x")
	writeFile(t, root, "doc.log", "x")
	writeFile(t, root, "doc.out", "x")
	writeFile(t, root, "notes/other.log", "x")
	writeFile(t, root, "slides/paper.ltx", "x")
	writeFile(t, root, "slides/paper.log", "x")

	cfg := config.New("")
	cfg.Set("local_root", root, false)

	cases := map[string]bool{
		"doc.log":          true,  // doc.tex beside it
		"doc.out":          true,  // doc.tex beside it
		"slides/paper.log": true,  // paper.ltx beside it
		"notes/other.log":  false, // no other.tex: a plain application log
		"notes/other.out":  false,
		"doc.tex":          false,
		"doc.aux":          true, // unambiguous LaTeX intermediate, always skipped
		"notes/report.pdf": false,
		"notes/data.jsonl": false,
		"notes/server.out": false,
	}
	for path, want := range cases {
		if got := excluded(cfg, path); got != want {
			t.Errorf("excluded(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestLatexBuildLogNeedsLocalRoot(t *testing.T) {
	cfg := config.New("")
	cfg.Set("local_root", "", false)
	if excluded(cfg, "doc.log") {
		t.Fatal("without a local root a .log must not be treated as a LaTeX by-product")
	}
}

func TestGlobalLogsAreNoLongerHardcoded(t *testing.T) {
	patterns := DefaultExcludePatterns()
	for _, banned := range []string{"*.log", "*.out"} {
		for _, pattern := range patterns {
			if pattern == banned {
				t.Fatalf("%q must not be a built-in exclusion: it is only skipped next to a .tex/.ltx", banned)
			}
		}
	}
	for _, wanted := range []string{"*.aux", "*.synctex.gz", ".git", "node_modules", "@eaDir"} {
		found := false
		for _, pattern := range patterns {
			if pattern == wanted {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("built-in rules lost %q", wanted)
		}
	}
}

// A user pattern is still allowed to exclude every log: that is an explicit,
// visible choice in Settings.
func TestUserPatternCanExcludeEveryLog(t *testing.T) {
	cfg := config.New("")
	cfg.Set("local_root", t.TempDir(), false)
	cfg.Set("exclude_patterns", []any{"*.log"}, false)
	if !excluded(cfg, "notes/other.log") {
		t.Fatal("a user pattern must keep excluding every .log")
	}
}

func writeFile(t *testing.T, root, relative, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
