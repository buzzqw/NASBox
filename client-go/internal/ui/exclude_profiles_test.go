package ui

import (
	"strings"
	"testing"
)

// Adding a profile must never lose the user's own patterns, never duplicate a
// line and never add a line the client applies anyway: the list must show only
// what the user actually controls.
func TestMergeExcludePatternsKeepsUserList(t *testing.T) {
	always := alwaysActiveSet()
	merged, added, covered := mergeExcludePatterns(
		[]string{"sync-daemon/", "*.tmp"}, []string{"*.tmp", "*.log", "*.aux"}, always,
	)
	if strings.Join(merged, "|") != "sync-daemon/|*.tmp|*.log" {
		t.Fatalf("merged = %v", merged)
	}
	if strings.Join(added, "|") != "*.log" {
		t.Fatalf("added = %v", added)
	}
	if covered != 1 {
		t.Fatalf("covered = %d, want 1 (*.aux is built in)", covered)
	}
}

func TestMergeExcludePatternsIsIdempotent(t *testing.T) {
	always := alwaysActiveSet()
	merged, added, _ := mergeExcludePatterns([]string{"*.log"}, []string{"*.log"}, always)
	if len(added) != 0 || len(merged) != 1 {
		t.Fatalf("adding an already listed pattern changed the list: %v / %v", merged, added)
	}
}

// The dev profile is mostly built in already; its button must report that
// instead of writing lines that cannot be removed.
func TestDevProfileReportsCoveredPatterns(t *testing.T) {
	always := alwaysActiveSet()
	var dev []string
	for _, profile := range excludeProfiles {
		if profile.key == "settings.profile_dev" {
			dev = profile.patterns
		}
	}
	if len(dev) == 0 {
		t.Fatal("dev profile missing")
	}
	merged, added, covered := mergeExcludePatterns(nil, dev, always)
	if covered == 0 {
		t.Fatal("the dev profile should report its already-active patterns")
	}
	for _, pattern := range added {
		if always[normalizePattern(pattern)] {
			t.Fatalf("%q was added although it is always active", pattern)
		}
	}
	if len(merged) != len(added) {
		t.Fatalf("list and added disagree: %v / %v", merged, added)
	}
}

func TestProfilesHaveNoEmptyPatterns(t *testing.T) {
	for _, profile := range excludeProfiles {
		if profile.key == "" || len(profile.patterns) == 0 {
			t.Fatalf("incomplete profile: %+v", profile)
		}
		for _, pattern := range profile.patterns {
			if strings.TrimSpace(pattern) == "" || strings.TrimSpace(pattern) != pattern {
				t.Fatalf("profile %s has an invalid pattern %q", profile.key, pattern)
			}
		}
	}
}

func TestEntryLinesTrimsAndDropsBlanks(t *testing.T) {
	lines := entryLines("  *.log \n\n\t*.tmp\n")
	if strings.Join(lines, "|") != "*.log|*.tmp" {
		t.Fatalf("entryLines = %v", lines)
	}
}
