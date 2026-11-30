package ui

import (
	"strings"

	"nasbox-go/internal/engine"
)

// excludeProfile is a named bundle of exclude patterns offered in Settings.
// It is the Go counterpart of the Python client's EXCLUSION_PROFILES: adding
// one only writes lines into the user's own list, where they stay visible and
// can be removed one by one, exactly like a hand-typed pattern.
//
// The patterns a profile shares with the always-on rules (engine's built-in
// set) are not duplicated in the list: Settings reports them as "already
// active", because removing the line would not re-enable syncing for them.
type excludeProfile struct {
	key      string // i18n key holding the human name
	patterns []string
}

var excludeProfiles = []excludeProfile{
	{key: "settings.profile_latex", patterns: []string{
		"*.aux", "*.log", "*.idx", "*.ind", "*.ilg", "*.toc", "*.out",
		"*.fls", "*.fdb_latexmk", "*.synctex.gz", "*.synctex", "*.lot",
		"*.lof", "*.bbl", "*.blg", "*.xdv", "*.nav", "*.snm", "*.vrb",
		"*.bcf", "*.run.xml",
	}},
	{key: "settings.profile_dev", patterns: []string{
		".git/", "node_modules/", ".venv/", "venv/", "__pycache__/",
		"build/", "dist/", "target/", ".gradle/", ".idea/", ".vscode/",
		".next/", ".cache/", "*.pyc", "*.class", "*.o", "*.obj",
		".npm", ".yarn", ".pnpm-store", ".cargo", "obj", "coverage",
		"*.tsbuildinfo",
	}},
	{key: "settings.profile_office", patterns: []string{
		".~lock.*", "~$*", "*.tmp.*", "*.tmp", "~WRL*", "~WRD*",
		"*.part", "*.crdownload",
	}},
	{key: "settings.profile_os", patterns: []string{
		".DS_Store", "Thumbs.db", "desktop.ini", "@eaDir/",
		".directory", ".Spotlight-V100", ".Trashes", "lost+found",
	}},
}

// mergeExcludePatterns returns the user list with the profile patterns that
// are not there yet and not already covered by the always-on rules. added
// lists the new lines; covered counts the ones that need no line because the
// client applies them on every PC anyway.
func mergeExcludePatterns(current, profile []string, alwaysActive map[string]bool) (merged, added []string, covered int) {
	seen := make(map[string]bool, len(current)+len(profile))
	merged = make([]string, 0, len(current)+len(profile))
	for _, pattern := range current {
		trimmed := strings.TrimSpace(pattern)
		if trimmed == "" {
			continue
		}
		merged = append(merged, trimmed)
		seen[trimmed] = true
	}
	for _, pattern := range profile {
		if seen[pattern] {
			continue
		}
		if alwaysActive[normalizePattern(pattern)] {
			covered++
			continue
		}
		merged = append(merged, pattern)
		seen[pattern] = true
		added = append(added, pattern)
	}
	return merged, added, covered
}

// normalizePattern compares patterns the way the matcher reads them: the
// trailing slash of a folder pattern is not part of the rule.
func normalizePattern(pattern string) string {
	return strings.TrimSuffix(strings.TrimSpace(pattern), "/")
}

// alwaysActiveSet indexes the built-in rules for the Settings page.
func alwaysActiveSet() map[string]bool {
	patterns := engine.DefaultExcludePatterns()
	set := make(map[string]bool, len(patterns))
	for _, pattern := range patterns {
		set[normalizePattern(pattern)] = true
	}
	return set
}

// entryLines splits the patterns editor into trimmed, non-empty lines.
func entryLines(text string) []string {
	lines := make([]string, 0)
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}
