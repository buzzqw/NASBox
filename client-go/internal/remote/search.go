package remote

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SearchEntry is one live file returned by the server manifest search.
type SearchEntry struct {
	Path    string
	Digest  string
	Size    int64
	MTimeNS int64
}

// ErrSearchUnsupported is returned when the NAS daemon does not advertise the
// manifest_search_v1 capability.
var ErrSearchUnsupported = errors.New("il demone NAS non supporta la ricerca nel manifest (manifest_search_v1): aggiorna il demone")

// Search queries the live manifest on the NAS. An empty pathPrefix searches
// the whole tree; limit <= 0 uses the server default.
func (c *Client) Search(query, pathPrefix string, limit int) ([]SearchEntry, error) {
	if !hasCapability(c.cfg.String("nas_capabilities"), "manifest_search_v1") {
		return nil, ErrSearchUnsupported
	}
	// Put the query after "--" so a query starting with "-" or equal to "--"
	// is never parsed as a server flag.
	args := []string{c.script(), "--search"}
	if pathPrefix != "" {
		args = append(args, "--path", pathPrefix)
	}
	if limit > 0 {
		args = append(args, "--limit", strconv.Itoa(limit))
	}
	args = append(args, "--", query)
	output, err := c.Run(args, nil, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return parseSearchEntries(output)
}

func parseSearchEntries(output []byte) ([]SearchEntry, error) {
	lines := strings.Split(strings.TrimRight(string(output), "\n"), "\n")
	if len(lines) == 0 || lines[0] != "NASBOX_SEARCH_V1" {
		return nil, fmt.Errorf("risposta search non valida")
	}
	entries := []SearchEntry{}
	for _, line := range lines[1:] {
		fields := strings.Split(line, "\t")
		if len(fields) < 5 || fields[0] != "ROW" {
			continue
		}
		size, errSize := strconv.ParseInt(fields[3], 10, 64)
		mtime, errMTime := strconv.ParseInt(fields[4], 10, 64)
		if errSize != nil || errMTime != nil {
			continue
		}
		path := decodeField([]byte(fields[1]))
		if path == "" {
			continue
		}
		entries = append(entries, SearchEntry{
			Path: path, Digest: fields[2], Size: size, MTimeNS: mtime,
		})
	}
	return entries, nil
}
