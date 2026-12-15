// Package deletesafety is the cumulative guard against mass deletions.
// It runs entirely on the PC and writes one small JSON file in XDG state.
package deletesafety

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"nasbox-go/internal/config"
	"nasbox-go/internal/filelock"
)

const (
	defaultWindow       = 3600.0
	defaultMaxPerWindow = 1000
	confirmSeconds      = 600
	maxEvents           = 4096
)

type event struct {
	Time      float64 `json:"t"`
	Count     int     `json:"c"`
	Direction string  `json:"d"`
}

type state struct {
	Events         []event `json:"events"`
	ConfirmedUntil float64 `json:"confirmed_until"`
}

var (
	mu     sync.Mutex
	shared *Guard
)

// Guard holds the rolling deletion history.
type Guard struct {
	path  string
	state state
}

func New() *Guard {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			base = filepath.Join(home, ".local", "state")
		}
	}
	return &Guard{path: filepath.Join(base, "sync-daemon", "delete-safety.json")}
}

// Shared returns the process-wide guard.
func Shared() *Guard {
	mu.Lock()
	defer mu.Unlock()
	if shared == nil {
		shared = New()
	}
	return shared
}

// acquire takes the cross-process lock that serializes every
// load-modify-save cycle. The in-process mutex alone cannot stop the GUI
// and a CLI sync from lost-updating each other's event batches, so each
// operation also flocks a stable lock file (the state file itself is
// replaced by rename, which would change its inode under the lock).
// Callers must already hold mu.
func (g *Guard) acquire() (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(g.path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(g.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := filelock.Lock(file, true, false); err != nil {
		file.Close()
		return nil, fmt.Errorf("delete-safety: lock: %w", err)
	}
	return func() {
		filelock.Unlock(file)
		file.Close()
	}, nil
}

// load reads the state file. It fails closed: anything other than a
// missing file (clean slate) is an error, so a corrupt or unreadable
// history blocks deletions instead of silently resetting the count to
// zero. Callers hold mu and the cross-process lock.
func (g *Guard) load() error {
	content, err := os.ReadFile(g.path)
	if err != nil {
		if os.IsNotExist(err) {
			g.state = state{}
			return nil
		}
		return fmt.Errorf("delete-safety: lettura stato (%s) fallita: %w", g.path, err)
	}
	var value state
	if err := json.Unmarshal(content, &value); err != nil {
		return fmt.Errorf("delete-safety: stato corrotto (%s): %w", g.path, err)
	}
	g.state = value
	return nil
}

func (g *Guard) save() error {
	if err := os.MkdirAll(filepath.Dir(g.path), 0o700); err != nil {
		return err
	}
	content, err := json.Marshal(g.state)
	if err != nil {
		return err
	}
	// Unique temp name: a fixed "<path>.tmp" shared by concurrent processes
	// could tear, and the torn JSON would then reset the guard (fail-open).
	tmp, err := os.CreateTemp(filepath.Dir(g.path), "."+filepath.Base(g.path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, g.path)
}

func windowSeconds(cfg *config.Config) float64 {
	if value, ok := cfg.Get("delete_safety_window_seconds").(float64); ok && value >= 60 {
		return value
	}
	return defaultWindow
}

func maxPerWindow(cfg *config.Config) int {
	if value, ok := cfg.Get("max_delete_files_per_window").(float64); ok && value >= 1 {
		return int(value)
	}
	return defaultMaxPerWindow
}

func (g *Guard) prune(window float64, now float64) {
	kept := g.state.Events[:0]
	for _, item := range g.state.Events {
		if now-item.Time <= window {
			kept = append(kept, item)
		}
	}
	g.state.Events = kept
}

// Check returns an error when a batch would exceed the cumulative limit.
// Any failure to read the guard state is also an error (fail-closed): the
// engine treats a non-BlockedError Check failure as "deletions held".
func (g *Guard) Check(cfg *config.Config, count int, direction string) error {
	if !cfg.Bool("delete_enabled") || count <= 0 {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	release, err := g.acquire()
	if err != nil {
		return err
	}
	defer release()
	if err := g.load(); err != nil {
		return err
	}
	now := float64(time.Now().UnixNano()) / 1e9
	window := windowSeconds(cfg)
	g.prune(window, now)
	total := count
	for _, item := range g.state.Events {
		total += item.Count
	}
	if total <= maxPerWindow(cfg) || now < g.state.ConfirmedUntil {
		return nil
	}
	return &BlockedError{Total: total, Limit: maxPerWindow(cfg)}
}

// Record adds a completed batch to the rolling history. It refuses to
// overwrite an unreadable/corrupt state file (the error surfaces to the
// caller) rather than silently restarting the count from zero.
func (g *Guard) Record(cfg *config.Config, count int, direction string) error {
	if !cfg.Bool("delete_enabled") || count <= 0 {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	release, err := g.acquire()
	if err != nil {
		return err
	}
	defer release()
	if err := g.load(); err != nil {
		return err
	}
	now := float64(time.Now().UnixNano()) / 1e9
	g.prune(windowSeconds(cfg), now)
	g.state.Events = append(g.state.Events, event{Time: now, Count: count, Direction: direction})
	if len(g.state.Events) > maxEvents {
		g.state.Events = g.state.Events[len(g.state.Events)-maxEvents:]
	}
	return g.save()
}

// Confirm allows crossing the limit for a short, explicit window. It is
// also the recovery path for a corrupt state file: the bad file is moved
// aside (delete-safety.json.corrupt-<timestamp>, kept for inspection)
// instead of being silently overwritten, and the history restarts empty
// under the user's explicit confirmation.
func (g *Guard) Confirm(cfg *config.Config) (float64, error) {
	mu.Lock()
	defer mu.Unlock()
	release, err := g.acquire()
	if err != nil {
		return 0, err
	}
	defer release()
	if err := g.load(); err != nil {
		quarantine := fmt.Sprintf("%s.corrupt-%d", g.path, time.Now().UnixNano())
		if renameErr := os.Rename(g.path, quarantine); renameErr != nil && !os.IsNotExist(renameErr) {
			return 0, fmt.Errorf("delete-safety: stato illeggibile (%v) e quarantena fallita: %w", err, renameErr)
		}
		g.state = state{}
	}
	seconds := float64(confirmSeconds)
	if value, ok := cfg.Get("delete_confirmation_seconds").(float64); ok && value >= 60 {
		seconds = value
	}
	g.state.ConfirmedUntil = float64(time.Now().UnixNano())/1e9 + seconds
	return g.state.ConfirmedUntil, g.save()
}

// IsConfirmed reports whether the user explicitly allowed mass deletions and
// the confirmation window is still open. It lets the other guards (folder
// ratio, batch limit) honour the same confirmation as the cumulative one.
func (g *Guard) IsConfirmed() bool {
	mu.Lock()
	defer mu.Unlock()
	release, err := g.acquire()
	if err != nil {
		return false // fail-closed: no confirmation without readable state
	}
	defer release()
	if err := g.load(); err != nil {
		return false
	}
	return float64(time.Now().UnixNano())/1e9 < g.state.ConfirmedUntil
}

type Snapshot struct {
	Used      int
	Limit     int
	Remaining int
	Confirmed bool
}

func (g *Guard) Snapshot(cfg *config.Config) Snapshot {
	mu.Lock()
	defer mu.Unlock()
	limit := maxPerWindow(cfg)
	release, err := g.acquire()
	if err != nil {
		return Snapshot{Used: limit, Limit: limit, Remaining: 0, Confirmed: false}
	}
	defer release()
	if err := g.load(); err != nil {
		// Fail-closed display: an unreadable history reports the whole
		// budget as used rather than a reassuring zero.
		return Snapshot{Used: limit, Limit: limit, Remaining: 0, Confirmed: false}
	}
	now := float64(time.Now().UnixNano()) / 1e9
	g.prune(windowSeconds(cfg), now)
	used := 0
	for _, item := range g.state.Events {
		used += item.Count
	}
	remaining := limit - used
	if remaining < 0 {
		remaining = 0
	}
	return Snapshot{
		Used: used, Limit: limit, Remaining: remaining,
		Confirmed: now < g.state.ConfirmedUntil,
	}
}

type BlockedError struct {
	Total, Limit int
}

func (e *BlockedError) Error() string {
	return "operazione bloccata: troppi file cancellati nell'ultima ora"
}
