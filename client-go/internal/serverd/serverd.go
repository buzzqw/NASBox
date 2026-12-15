// Package serverd contains the production Go NAS daemon (the installed
// daemon since 3.40). It keeps its wire format identical to the legacy
// server/sync-daemon-server.sh so older clients keep working.
package serverd

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var version = "3.45.0"

// LoadVersion allows a versioned binary to report its own version through a
// small sidecar file next to the executable. This is how --server-update-install
// makes the new version visible to --print-config without rebuilding Go code.
func LoadVersion() {
	executable, err := os.Executable()
	if err != nil {
		return
	}
	data, err := os.ReadFile(executable + ".version")
	if err != nil {
		return
	}
	if candidate := strings.TrimSpace(string(data)); candidate != "" {
		version = candidate
	}
}

// Options are the global flags accepted before the verb.
type Options struct {
	ConfigPath string
}

// ParseOptions removes global flags from argv and returns the verb and its
// arguments. It accepts "-c FILE" anywhere, like the bash script does.
func ParseOptions(args []string) (Options, []string, error) {
	var opts Options
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-c":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("-c richiede un file di configurazione")
			}
			i++
			opts.ConfigPath = args[i]
		case "--help", "-h":
			return opts, []string{"--help"}, nil
		default:
			rest = append(rest, args[i])
		}
	}
	if opts.ConfigPath == "" {
		opts.ConfigPath = os.Getenv("NASBOX_SERVER_CONF")
	}
	if opts.ConfigPath == "" {
		opts.ConfigPath = "/volume1/Varie/sync-daemon/server/server.conf"
	}
	return opts, rest, nil
}

// Context holds the resolved paths and the parsed server.conf.
type Context struct {
	Options    Options
	Config     map[string]string
	ServerDir  string
	StateDir   string
	ShareRoot  string
	ScriptPath string
	// Now makes maintenance scheduling testable; nil means time.Now.
	Now func() time.Time
	// passManifest is set for the duration of one maintenance pass so the
	// ~11 MB manifest is rendered at most once per pass. Client verbs leave it
	// nil and always read the current state.
	passManifest func() ([]string, error)
}

// cachedManifestRows shares one manifest render across all checks of a pass.
func (c *Context) cachedManifestRows() ([]string, error) {
	if c.passManifest != nil {
		return c.passManifest()
	}
	return c.renderManifest()
}

func (c *Context) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Open reads server.conf. Missing files are allowed: the bash daemon falls
// back to built-in defaults, and read-only commands must still work.
var configDefaults = map[string]string{
	"SHARE_ROOT": "", "RETENTION_DAYS": "30", "TOMBSTONE_TTL_DAYS": "0",
	"SYNC_LOCK_MAX_AGE_MINUTES": "0", "CHECK_INTERVAL_MINUTES": "60",
	"PRUNE_MAX_FILES_PER_PASS": "500", "TRASH_MAX_MB": "0",
	"TRASH_MIN_KEEP_DAYS": "7", "STAGING_RETENTION_HOURS": "168",
	"PRUNE_MAX_STAGING_PER_PASS": "20", "LOG_MAX_BYTES": "5242880",
	"JOURNAL_MAX_BYTES": "10485760", "JOURNAL_MAX_LINES": "50000",
	"LOG_RETENTION_DAYS": "30", "EVENTS_MAX_BYTES": "5242880",
	"STATE_TEMP_MAX_AGE_HOURS": "24", "FILE_STATES_PARALLELISM": "",
	"CHUNK_GC": "true", "CHUNK_GC_GRACE_HOURS": "24", "CHUNK_FSCK_DAYS": "7",
	"CHUNK_MAX_MB": "0", "CHUNK_SCRUB_HOUR": "3",
	"CHUNK_SCRUB_WINDOW_HOURS": "0", "CHUNK_SCRUB_NICE": "10",
	"ACCESS_LOG_MAX_BYTES": "5242880", "ACCESS_LOG_KEEP": "3",
	"SELF_CHECK_MIN_FREE_MB": "512",
}

func applyDefaults(cfg map[string]string) {
	for key, fallback := range configDefaults {
		if _, ok := cfg[key]; !ok {
			cfg[key] = fallback
		}
	}
}

func Open(opts Options) (*Context, error) {
	cfg, err := readConfig(opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	applyDefaults(cfg)
	serverDir := filepath.Dir(opts.ConfigPath)
	stateDir := value(cfg, "STATE_DIR", filepath.Join(serverDir, "state"))
	shareRoot := value(cfg, "SHARE_ROOT", "/volume1/NASBox")
	script, err := os.Executable()
	if err != nil {
		script = opts.ConfigPath
	}
	return &Context{
		Options: opts, Config: cfg, ServerDir: serverDir,
		StateDir: stateDir, ShareRoot: shareRoot, ScriptPath: script,
	}, nil
}

func (c *Context) Close() {}

// ensureJournalFiles mirrors the bash daemon's prelude: every verb except
// --metrics/--devices/--wait-for-revision creates the three state files.
func (c *Context) ensureJournalFiles() error {
	p := c.paths()
	if err := os.MkdirAll(p.Dir, 0o700); err != nil {
		return err
	}
	files := map[string]string{
		p.Journal:  "NASBOX_JOURNAL_V1\n",
		p.Manifest: "NASBOX_MANIFEST_V1\n",
		p.Revision: "0\n",
	}
	for path, content := range files {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	return nil
}

func value(cfg map[string]string, key, fallback string) string {
	if v, ok := cfg[key]; ok && v != "" {
		return v
	}
	return fallback
}

// readConfig parses KEY=VALUE lines, ignoring comments and inline comments.
// Values may be double quoted; trailing "# ..." is stripped when preceded by
// whitespace, matching the bash daemon's configuration style.
func readConfig(path string) (map[string]string, error) {
	out := map[string]string{}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		raw = strings.TrimSpace(stripInlineComment(raw))
		raw = strings.Trim(raw, `"'`)
		if key != "" {
			out[key] = raw
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func stripInlineComment(value string) string {
	if index := strings.Index(value, " #"); index >= 0 {
		return strings.TrimSpace(value[:index])
	}
	return value
}

// Dispatch routes a verb to its implementation.
func Dispatch(ctx *Context, verb string, args []string) error {
	switch verb {
	case "--metrics", "--devices", "--help", "-h", "--version", "--wait-for-revision":
	default:
		if err := ctx.ensureJournalFiles(); err != nil {
			return err
		}
	}
	switch verb {
	case "--help", "-h":
		return Usage()
	case "--version":
		fmt.Printf("sync-daemon-server v%s\n", version)
		return nil
	case "--capabilities":
		return cmdCapabilities(ctx)
	case "--print-config":
		return cmdPrintConfig(ctx)
	case "--status":
		return cmdStatus(ctx)
	case "--journal-status":
		return cmdJournalStatus(ctx)
	case "--diagnostics":
		return cmdDiagnostics(ctx)
	case "--self-check":
		return cmdSelfCheck(ctx, args)
	case "--devices":
		return cmdDevices(ctx)
	case "--metrics":
		return cmdMetrics(ctx)
	case "--manifest-export", "--manifest-export-delta":
		if verb == "--manifest-export-delta" {
			if len(args) == 0 {
				return fmt.Errorf("manifest export delta: since_revision mancante")
			}
			return cmdManifestExport(ctx, []string{args[0]})
		}
		return cmdManifestExport(ctx, args)
	case "--manifest-get":
		return cmdManifestGet(ctx, args)
	case "--search":
		return cmdManifestSearch(ctx, args)
	case "--browse-list":
		return cmdBrowseList(ctx, args)
	case "--history-list":
		return cmdHistoryList(ctx)
	case "--file-states-current":
		return ctx.cmdFileStates(true)
	case "--file-states":
		return ctx.cmdFileStates(false)
	case "--chunk-stats":
		return cmdChunkStats(ctx)
	case "--audit-orphans":
		return cmdAuditOrphans(ctx, args)
	case "--audit-adopt":
		return cmdAuditAdopt(ctx, args)
	case "--audit-phantoms":
		return cmdAuditPhantoms(ctx, args)
	case "--journal-forget":
		return cmdJournalForget(ctx)
	case "--chunk-gc":
		return cmdChunkGC(ctx, args)
	case "--chunk-fsck":
		return cmdChunkFsck(ctx, args)
	case "--chunk-snapshot-create":
		return cmdChunkSnapshotCreate(ctx, args)
	case "--chunk-snapshot-list":
		return cmdChunkSnapshotList(ctx)
	case "--chunk-restore":
		return cmdChunkRestore(ctx, args)
	case "--chunk-put-batch":
		return cmdChunkPutBatch(ctx)
	case "--chunk-has":
		return cmdChunkHas(ctx)
	case "--chunk-put-compressed":
		return cmdChunkPutCompressed(ctx)
	case "--chunk-get":
		return cmdChunkGet(ctx, args)
	case "--file-chunks":
		return cmdFileChunks(ctx, args)
	case "--chunk-ingest":
		return cmdChunkIngest(ctx, args)
	case "--history-chunks":
		return cmdHistoryChunks(ctx, args)
	case "--file-publish":
		return cmdFilePublish(ctx, args)
	case "--file-publish-batch":
		return cmdFilePublishBatch(ctx, args)
	case "--init-repository":
		return cmdInitRepository(ctx)
	case "--journal-append":
		return cmdJournalAppend(ctx)
	case "--staging-publish":
		return cmdStagingPublish(ctx)
	case "--transfer-wait":
		return cmdTransferWait(ctx)
	case "--checked-delete":
		return cmdCheckedDelete(ctx)
	case "--restore-batch":
		return cmdRestoreBatch(ctx)
	case "--rewind-dates":
		return cmdRewindDates(ctx, args)
	case "--rewind-plan":
		return cmdRewindPlan(ctx, args)
	case "--rewind-execute":
		return cmdRewindExecute(ctx, args)
	case "--browse-rename":
		return cmdBrowseRename(ctx)
	case "--browse-delete":
		return cmdBrowseDelete(ctx)
	case "--run-once":
		return cmdRunOnce(ctx)
	case "--start":
		return cmdStart(ctx)
	case "--stop":
		return cmdStop(ctx)
	case "--restart":
		return cmdRestart(ctx)
	case "--run-foreground":
		return cmdDaemonForeground(ctx)
	case "--web":
		return cmdWeb(ctx, args)
	case "--server-update-check":
		return cmdServerUpdateCheck(ctx)
	case "--server-update-install":
		return cmdServerUpdateInstall(ctx, args)
	case "--wait-for-revision":
		return cmdWaitForRevision(ctx, args)
	default:
		return fmt.Errorf("verbo %q non riconosciuto", verb)
	}
}

// Usage prints the supported commands.
func Usage() error {
	fmt.Printf(`sync-daemon-server v%s

Demone autonomo NASBox (implementazione Go di produzione).

Uso:
  nasbox-server -c FILE --print-config
  nasbox-server -c FILE --capabilities
  nasbox-server -c FILE --status
  nasbox-server -c FILE --journal-status
  nasbox-server -c FILE --metrics
  nasbox-server -c FILE --devices
  nasbox-server -c FILE --diagnostics
  nasbox-server -c FILE --self-check [--quick]
  nasbox-server -c FILE --manifest-export [SINCE]
  nasbox-server -c FILE --manifest-get PATH
  nasbox-server -c FILE --search QUERY [--limit N] [--path PREFIX]
  nasbox-server -c FILE --file-states
  nasbox-server -c FILE --history-list
  nasbox-server -c FILE --restore-batch

Datapath a chunk e manutenzione:
  nasbox-server -c FILE --audit-orphans [--list]
  nasbox-server -c FILE --audit-adopt [--dry-run]
  nasbox-server -c FILE --audit-phantoms [--forget] [--dry-run]
  nasbox-server -c FILE --journal-forget      (percorsi NUL-separati su stdin)
  nasbox-server -c FILE --chunk-stats
  nasbox-server -c FILE --chunk-gc [--dry-run] [--grace-hours N]
  nasbox-server -c FILE --chunk-fsck [--repair]
  nasbox-server -c FILE --chunk-snapshot-create DEVICE PATH [PATH...]
  nasbox-server -c FILE --chunk-snapshot-list
  nasbox-server -c FILE --chunk-restore ID PATH DEST
  nasbox-server -c FILE --rewind-dates [percorso]
  nasbox-server -c FILE --rewind-plan UNIX_TS [percorso]
  nasbox-server -c FILE --rewind-execute UNIX_TS DEVICE [percorso]

Servizio e aggiornamenti:
  nasbox-server -c FILE --start | --stop | --restart | --run-foreground
  nasbox-server -c FILE --web [INDIRIZZO]
  nasbox-server -c FILE --server-update-check
  nasbox-server -c FILE --server-update-install VERSION
`, version)
	return nil
}
