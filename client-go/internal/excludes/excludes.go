// Package excludes holds the exclusion patterns that every NASBox client
// applies regardless of its configuration. The sync scan, the NAS browser
// status and the integrity audit all read the same list from here, so a file
// that is deliberately never synced cannot be reported as "missing locally"
// by an audit any more.
package excludes

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// System lists the patterns every client always skips (tool caches, LaTeX
// intermediates, editor backups). They start from the Python client's
// DEFAULT_SYSTEM_EXCLUDES and no longer include a bare "*.log"/"*.out": those
// names belong to application logs and compiler output too, so the sync engine
// only skips them when the LaTeX document that generated them sits next to
// them. A profile in Settings can still exclude them everywhere.
//
// Every added entry changes what a client syncs, and engine's exclusions.go
// prunes the stored rows of paths that just became excluded.
var System = []string{
	".DS_Store", "Thumbs.db", "desktop.ini", ".~lock.*", "~$*", "*.tmp.*",
	"*.part", "*.crdownload", "__pycache__", "*.pyc", "*.pyo", ".venv",
	"venv", "node_modules", "*.swp", "*.swo", "*~", ".pytest_cache",
	".mypy_cache", ".ruff_cache", ".tox", ".coverage", "htmlcov", "*.egg-info",
	"*.aux", "*.fls", "*.fdb_latexmk", "*.synctex.gz", "*.toc", "*.lof",
	"*.lot", "*.bbl", "*.blg", "*.idx", "*.ind", "*.ilg", "*.xdv", "*.nav",
	"*.snm", "*.vrb", "*.bcf", "*.run.xml",
	// Build and tool output, kept here instead of in each client's config: the
	// two PCs used to carry their own lists and drifted (one synced build/dist,
	// the other did not), which made the same repository look different on each
	// machine. A per-PC config can still ADD exclusions, but these can no longer
	// be dropped by one side only.
	"build", "dist", "target", ".gradle", ".idea", ".vscode", ".next", ".cache",
	"*.class", "*.o", "*.obj",
}

// Static reports whether relative matches one of System, following the same
// rules as the sync matcher: a pattern without "/" matches any single path
// component, a pattern with "/" matches the repository-relative path. It does
// not touch the filesystem; the LaTeX .log/.out rule needs the local tree and
// lives in LatexBuildLog below, which every caller that has a local root
// (sync scan and integrity audit alike) applies on top of Static.
func Static(relative string) bool {
	clean := strings.TrimPrefix(strings.ReplaceAll(relative, `\`, "/"), "./")
	if clean == "" || clean == "." {
		return false
	}
	return compiled.match(clean)
}

// LatexSourceExtensions are the source files a LaTeX run compiles.
var LatexSourceExtensions = []string{".tex", ".ltx"}

// LatexBuildLogSuffixes are the two LaTeX intermediates whose names other
// programs use as well: "report.log" may be a LaTeX build log or an
// application log, and "build.out" may be a compiler output. Excluding them
// globally (as every version up to 1.30 did) silently stopped real logs from
// syncing.
var LatexBuildLogSuffixes = []string{".log", ".out"}

// LatexBuildLog reports whether relative (repository-relative, slash
// separated) is a LaTeX by-product because its document sits under root:
// beside "foo.log" the folder holds "foo.tex" (or "foo.ltx"). The check
// needs the local tree, so callers without a root get false. The sync scan
// and the integrity audit must both apply it: the scan skips these files, so
// an audit that compared them with the NAS digest reported a permanent
// "content_mismatch" that no sync could ever resolve.
func LatexBuildLog(root, relative string) bool {
	if root == "" {
		return false
	}
	clean := strings.TrimPrefix(strings.ReplaceAll(relative, `\`, "/"), "./")
	if len(clean) < 5 {
		return false
	}
	tail := clean[len(clean)-4:]
	matched := false
	for _, suffix := range LatexBuildLogSuffixes {
		if strings.EqualFold(tail, suffix) {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	stem := clean[:len(clean)-4]
	if stem == "" {
		return false
	}
	for _, extension := range LatexSourceExtensions {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(stem+extension))); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

type matcher struct {
	names     map[string]bool
	prefixes  []string
	suffixes  []string
	globs     []string
	fullExact map[string]bool
	fullGlobs []string
}

var compiled = compile(System)

func compile(patterns []string) *matcher {
	compiled := &matcher{names: map[string]bool{}, fullExact: map[string]bool{}}
	for _, raw := range patterns {
		pattern := strings.TrimSuffix(strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/")), "/")
		if pattern == "" {
			continue
		}
		meta := strings.ContainsAny(pattern, "*?[")
		switch {
		case strings.Contains(pattern, "/") && !meta:
			compiled.fullExact[pattern] = true
		case strings.Contains(pattern, "/"):
			compiled.fullGlobs = append(compiled.fullGlobs, pattern)
		case !meta:
			compiled.names[pattern] = true
		case strings.HasPrefix(pattern, "*") && !strings.ContainsAny(pattern[1:], "*?["):
			compiled.suffixes = append(compiled.suffixes, pattern[1:])
		case strings.HasSuffix(pattern, "*") && !strings.ContainsAny(pattern[:len(pattern)-1], "*?["):
			compiled.prefixes = append(compiled.prefixes, pattern[:len(pattern)-1])
		default:
			compiled.globs = append(compiled.globs, pattern)
		}
	}
	return compiled
}

func (m *matcher) match(relative string) bool {
	if m.fullExact[relative] {
		return true
	}
	for _, pattern := range m.fullGlobs {
		if matched, _ := path.Match(pattern, relative); matched {
			return true
		}
	}
	rest := relative
	for {
		part := rest
		slash := strings.IndexByte(rest, '/')
		if slash >= 0 {
			part = rest[:slash]
		}
		if m.names[part] {
			return true
		}
		for _, suffix := range m.suffixes {
			if strings.HasSuffix(part, suffix) {
				return true
			}
		}
		for _, prefix := range m.prefixes {
			if strings.HasPrefix(part, prefix) {
				return true
			}
		}
		for _, pattern := range m.globs {
			if matched, _ := path.Match(pattern, part); matched {
				return true
			}
		}
		if slash < 0 {
			return false
		}
		rest = rest[slash+1:]
	}
}
