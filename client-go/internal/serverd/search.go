package serverd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"nasbox-go/internal/pathsearch"
)

const (
	defaultSearchLimit = 300
	maxSearchLimit     = 1000
)

type manifestSearchEntry struct {
	Path    string // decoded slash-separated relative path
	Digest  string
	Size    int64
	MTimeNS int64
}

// parseSearchArgs parses --search QUERY [--limit N] [--path PREFIX]. Flags may
// appear before or after the query; the query itself stays one argv element so
// spaces are preserved.
func parseSearchArgs(args []string) (query, prefix string, limit int, err error) {
	limit = defaultSearchLimit
	positional := make([]string, 0, 1)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case arg == "--limit" || strings.HasPrefix(arg, "--limit="):
			raw := ""
			if arg == "--limit" {
				if i+1 >= len(args) {
					return "", "", 0, fmt.Errorf("search: --limit richiede un valore")
				}
				i++
				raw = args[i]
			} else {
				raw = strings.TrimPrefix(arg, "--limit=")
			}
			parsed, parseErr := strconv.Atoi(raw)
			if parseErr != nil || parsed <= 0 {
				return "", "", 0, fmt.Errorf("search: --limit non valido %q", raw)
			}
			if parsed > maxSearchLimit {
				parsed = maxSearchLimit
			}
			limit = parsed
		case arg == "--path" || strings.HasPrefix(arg, "--path="):
			raw := ""
			if arg == "--path" {
				if i+1 >= len(args) {
					return "", "", 0, fmt.Errorf("search: --path richiede un valore")
				}
				i++
				raw = args[i]
			} else {
				raw = strings.TrimPrefix(arg, "--path=")
			}
			if !validRelative(raw) {
				return "", "", 0, fmt.Errorf("search: percorso non valido %q", raw)
			}
			prefix = raw
		case strings.HasPrefix(arg, "--"):
			return "", "", 0, fmt.Errorf("search: opzione sconosciuta %q", arg)
		default:
			positional = append(positional, arg)
		}
	}
	if len(positional) == 0 {
		return "", "", 0, fmt.Errorf("search: query mancante")
	}
	if len(positional) > 1 {
		return "", "", 0, fmt.Errorf("search: argomenti in eccesso")
	}
	query = positional[0]
	if strings.TrimSpace(query) == "" {
		return "", "", 0, fmt.Errorf("search: query vuota")
	}
	return query, prefix, limit, nil
}

func matchesSearchPrefix(path, prefix string) bool {
	if prefix == "" {
		return true
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// manifestSearchEntries reads one consistent snapshot of live file rows. It
// uses the SQLite index when available and falls back to the legacy text
// renderer when the derived database cannot be opened or synced.
func (c *Context) manifestSearchEntries() ([]manifestSearchEntry, error) {
	result := make([]manifestSearchEntry, 0, 256)
	err := c.withJournalLock(func() error {
		index, indexErr := openMetadataIndex(c.paths())
		if indexErr == nil {
			defer index.Close()
			indexErr = index.syncLocked()
		}
		if indexErr == nil {
			entries, err := index.searchEntries(c.Config["TOMBSTONE_TTL_DAYS"])
			if err == nil {
				result = result[:0]
				for _, entry := range entries {
					if internalPath.MatchString(entry.Path) || entry.Digest == "" {
						continue
					}
					result = append(result, manifestSearchEntry{
						Path: entry.Path, Digest: entry.Digest,
						Size: entry.Size, MTimeNS: entry.MTimeNS,
					})
				}
				return nil
			}
		}
		rows, legacyErr := c.renderManifestLegacy()
		if legacyErr != nil {
			return legacyErr
		}
		result = result[:0]
		for _, row := range rows[1:] {
			fields := strings.Split(row, "\t")
			if len(fields) < 6 {
				continue
			}
			decoded := decodeField(fields[0])
			digest := decodeField(fields[1])
			if decoded == "" || digest == "" || internalPath.MatchString(decoded) {
				continue
			}
			size, errSize := strconv.ParseInt(fields[2], 10, 64)
			mtime, errMTime := strconv.ParseInt(fields[3], 10, 64)
			if errSize != nil || errMTime != nil {
				continue
			}
			result = append(result, manifestSearchEntry{
				Path: decoded, Digest: digest, Size: size, MTimeNS: mtime,
			})
		}
		return nil
	})
	return result, err
}

func runManifestSearch(ctx *Context, args []string, out io.Writer) error {
	query, prefix, limit, err := parseSearchArgs(args)
	if err != nil {
		return err
	}
	entries, err := ctx.manifestSearchEntries()
	if err != nil {
		return err
	}
	candidates := make([]pathsearch.Candidate[manifestSearchEntry], 0, len(entries))
	for _, entry := range entries {
		if !matchesSearchPrefix(entry.Path, prefix) {
			continue
		}
		candidates = append(candidates, pathsearch.Candidate[manifestSearchEntry]{
			Item: entry, Path: entry.Path, MTime: entry.MTimeNS,
		})
	}
	matches := pathsearch.Rank(candidates, query, limit)
	writer := bufio.NewWriterSize(out, 64*1024)
	writer.WriteString("NASBOX_SEARCH_V1\n")
	for _, match := range matches {
		fmt.Fprintf(writer, "ROW\t%s\t%s\t%d\t%d\n",
			encodeField(match.Path), match.Item.Digest, match.Item.Size, match.MTime)
	}
	fmt.Fprintf(writer, "TOTAL=%d\n", len(matches))
	return writer.Flush()
}

func cmdManifestSearch(ctx *Context, args []string) error {
	return runManifestSearch(ctx, args, os.Stdout)
}
