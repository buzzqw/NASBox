package remote

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// RewindRestore is one file the server would restore from chunks.
type RewindRestore struct {
	Path   string
	Digest string
	Size   int64
}

// RewindPlan is the server-computed diff between the current tree and the
// tree at TargetTS.
type RewindPlan struct {
	TargetTS     int64
	Path         string
	KeepCommits  int
	TotalCommits int
	Restores     []RewindRestore
	Deletes      []string
	Unavailable  []string
	Truncated    bool
}

// RewindDateOption is one selectable rewind target date.
type RewindDateOption struct {
	Unix    int64
	Touched int
	Commit  int
}

// RewindDates lists selectable rewind target dates (newest first),
// optionally restricted to one path ("" = whole tree).
func (c *Client) RewindDates(onlyPath string) ([]RewindDateOption, error) {
	if !hasCapability(c.cfg.String("nas_capabilities"), "rewind_dates_v1") {
		return nil, fmt.Errorf("il demone NAS non dichiara rewind_dates_v1: aggiorna il demone per elencare le date di rewind")
	}
	args := []string{c.script(), "--rewind-dates"}
	if onlyPath != "" && onlyPath != "." {
		args = append(args, onlyPath)
	}
	output, err := c.Run(args, nil, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	return parseRewindDates(output)
}

func parseRewindDates(output []byte) ([]RewindDateOption, error) {
	options := []RewindDateOption{}
	lines := strings.Split(strings.TrimRight(string(output), "\n"), "\n")
	if len(lines) == 0 || lines[0] != "REWIND_DATES_V1" {
		return nil, fmt.Errorf("risposta rewind-dates non valida")
	}
	for _, line := range lines[1:] {
		fields := strings.Split(line, "\t")
		if fields[0] != "DATE" || len(fields) < 4 {
			continue
		}
		unix, errUnix := strconv.ParseInt(fields[1], 10, 64)
		commit, errCommit := strconv.Atoi(fields[2])
		touched, errTouched := strconv.Atoi(fields[3])
		if errUnix != nil || errCommit != nil || errTouched != nil {
			continue
		}
		options = append(options, RewindDateOption{Unix: unix, Touched: touched, Commit: commit})
	}
	return options, nil
}

// RewindResult summarizes an executed rewind.
type RewindResult struct {
	Restored    int
	Deleted     int
	Failed      int
	Unavailable int
	FailedPaths []string
}

// ParseRewindTime parses the user-facing rewind timestamps: RFC3339, a
// plain date (local midnight), "YYYY-MM-DD HH:MM[:SS]" in local time, or
// unix seconds.
func ParseRewindTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("data vuota")
	}
	if secs, err := strconv.ParseInt(value, 10, 64); err == nil && secs > 0 && !strings.ContainsAny(value, "-/: ") {
		return time.Unix(secs, 0), nil
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("data non valida: %q (es. 2026-12-01 15:04 oppure RFC3339)", value)
}

func (c *Client) requireRewindCapability() error {
	if hasCapability(c.cfg.String("nas_capabilities"), "rewind_v1") {
		return nil
	}
	return fmt.Errorf("il demone NAS non dichiara rewind_v1: aggiorna il demone (almeno 3.42.0) per usare il rewind")
}

// requireRewindCapabilityForPath additionally requires the rewind_path_v1
// capability when the rewind is scoped to a single path: an older server
// advertising only rewind_v1 would silently ignore the path argument and
// rewind the whole tree.
func (c *Client) requireRewindCapabilityForPath(onlyPath string) error {
	if err := c.requireRewindCapability(); err != nil {
		return err
	}
	if onlyPath != "" && onlyPath != "." && !hasCapability(c.cfg.String("nas_capabilities"), "rewind_path_v1") {
		return fmt.Errorf("il demone NAS non dichiara rewind_path_v1: aggiorna il demone per usare il rewind su un singolo percorso")
	}
	return nil
}

// RewindPlan asks the server for the diff without changing anything.
func (c *Client) RewindPlan(targetUnix int64, onlyPath string) (*RewindPlan, error) {
	if err := c.requireRewindCapabilityForPath(onlyPath); err != nil {
		return nil, err
	}
	args := []string{c.script(), "--rewind-plan", strconv.FormatInt(targetUnix, 10)}
	if onlyPath != "" && onlyPath != "." {
		args = append(args, onlyPath)
	}
	output, err := c.Run(args, nil, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	plan, err := ParseRewindPlan(output)
	if err != nil {
		return nil, err
	}
	// The server echoes the applied filter as PATH= (absent on an older
	// server that ignored the argument): a scoped request must be
	// confirmed, otherwise the plan would cover the whole tree.
	if wanted := strings.Trim(onlyPath, "/"); wanted != "" && wanted != "." && plan.Path != wanted {
		return nil, fmt.Errorf("il demone NAS non ha confermato il filtro percorso del rewind (atteso %q, ricevuto %q): aggiorna il demone", wanted, plan.Path)
	}
	return plan, nil
}

// ParseRewindPlan parses the --rewind-plan wire format.
func ParseRewindPlan(output []byte) (*RewindPlan, error) {
	plan := &RewindPlan{}
	lines := strings.Split(strings.TrimRight(string(output), "\n"), "\n")
	if len(lines) == 0 || lines[0] != "REWIND_PLAN_V1" {
		return nil, fmt.Errorf("risposta rewind-plan non valida")
	}
	for _, line := range lines[1:] {
		key, value, found := strings.Cut(line, "=")
		if found {
			switch key {
			case "TARGET_TS":
				plan.TargetTS, _ = strconv.ParseInt(value, 10, 64)
			case "PATH":
				plan.Path = decodeField([]byte(value))
			case "KEEP_COMMITS":
				plan.KeepCommits, _ = strconv.Atoi(value)
			case "TOTAL_COMMITS":
				plan.TotalCommits, _ = strconv.Atoi(value)
			case "TRUNCATED":
				plan.Truncated = value == "1"
			}
			continue
		}
		fields := strings.Split(line, "\t")
		switch fields[0] {
		case "RESTORE":
			if len(fields) >= 2 {
				op := RewindRestore{Path: decodeField([]byte(fields[1]))}
				if len(fields) > 2 {
					op.Digest = fields[2]
				}
				if len(fields) > 3 {
					op.Size, _ = strconv.ParseInt(fields[3], 10, 64)
				}
				plan.Restores = append(plan.Restores, op)
			}
		case "DELETE":
			if len(fields) >= 2 {
				plan.Deletes = append(plan.Deletes, decodeField([]byte(fields[1])))
			}
		case "UNAVAILABLE":
			if len(fields) >= 2 {
				plan.Unavailable = append(plan.Unavailable, decodeField([]byte(fields[1])))
			}
		}
	}
	if plan.TargetTS == 0 {
		return nil, fmt.Errorf("risposta rewind-plan senza TARGET_TS")
	}
	return plan, nil
}

// RewindExecute applies the rewind under the NAS lease.
func (c *Client) RewindExecute(targetUnix int64, device string, onlyPath string) (*RewindResult, error) {
	if err := c.requireRewindCapabilityForPath(onlyPath); err != nil {
		return nil, err
	}
	args := []string{c.script(), "--rewind-execute", strconv.FormatInt(targetUnix, 10), device}
	if onlyPath != "" && onlyPath != "." {
		args = append(args, onlyPath)
	}
	output, err := c.RunLocked(args, nil, device, 10*time.Minute)
	if err != nil {
		return nil, err
	}
	return ParseRewindResult(output)
}

// ParseRewindResult parses the --rewind-execute wire format.
func ParseRewindResult(output []byte) (*RewindResult, error) {
	result := &RewindResult{}
	lines := strings.Split(strings.TrimRight(string(output), "\n"), "\n")
	if len(lines) == 0 || lines[0] != "REWIND_DONE_V1" {
		return nil, fmt.Errorf("risposta rewind-execute non valida")
	}
	for _, line := range lines[1:] {
		key, value, found := strings.Cut(line, "=")
		if found {
			switch key {
			case "RESTORED":
				result.Restored, _ = strconv.Atoi(value)
			case "DELETED":
				result.Deleted, _ = strconv.Atoi(value)
			case "FAILED":
				result.Failed, _ = strconv.Atoi(value)
			case "UNAVAILABLE":
				result.Unavailable, _ = strconv.Atoi(value)
			}
			continue
		}
		fields := strings.Split(line, "\t")
		if fields[0] == "FAILED_PATH" && len(fields) >= 2 {
			result.FailedPaths = append(result.FailedPaths, decodeField([]byte(fields[1])))
		}
	}
	return result, nil
}
