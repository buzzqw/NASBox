// Command nasbox is the Go client's entry point. Phase 1 ships a headless
// binary so the decision engine can be tested side by side with the Python
// client before the native UI exists.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"nasbox-go/internal/classify"
	"nasbox-go/internal/config"
	"nasbox-go/internal/deletesafety"
	"nasbox-go/internal/diagnostics"
	"nasbox-go/internal/discover"
	"nasbox-go/internal/engine"
	"nasbox-go/internal/filelock"
	"nasbox-go/internal/history"
	"nasbox-go/internal/instance"
	"nasbox-go/internal/integration"
	"nasbox-go/internal/integrity"
	"nasbox-go/internal/ipc"
	"nasbox-go/internal/maintenance"
	"nasbox-go/internal/remote"
	"nasbox-go/internal/repository"
	"nasbox-go/internal/state"
	"nasbox-go/internal/transfer"
	"nasbox-go/internal/ui"
	"nasbox-go/internal/update"
	"nasbox-go/internal/version"
	"nasbox-go/internal/virtualfs"
)

// guiMemoryLimitBytes is the soft memory limit for the long-lived GUI
// process. Without it the Go default (GOGC=100, no limit) lets the heap grow
// to roughly twice the live set and returns freed pages to the OS only
// lazily: after days of sync passes a GUI whose live data is a few hundred
// MB was observed holding ~1.3 GB of RSS (2.1 GB at peak). The limit is
// soft — allocations above it still succeed, the GC just works harder and
// returns memory sooner — so a large legitimate burst (full manifest load,
// big transfer) is slowed, never blocked. An explicit GOMEMLIMIT in the
// environment always wins over this default.
const guiMemoryLimitBytes = 384 << 20

// applyGUIMemoryLimit sets the soft limit unless the user already chose one
// through GOMEMLIMIT. It reports whether it applied the default.
func applyGUIMemoryLimit() bool {
	if _, set := os.LookupEnv("GOMEMLIMIT"); set {
		return false
	}
	debug.SetMemoryLimit(guiMemoryLimitBytes)
	return true
}

// ghostFlag is set by -ghost/--ghost anywhere on the command line. It lets a
// normal installation start in consultation-only mode for one session without
// editing client.json; setting "mode": "ghost" does the same for autostart.
var ghostFlag bool

// extractGhostFlag removes the ghost switch before the subcommand is parsed,
// so both `nasbox -ghost gui` and `nasbox gui -ghost` work.
func extractGhostFlag(args []string) []string {
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		switch arg {
		case "-ghost", "--ghost":
			ghostFlag = true
		default:
			filtered = append(filtered, arg)
		}
	}
	return filtered
}

// ghostCommandAllowed keeps consultation mode safe: explicit browse/download/
// upload operations are allowed, but commands that run or alter the sync engine
// are not. A launcher must never turn "-ghost sync" into a full bidirectional pass.
func ghostCommandAllowed(command string) bool {
	switch command {
	case "sync", "undo", "confirm-delete", "remote-restore", "prune-trash", "virtual-migrate", "virtual-setup", "virtual-service", "virtual-evict", "evict", "pin", "virtual-demigrate":
		return false
	default:
		return true
	}
}

func main() {
	os.Args = extractGhostFlag(os.Args)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	command := os.Args[1]
	args := os.Args[2:]
	if ghostFlag && !ghostCommandAllowed(command) {
		fmt.Fprintf(os.Stderr, "comando %s non consentito in modalita' -ghost\n", command)
		os.Exit(2)
	}
	if !ghostFlag {
		// Best-effort housekeeping: stale download locks and pre-upgrade state
		// copies do not belong to any live process and only waste space.
		maintenance.Run()
	}
	switch command {
	case "version":
		fmt.Printf("%s %s\n", version.AppName, version.AppVersion)
	case "doctor":
		os.Exit(doctor(args))
	case "diagnostics-bundle":
		os.Exit(diagnosticsBundle(args))
	case "preview":
		preview(args)
	case "sync":
		syncOnce(args)
	case "undo":
		undoDeletions(args)
	case "confirm-delete":
		confirmDelete(args)
	case "browse-download", "download":
		browseDownload(args)
	case "browse":
		browse(args)
	case "upload":
		upload(args)
	case "remote-history":
		remoteHistory(args)
	case "remote-restore":
		remoteRestore(args)
	case "prune-trash":
		pruneTrash(args)
	case "prune-tombstones":
		pruneTombstones(args)
	case "audit":
		runAudit(args)
	case "find-nas":
		findNAS()
	case "server-check":
		serverCheck(args)
	case "bootstrap-check":
		bootstrapCheck(args)
	case "gui":
		gui(args)
	case "update-check":
		updateCheck(args)
	case "update-install":
		updateInstall(args)
	case "versions":
		openVersions(args)
	case "pin":
		pinCmd(args)
	case "evict", "virtual-evict":
		virtualEvict(args)
	case "reveal":
		revealCmd(args)
	case "show":
		sendOrStart("show", "")
	case "status":
		guiStatus()
	case "integrate":
		integrate(args)
	case "mount", "virtual-mount":
		virtualMount(args)
	case "virtual-migrate":
		virtualMigrate(args)
	case "virtual-setup":
		virtualSetup(args)
	case "virtual-service":
		virtualService(args)
	case "virtual-demigrate":
		virtualDemigrate(args)
	case "unmount":
		virtualUnmount(args)
	case "rewind":
		rewindCmd(args)
	case "server-update-check":
		serverUpdate(args, false)
	case "server-update-install":
		serverUpdate(args, true)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Println("uso: nasbox [-ghost] <comando> [opzioni]")
	fmt.Println("comandi: version, doctor, diagnostics-bundle, preview, sync, undo, confirm-delete,")
	fmt.Println("  browse-download|download, browse, upload, remote-history, remote-restore,")
	fmt.Println("  prune-trash, prune-tombstones, audit, find-nas, server-check, bootstrap-check, gui,")
	fmt.Println("  update-install, server-update-check, server-update-install, versions <percorso>...,")
	fmt.Println("  pin <percorso>..., evict <percorso>... (alias: virtual-evict), reveal <percorso>..., show,")
	fmt.Println("  status, integrate, mount [--mountpoint DIR] [--read-only], unmount [DIR],")
	fmt.Println("  virtual-migrate, virtual-setup, virtual-service, virtual-demigrate, rewind --to <data> [--execute]")
	fmt.Println("-ghost avvia solo la consultazione del NAS: nessun sync, download o upload automatico.")
}

func bootstrapConfig(cfg *config.Config) error {
	return bootstrapWith(remote.New(cfg), cfg, cfg.LocalRoot())
}

func bootstrapWith(client *remote.Client, cfg *config.Config, localRoot string) error {
	if err := client.Bootstrap(); err != nil {
		return err
	}
	return repository.Bind(localRoot, cfg.RepositoryID())
}

// startupUpdateRecovery runs before gui/sync so an interrupted update is
// repaired and a successfully started binary is confirmed. A rollback forces
// a restart; a first failed health check is only reported.
func startupUpdateRecovery() error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	if err := update.RollbackIfNeeded(binary); err != nil {
		fmt.Fprintln(os.Stderr, "recupero aggiornamento:", err)
		if errors.Is(err, update.ErrRollbackPerformed) {
			return err
		}
	}
	if err := update.ConfirmStartedOK(binary); err != nil {
		fmt.Fprintln(os.Stderr, "verifica aggiornamento:", err)
		if errors.Is(err, update.ErrRollbackPerformed) {
			return err
		}
	}
	return nil
}

func loadConfig(args []string) (*config.Config, error) {
	flags := flag.NewFlagSet("config", flag.ContinueOnError)
	path := flags.String("config", "", "percorso di client.json")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if *path != "" {
		return config.LoadFrom(*path)
	}
	return config.Load()
}

type doctorReport struct {
	Version          string              `json:"version"`
	ConfigPath       string              `json:"config_path"`
	LocalRoot        string              `json:"local_root"`
	Repository       string              `json:"repository"`
	Tracked          int                 `json:"tracked"`
	TrackedActive    int                 `json:"tracked_active"`
	TrackedTombstone int                 `json:"tracked_tombstones"`
	LocalObserved    int                 `json:"local_observed"`
	Undo             int                 `json:"undo"`
	LastErrors       []diagnostics.Entry `json:"last_errors"`
	ServerVersion    string              `json:"server_version,omitempty"`
	ServerReachable  bool                `json:"server_reachable"`
	ServerError      string              `json:"server_error,omitempty"`
	Lock             doctorLockReport    `json:"lock"`
	Backend          string              `json:"backend,omitempty"`
	RequestedBackend string              `json:"requested_backend,omitempty"`
	RsyncLocal       string              `json:"rsync_local,omitempty"`
	RsyncNAS         string              `json:"rsync_nas,omitempty"`
	RecoveryPending  int                 `json:"recovery_pending,omitempty"`
	RecoveryError    string              `json:"recovery_error,omitempty"`
	Realtime         string              `json:"realtime,omitempty"`
	NasCapabilities  string              `json:"nas_capabilities,omitempty"`
	NasHardware      string              `json:"nas_hardware,omitempty"`
	Error            string              `json:"error,omitempty"`
	DiagnosticsError string              `json:"diagnostics_error,omitempty"`
}

type doctorLockReport struct {
	Local  diagnostics.LocalLockStatus `json:"local"`
	Remote remoteLockReport            `json:"remote"`
}

type remoteLockReport struct {
	State         string `json:"state"`
	File          string `json:"file,omitempty"`
	AgeSeconds    int64  `json:"age_seconds"`
	OwnerID       string `json:"owner_id,omitempty"`
	OwnerHost     string `json:"owner_host,omitempty"`
	OwnerPID      string `json:"owner_pid,omitempty"`
	StartedAt     string `json:"started_at,omitempty"`
	Phase         string `json:"phase,omitempty"`
	ProgressDone  int64  `json:"progress_done"`
	ProgressTotal int64  `json:"progress_total"`
	Error         string `json:"error,omitempty"`
}

type serverProbe struct {
	RsyncNAS        string
	Version         string
	Reachable       bool
	Error           string
	RecoveryPending int
	RecoveryError   string
	RemoteLock      remoteLockReport
}

func doctor(args []string) int {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	jsonOutput := flags.Bool("json", false, "emetti un report JSON")
	cfgPath := flags.String("config", "", "percorso di client.json")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "uso: nasbox doctor [--json] [--config <file>]")
		return 2
	}

	report := doctorReport{
		Version:    version.AppVersion,
		LastErrors: make([]diagnostics.Entry, 0),
		Lock: doctorLockReport{
			Remote: remoteLockReport{State: "unknown"},
		},
	}
	if *cfgPath != "" {
		report.ConfigPath = *cfgPath
	} else {
		report.ConfigPath = config.DefaultPath()
	}

	logger, logErr := diagnostics.Open()
	if logErr != nil {
		report.DiagnosticsError = logErr.Error()
	} else {
		defer logger.Close()
		entries, recentErr := recentErrors(logger)
		if recentErr != nil {
			report.DiagnosticsError = recentErr.Error()
		} else {
			report.LastErrors = entries
		}
	}
	stateDir, dirErr := diagnostics.DefaultDir()
	if logger != nil {
		stateDir = logger.Dir()
	}
	if dirErr != nil {
		report.Lock.Local = diagnostics.LocalLockStatus{State: "unknown", Error: dirErr.Error()}
	} else {
		report.Lock.Local = diagnostics.ProbeLocalLock(stateDir)
	}

	var cfg *config.Config
	var err error
	if *cfgPath != "" {
		cfg, err = config.LoadFrom(*cfgPath)
	} else {
		cfg, err = config.Load()
	}
	if err != nil {
		report.Error = err.Error()
		if diagnosticErr := recordDiagnostic(logger, "DOCTOR_ERROR", report.ConfigPath, report.Error); diagnosticErr != nil {
			report.DiagnosticsError = diagnosticErr.Error()
		}
		if writeErr := writeDoctorReport(report, *jsonOutput); writeErr != nil {
			fmt.Fprintln(os.Stderr, writeErr)
		}
		return 1
	}

	store, err := state.Open(cfg)
	if err != nil {
		report.Error = err.Error()
	} else {
		defer store.Close()
		repositoryID := cfg.LocalRepositoryID()
		report.LocalRoot = cfg.LocalRoot()
		report.Repository = cfg.RepositoryID()
		report.Tracked = store.EntryCount(repositoryID)
		report.TrackedActive, report.TrackedTombstone = store.EntryStats(repositoryID)
		report.LocalObserved = store.LocalObservationCount(repositoryID)
		report.Undo = store.UndoCount(repositoryID, 24)
	}

	probe := probeServer(cfg)
	report.ServerVersion = probe.Version
	report.ServerReachable = probe.Reachable
	report.ServerError = probe.Error
	report.Lock.Remote = probe.RemoteLock
	report.RsyncNAS = probe.RsyncNAS
	report.RecoveryPending = probe.RecoveryPending
	report.RecoveryError = probe.RecoveryError
	report.Backend = transfer.EffectiveBackend(cfg)
	report.RequestedBackend = strings.ToLower(strings.TrimSpace(cfg.String("transfer_backend")))
	if report.Backend == "rsync" {
		report.RsyncLocal = transfer.LocalRsyncVersion()
		// The probe asks the login shell, which finds the system rsync. Transfers
		// may use a newer private one that the server advertises: show both, or the
		// line would contradict the capabilities right below it.
		if private := strings.TrimSpace(cfg.String("nas_rsync_path")); private != "" {
			effective := strings.TrimSpace(cfg.String("nas_rsync_version"))
			system := strings.TrimSpace(cfg.String("nas_rsync_system_version"))
			if effective != "" {
				if system != "" && system != effective {
					report.RsyncNAS = effective + " privato, sistema " + system
				} else {
					report.RsyncNAS = effective + " privato"
				}
			}
		}
	}
	report.Realtime = engine.RealtimeSummary(cfg)
	report.NasCapabilities = cfg.String("nas_capabilities")
	report.NasHardware = engine.CapabilitiesSummary(cfg)
	if !probe.Reachable && probe.Error != "" {
		report.Lock.Remote.Error = probe.Error
	}

	action := "DOCTOR"
	if report.Error != "" {
		action = "DOCTOR_ERROR"
	}
	if diagnosticErr := recordDiagnostic(logger, action, report.ConfigPath, report.Error); diagnosticErr != nil {
		report.DiagnosticsError = diagnosticErr.Error()
	}
	if err := writeDoctorReport(report, *jsonOutput); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if report.Error != "" {
		return 1
	}
	return 0
}

// doctorErrorWindow limits "ultimi errori" to recent problems: older entries
// (for example from the legacy Python client sharing client.log) are history,
// not the current state, and only produced false alarms.
const doctorErrorWindow = 24 * time.Hour

func recentErrors(logger *diagnostics.Logger) ([]diagnostics.Entry, error) {
	if logger == nil {
		return make([]diagnostics.Entry, 0), nil
	}
	entries, err := logger.Recent(2000)
	if err != nil {
		return nil, err
	}
	return summarizeErrors(entries, time.Now().Add(-doctorErrorWindow), 10), nil
}

// summarizeErrors returns the newest distinct ERROR entries after since. A
// message repeated many times (a failing tick) appears once, with the number
// of repetitions appended to its detail.
func summarizeErrors(entries []diagnostics.Entry, since time.Time, limit int) []diagnostics.Entry {
	result := make([]diagnostics.Entry, 0)
	position := map[string]int{}
	counts := map[string]int{}
	for index := len(entries) - 1; index >= 0; index-- {
		entry := entries[index]
		if entry.Level != "ERROR" || entry.Timestamp.Before(since) {
			continue
		}
		key := entry.Action + "\x00" + entry.Path + "\x00" + strings.Join(strings.Fields(entry.Detail), " ")
		if _, seen := position[key]; seen {
			counts[key]++
			continue
		}
		if len(result) >= limit {
			continue
		}
		position[key] = len(result)
		counts[key] = 1
		result = append(result, entry)
	}
	for key, at := range position {
		if counts[key] > 1 {
			result[at].Detail = fmt.Sprintf("%s (×%d)", result[at].Detail, counts[key])
		}
	}
	return result
}

func probeServer(cfg *config.Config) serverProbe {
	probe := serverProbe{
		RemoteLock: remoteLockReport{State: "unknown"},
	}
	if cfg == nil {
		probe.Error = "configurazione non disponibile"
		return probe
	}
	if strings.TrimSpace(cfg.String("nas_lan")) == "" &&
		strings.TrimSpace(cfg.String("nas_wan")) == "" &&
		strings.TrimSpace(cfg.String("jump_host")) == "" {
		probe.Error = "NAS non configurato"
		return probe
	}
	if strings.TrimSpace(cfg.RemoteScript()) == "" {
		probe.Error = "script server non configurato"
		return probe
	}
	client, err := remote.NewResolved(cfg)
	if err != nil {
		probe.Error = err.Error()
		return probe
	}
	values, err := client.PrintConfig()
	if err != nil {
		probe.Error = err.Error()
		return probe
	}
	probe.Reachable = true
	probe.Version = strings.TrimSpace(values["VERSION"])
	if probe.Version == "" {
		probe.Error = "versione server sconosciuta"
	}
	probe.RemoteLock = remoteLockFromValues(values)
	probe.RecoveryPending, _ = strconv.Atoi(strings.TrimSpace(values["RECOVERY_PENDING"]))
	probe.RecoveryError = strings.TrimSpace(values["RECOVERY_ERROR"])
	// rsync is a dependency of the optional rsync backend only. Probing it
	// while the client transfers chunks produced a misleading diagnostic.
	if transfer.EffectiveBackend(cfg) == "rsync" {
		if output, err := client.Run([]string{"rsync", "--version"}, nil, 20*time.Second); err == nil {
			probe.RsyncNAS = transfer.ParseRsyncVersion(string(output))
		}
	}
	return probe
}

func remoteLockFromValues(values map[string]string) remoteLockReport {
	status := remoteLockReport{
		State:     "unknown",
		File:      values["SYNC_LOCK_FILE"],
		OwnerID:   values["SYNC_LOCK_OWNER_ID"],
		OwnerHost: values["SYNC_LOCK_OWNER_HOST"],
		OwnerPID:  values["SYNC_LOCK_OWNER_PID"],
		StartedAt: values["SYNC_LOCK_STARTED_AT"],
		Phase:     values["SYNC_LOCK_PHASE"],
	}
	switch strings.ToLower(strings.TrimSpace(values["SYNC_LOCK_HELD"])) {
	case "true":
		status.State = "held"
	case "false":
		status.State = "free"
	}
	status.AgeSeconds, _ = strconv.ParseInt(values["SYNC_LOCK_AGE_SECONDS"], 10, 64)
	status.ProgressDone, _ = strconv.ParseInt(values["SYNC_LOCK_PROGRESS_DONE"], 10, 64)
	status.ProgressTotal, _ = strconv.ParseInt(values["SYNC_LOCK_PROGRESS_TOTAL"], 10, 64)
	return status
}

func recordDiagnostic(logger *diagnostics.Logger, action, path, detail string) error {
	if logger == nil {
		return nil
	}
	if err := logger.Log(action, path, detail); err != nil {
		return err
	}
	return logger.Event(action, path, detail)
}

func writeDoctorReport(report doctorReport, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	fmt.Printf("version:     %s\n", report.Version)
	fmt.Printf("config:      %s\n", report.ConfigPath)
	fmt.Printf("local root:  %s\n", report.LocalRoot)
	fmt.Printf("repository:  %s\n", report.Repository)
	fmt.Printf("tracked:     %d (attivi %d, tombstone %d; osservati locali %d)\n",
		report.Tracked, report.TrackedActive, report.TrackedTombstone, report.LocalObserved)
	fmt.Printf("undo count:  %d\n", report.Undo)
	if len(report.LastErrors) == 0 {
		fmt.Println("ultimi errori: nessuno nelle ultime 24 ore")
	} else {
		fmt.Println("ultimi errori (24 ore):")
		for _, entry := range report.LastErrors {
			fmt.Printf("  %s [%s] %s %s %s\n",
				entry.Timestamp.Format(time.RFC3339), entry.Level, entry.Action,
				entry.Path, strings.Join(strings.Fields(entry.Detail), " "))
		}
	}
	if report.ServerReachable {
		fmt.Printf("server:      %s (raggiungibile)\n", report.ServerVersion)
	} else {
		fmt.Printf("server:      non raggiungibile: %s\n", report.ServerError)
	}
	fmt.Printf("lock locale: %s", report.Lock.Local.State)
	if report.Lock.Local.Error != "" {
		fmt.Printf(" (%s)", report.Lock.Local.Error)
	}
	fmt.Println()
	fmt.Printf("lock NAS:    %s\n", formatRemoteLock(report.Lock.Remote))
	fmt.Printf("backend:     %s", valueOr(report.Backend, "rsync"))
	if report.RequestedBackend != "" && !strings.EqualFold(report.RequestedBackend, report.Backend) {
		fmt.Printf(" (richiesto %s)", report.RequestedBackend)
	}
	fmt.Println()
	if strings.EqualFold(report.Backend, "rsync") {
		fmt.Printf("rsync:       locale %s · NAS %s\n", valueOr(report.RsyncLocal, "?"), valueOr(report.RsyncNAS, "?"))
	} else {
		fmt.Printf("rsync:       non usato dal backend %s\n", report.Backend)
	}
	if report.RecoveryError != "" {
		fmt.Printf("recupero:   errore %s\n", report.RecoveryError)
	} else if report.RecoveryPending > 0 {
		fmt.Printf("recupero:   %d operazioni in sospeso\n", report.RecoveryPending)
	} else {
		fmt.Println("recupero:   nessuna operazione in sospeso")
	}
	fmt.Printf("tempo reale: %s\n", valueOr(report.Realtime, "?"))
	fmt.Printf("capacità NAS: %s\n", valueOr(report.NasHardware, "?"))
	if report.Error != "" {
		fmt.Println("errore:", report.Error)
	}
	if report.DiagnosticsError != "" {
		fmt.Println("diagnostica:", report.DiagnosticsError)
	}
	return nil
}

func formatRemoteLock(status remoteLockReport) string {
	if status.State == "held" {
		owner := strings.Join(nonempty(status.OwnerID, status.OwnerHost, status.OwnerPID), " / ")
		if owner == "" {
			owner = "sconosciuto"
		}
		if status.Phase != "" {
			owner += " (" + status.Phase + ")"
		}
		if status.ProgressTotal > 0 {
			owner += fmt.Sprintf(" %d/%d", status.ProgressDone, status.ProgressTotal)
		}
		return fmt.Sprintf("occupato da %s da %d secondi", owner, status.AgeSeconds)
	}
	if status.Error != "" {
		return status.State + ": " + status.Error
	}
	return status.State
}

func nonempty(values ...string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			result = append(result, value)
		}
	}
	return result
}

func diagnosticsBundle(args []string) int {
	flags := flag.NewFlagSet("diagnostics-bundle", flag.ContinueOnError)
	output := flags.String("output", "", "percorso del tar.gz da creare")
	cfgPath := flags.String("config", "", "percorso di client.json")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 || strings.TrimSpace(*output) == "" {
		fmt.Fprintln(os.Stderr, "uso: nasbox diagnostics-bundle --output <file> [--config <file>]")
		return 2
	}

	stateDir, dirErr := diagnostics.DefaultDir()
	logger, logErr := diagnostics.Open()
	warnings := make([]string, 0)
	if logErr != nil {
		warnings = append(warnings, "logger diagnostico non disponibile: "+logErr.Error())
		fmt.Fprintln(os.Stderr, "avviso:", logErr)
	} else {
		defer logger.Close()
		stateDir = logger.Dir()
	}
	if dirErr != nil {
		fmt.Fprintln(os.Stderr, "directory diagnostica:", dirErr)
		return 1
	}

	configPath := *cfgPath
	if configPath == "" {
		configPath = config.DefaultPath()
	}
	var cfg *config.Config
	var err error
	if *cfgPath != "" {
		cfg, err = config.LoadFrom(*cfgPath)
	} else {
		cfg, err = config.Load()
	}
	if err != nil {
		warnings = append(warnings, "configurazione non leggibile: "+err.Error())
		fmt.Fprintln(os.Stderr, "avviso: configurazione non leggibile:", err)
	}

	versions := map[string]any{
		"client_name":    version.AppName,
		"client_version": version.AppVersion,
		"go_version":     runtime.Version(),
		"os":             runtime.GOOS,
		"arch":           runtime.GOARCH,
		"config_path":    configPath,
	}
	if cfg != nil {
		versions["minimum_server_version"] = cfg.String("min_server_version")
		probe := probeServer(cfg)
		versions["server_version"] = probe.Version
		versions["server_reachable"] = probe.Reachable
		if probe.Error != "" {
			versions["server_error"] = probe.Error
		}
	} else {
		versions["server_reachable"] = false
	}

	if diagnosticErr := recordDiagnostic(logger, "DIAGNOSTICS_BUNDLE_START", *output, configPath); diagnosticErr != nil {
		warnings = append(warnings, "scrittura evento di avvio non riuscita: "+diagnosticErr.Error())
	}
	err = diagnostics.CreateBundle(diagnostics.BundleOptions{
		Output:     *output,
		StateDir:   stateDir,
		ConfigPath: configPath,
		Versions:   versions,
		Warnings:   warnings,
	})
	if err != nil {
		_ = recordDiagnostic(logger, "DIAGNOSTICS_BUNDLE_ERROR", *output, err.Error())
		fmt.Fprintln(os.Stderr, "creazione bundle diagnostico fallita:", err)
		return 1
	}
	if diagnosticErr := recordDiagnostic(logger, "DIAGNOSTICS_BUNDLE", *output, "bundle tar.gz redatto creato"); diagnosticErr != nil {
		fmt.Fprintln(os.Stderr, "avviso: bundle creato ma evento non registrabile:", diagnosticErr)
	}
	fmt.Println("bundle diagnostico:", *output)
	return 0
}

func updateCheck(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	manifest, err := update.Newest(cfg, remote.New(cfg))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("canale Go: %s %s\n", manifest.Channel, manifest.Version)
	if update.Available(manifest) {
		fmt.Printf("aggiornamento disponibile: %s -> %s\n", version.AppVersion, manifest.Version)
		if manifest.Notes != "" {
			fmt.Println(manifest.Notes)
		}
	} else {
		fmt.Println("nessun aggiornamento")
	}
}

func updateInstall(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binary, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	applied, versionName, err := update.Apply(cfg, remote.New(cfg), binary)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if applied {
		fmt.Printf("aggiornato a %s — riavvia il client\n", versionName)
	} else {
		fmt.Println("nessun aggiornamento")
	}
}

func browseDownload(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	if len(rest) < 1 {
		fmt.Fprintln(os.Stderr, "uso: nasbox download <percorso-remoto> [--config <file>]")
		os.Exit(2)
	}
	relative := rest[0]
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	client := remote.New(cfg)
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	if err := transfer.DownloadRemotePath(client, transfer.NewForConfig(cfg, client), relative); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("scaricato:", relative)
}

// splitConfigFlag accepts --config in any position: flag.Parse would stop at
// the first positional path, silently ignoring a trailing --config.
func splitConfigFlag(args []string) (string, []string) {
	path := ""
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--config" || arg == "-config":
			if i+1 < len(args) {
				path = args[i+1]
				i++
			}
		case strings.HasPrefix(arg, "--config="):
			path = strings.TrimPrefix(arg, "--config=")
		default:
			rest = append(rest, arg)
		}
	}
	return path, rest
}

func browse(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	path := ""
	if len(rest) > 0 {
		path = strings.Trim(rest[0], "/")
	}
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	entries, err := remote.New(cfg).BrowseList(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, entry := range entries {
		kind := "FILE"
		if entry.Kind == "DIR" {
			kind = "DIR "
		}
		fmt.Printf("%s\t%s\t%d\n", kind, pathJoin(path, entry.Name), entry.Size)
	}
}

func pathJoin(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func loadConfigFrom(path string) (*config.Config, error) {
	if path != "" {
		return config.LoadFrom(path)
	}
	return config.Load()
}

func upload(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	if len(rest) < 1 {
		fmt.Fprintln(os.Stderr, "uso: nasbox upload <file-locale> [percorso-remoto] [--config <file>]")
		os.Exit(2)
	}
	local := rest[0]
	remotePath := ""
	if len(rest) > 1 {
		remotePath = strings.Trim(rest[1], "/")
	} else {
		remotePath = filepath.Base(local)
	}
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	client := remote.New(cfg)
	if err := transfer.UploadLocalFiles(cfg, client, transfer.NewForConfig(cfg, client), store.DeviceID(), []transfer.LocalUpload{
		{Local: local, Remote: remotePath},
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("caricato:", remotePath)
}

func remoteHistory(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	versions, err := remote.New(cfg).HistoryList()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, version := range versions {
		fmt.Printf("%s\t%s\t%d\n", version.Original, version.Suffix, version.Size)
	}
}

func remoteRestore(args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "uso: nasbox remote-restore <percorso> <suffisso>")
		os.Exit(2)
	}
	cfg, err := loadConfig(args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	status, err := remote.New(cfg).RestoreVersion(args[0], args[1], store.DeviceID())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(status)
}

func runAudit(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	client := remote.New(cfg)
	raw, err := client.ManifestExport("")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	manifest, err := remote.ParseManifest(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	report := integrity.Run(cfg, manifest, version.AppVersion, nil)
	fmt.Printf("%s: %d file, %d differenze\n", report.Status, report.FilesChecked, len(report.Differences))
}

func bootstrapCheck(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := bootstrapConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("bootstrap NAS ok")
}

// findNAS lists the machines on the local network that look like a NAS.
func findNAS() {
	candidates := discover.Find(context.Background(), 5*time.Second)
	if len(candidates) == 0 {
		fmt.Println("nessun NAS trovato in rete")
		return
	}
	for _, candidate := range candidates {
		banner := candidate.Banner
		if banner == "" {
			banner = "-"
		}
		fmt.Printf("%-18s %-24s mdns=%-5v ssh=%s\n", candidate.IP, candidate.Name, candidate.MDNS, banner)
	}
}

func serverCheck(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	minimum := cfg.String("min_server_version")
	if minimum == "" {
		minimum = "3.16.0"
	}
	outdated, current, err := remote.New(cfg).ServerOutdated(minimum)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if outdated {
		fmt.Printf("server obsoleto: %s (richiesto %s)\n", current, minimum)
	} else {
		fmt.Printf("server ok: %s\n", current)
	}
}

func pruneTrash(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	removed, err := history.Prune(cfg.Int("retention_days_local"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("rimossi %d file dallo storico locale\n", removed)
}

func pruneTombstones(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	flags := flag.NewFlagSet("prune-tombstones", flag.ContinueOnError)
	all := flags.Bool("all", false, "rimuovi tutte le tombstone eleggibili, non solo quelle scadute")
	if err := flags.Parse(rest); err != nil {
		return
	}
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	cutoff := time.Time{}
	if !*all {
		days := cfg.Int("tombstone_ttl_days")
		if days <= 0 {
			fmt.Println("tombstone TTL disattivato: usa --all per pulire esplicitamente")
			return
		}
		cutoff = time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	}
	removed, err := store.PruneTombstones(cfg.LocalRepositoryID(), cfg.LocalRoot(), cutoff)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("rimosse %d tombstone\n", removed)
}

func confirmDelete(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	until, err := deletesafety.Shared().Confirm(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("cancellazioni di massa confermate fino a %s\n", time.Unix(int64(until), 0).Format(time.RFC3339))
}

func gui(args []string) {
	release, err := instance.Acquire()
	if err != nil {
		// Already running: bring the existing window forward instead of
		// failing, as people expect when they reopen a sync app.
		if _, sendErr := ipc.Send("show", ""); sendErr == nil {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer release()
	applyGUIMemoryLimit()
	if err := startupUpdateRecovery(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if ghostFlag {
		// -ghost is a per-launch override. Persist it only when the user set
		// "mode": "ghost" in client.json (e.g. for autostart on a dedicated PC).
		if err := cfg.Set("mode", "ghost", false); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	// Virtual folder is the client's only mode: an existing physical
	// installation is converted on the first GUI start after the update.
	// Failure is non-fatal: the physical folder keeps working until fixed.
	if migrated, err := autoVirtualizeExisting(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "cartella virtuale: conversione automatica non riuscita:", err)
	} else if migrated {
		if exe, exeErr := os.Executable(); exeErr == nil {
			if installErr := installVirtualService(exe, cfg.Path); installErr != nil {
				fmt.Fprintln(os.Stderr, "servizio del mount virtuale non installato:", installErr)
			}
		}
	}
	if cfg.LocalRoot() != "" {
		if err := bootstrapConfig(cfg); err != nil {
			// A PC already bound to a repository starts anyway (NAS off,
			// laptop away from home): the GUI shows "NAS non raggiungibile"
			// and the engine retries. Only a never-bootstrapped setup stops.
			if cfg.RepositoryID() == "" {
				fmt.Fprintln(os.Stderr, "bootstrap NAS fallito:", err)
				os.Exit(1)
			}
			fmt.Fprintln(os.Stderr, "NAS non raggiungibile all'avvio, riprovo in background:", err)
		}
	}
	var store *state.Store
	if cfg.LocalRoot() != "" {
		opened, err := state.Open(cfg)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		store = opened
		defer store.Close()
	}
	logger, logErr := diagnostics.Open()
	if logErr != nil {
		fmt.Fprintln(os.Stderr, "diagnostica non disponibile:", logErr)
	} else {
		defer logger.Close()
	}
	ui.Run(cfg, store, logger)
}

func syncOnce(args []string) {
	if err := startupUpdateRecovery(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := bootstrapConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "bootstrap NAS fallito:", err)
		os.Exit(1)
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	client := remote.New(cfg)
	transfers := transfer.NewForConfig(cfg, client)
	// Print every transferred file, as the GUI's activity list does; this
	// also exercises the same rsync progress stream from the command line.
	transfers.SetObservers(nil, func(event transfer.FileEvent) {
		arrow := "↓"
		if event.Upload {
			arrow = "↑"
		}
		fmt.Println(arrow, event.Path)
	})
	result, err := engine.SyncOnce(cfg, store, client, transfers)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if result.Blocked != "" {
		fmt.Println("BLOCCATO:", result.Blocked)
		return
	}
	fmt.Printf("caricati %d, scaricati %d, cancellati sul NAS %d, cancellati in locale %d, spostamenti rilevati %d, rinominati in locale %d, conflitti %d, saltati %d\n",
		result.Uploaded, result.Downloads, result.Deleted, result.LocalDeleted, result.Renames,
		result.LocalRenamed, result.Conflicts, result.Stale)
	if result.PrunedExcluded > 0 {
		fmt.Printf("%d voci di stato eliminate perché ora escluse dalle regole\n", result.PrunedExcluded)
	}
	if result.Local != nil && len(result.Local.Skipped) > 0 {
		fmt.Printf("%d link simbolici o file speciali ignorati\n", len(result.Local.Skipped))
	}
}

func undoDeletions(args []string) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	entries, err := store.RecentUndo(cfg.LocalRepositoryID(), 24, 500)
	if err != nil || len(entries) == 0 {
		fmt.Println("nessuna eliminazione recente da annullare")
		return
	}
	batches := map[string][]remote.RestoreRequest{}
	for _, item := range entries {
		batches[item.BatchID] = append(batches[item.BatchID], remote.RestoreRequest{
			Path: item.Path, VersionTS: item.VersionTS,
		})
	}
	client := remote.New(cfg)
	device := store.DeviceID()
	restored := 0
	for batchID, requests := range batches {
		statuses, err := client.RestoreBatch(requests, device)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		done := []string{}
		for path, status := range statuses {
			if status == "RESTORED" {
				done = append(done, path)
			}
		}
		if len(done) > 0 {
			_ = store.MarkUndoApplied(cfg.LocalRepositoryID(), batchID, done)
			restored += len(done)
		}
	}
	fmt.Printf("recuperati %d file dal cestino NAS\n", restored)
}

func preview(args []string) {
	flags := flag.NewFlagSet("preview", flag.ContinueOnError)
	manifestPath := flags.String("manifest", "", "file con l'output di --manifest-export")
	cfgPath := flags.String("config", "", "percorso di client.json")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *manifestPath == "" {
		fmt.Fprintln(os.Stderr, "serve --manifest <file> (per ora il Go client non scarica ancora dal NAS)")
		os.Exit(2)
	}
	var cfg *config.Config
	var err error
	if *cfgPath != "" {
		cfg, err = config.LoadFrom(*cfgPath)
	} else {
		cfg, err = config.Load()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	content, err := os.ReadFile(*manifestPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	manifest, err := remote.ParseManifest(content)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	report, err := engine.Preview(cfg, store, manifest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(report.Summary())
	for _, anomaly := range report.Anomalies {
		fmt.Printf("ANOMALIA %s: %d/%d (%.0f%%)\n",
			anomaly.Dir, anomaly.Missing, anomaly.Remote, anomaly.Ratio()*100)
	}
	for _, rename := range report.Renames {
		fmt.Printf("RENAME %s -> %s\n", rename.Missing, rename.Local)
	}
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// serverUpdate finds (and optionally installs) a newer server script
// published on the NAS as sync-daemon-server-<version>.sh.
func serverUpdate(args []string, install bool) {
	cfg, err := loadConfig(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	client := remote.New(cfg)
	values, err := client.PrintConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	current := values["VERSION"]
	update, err := client.FindAnyServerUpdate(current)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if update == nil {
		fmt.Printf("server %s: nessun aggiornamento\n", current)
		return
	}
	if update.Native {
		fmt.Printf("server %s: disponibile %s (demone Go)\n", current, update.Version)
	} else {
		fmt.Printf("server %s: disponibile %s (%s)\n", current, update.Version, update.Path)
	}
	if !install {
		return
	}
	if err := client.InstallServerUpdate(*update); err != nil {
		fmt.Fprintln(os.Stderr, "aggiornamento server fallito:", err)
		os.Exit(1)
	}
	fmt.Printf("server aggiornato a %s\n", update.Version)
}

// relativeToRoot maps an absolute (or relative) path inside the NASBox folder
// to the repository path; symlinks in the prefix are resolved.
func relativeToRoot(root, target string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("cartella NASBox non configurata")
	}
	absolute, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(filepath.Dir(absolute)); err == nil {
		absolute = filepath.Join(resolved, filepath.Base(absolute))
	}
	base := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		base = resolved
	}
	relative, err := filepath.Rel(base, absolute)
	if err != nil || relative == "." || strings.HasPrefix(relative, "..") {
		return "", fmt.Errorf("%s non e' dentro la cartella NASBox (%s)", target, root)
	}
	return filepath.ToSlash(relative), nil
}

// sendOrStart delivers a command to the running GUI or starts it with the
// command queued in NASBOX_OPEN_QUEUE (plus the legacy versions/rewind env
// variables) when it is not running.
func sendOrStart(command, argument string) {
	reply, err := sendIPC(command, argument)
	if err == nil {
		if reply != "" && reply != "ok" {
			fmt.Println(reply)
		}
		return
	}
	if err := startGUIWithQueue([]queuedCommand{{Command: command, Argument: argument}}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// virtualStateDir is ~/.local/state/sync-daemon (XDG_STATE_HOME aware),
// matching where the rest of the client keeps its state.
func virtualStateDir() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "sync-daemon")
}

const virtualMountMarker = ".nasbox-virtual-mount"

// validateDisjointDirs refuses overlapping directory choices (equal or
// nested either way), comparing canonical absolute paths.
func validateDisjointDirs(a, b string) error {
	ca, cb := canonicalDir(a), canonicalDir(b)
	if ca == cb || strings.HasPrefix(ca, cb+string(filepath.Separator)) || strings.HasPrefix(cb, ca+string(filepath.Separator)) {
		return fmt.Errorf("cartelle sovrapposte non ammesse: %s e %s", a, b)
	}
	return nil
}

func canonicalDir(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

// lazyUnmountFuse detaches a (possibly dead) FUSE mount at mountpoint.
func lazyUnmountFuse(mountpoint string) {
	for _, tool := range []string{"fusermount3", "fusermount"} {
		if path, lookErr := exec.LookPath(tool); lookErr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = exec.CommandContext(ctx, path, "-uz", mountpoint).Run()
			cancel()
			break
		}
	}
}

// mountpointResponsive probes an existing mountpoint without ever
// blocking forever: a mount left behind by a killed previous process
// can hang stat/readdir indefinitely, so the probe runs behind a hard
// timeout (same pattern as the GUI's mount state check).
func mountpointResponsive(mountpoint string) bool {
	done := make(chan bool, 1)
	go func() {
		_, err := os.ReadDir(mountpoint)
		done <- err == nil
	}()
	select {
	case ok := <-done:
		return ok
	case <-time.After(2 * time.Second):
		return false
	}
}

// watchVirtualMount is the mount process's self-healing watchdog. A
// file manager thread blocked on a wedged FUSE mount waits in the
// kernel indefinitely (there is no usable fusermount request timeout),
// so the mount must never stay wedged: if the mountpoint stops
// responding, this process exits and systemd (Restart=always) starts a
// fresh mount — pending app requests then fail with EIO and the app
// recovers instead of hanging forever. The bounded fetches in the
// FUSE layer handle the common case (a slow download); this covers a
// fully wedged server.
func watchVirtualMount(mountpoint string, done <-chan struct{}) {
	select {
	case <-done:
		return
	case <-time.After(15 * time.Second): // startup grace
	}
	failures := 0
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
		}
		if mountpointResponsive(mountpoint) {
			failures = 0
			continue
		}
		failures++
		fmt.Fprintf(os.Stderr, "virtualfs: mountpoint non risponde (%d/3, watchdog)\n", failures)
		if failures >= 3 {
			fmt.Fprintln(os.Stderr, "virtualfs: watchdog, riavvio del processo mount")
			os.Exit(1)
		}
	}
}

// prepareVirtualMountpoint creates the mountpoint if needed and refuses a
// non-empty directory that is not one of our own (mounting would shadow
// its contents).
func prepareVirtualMountpoint(mountpoint string) error {
	// Probe BEFORE any synchronous touch of the path (Lstat included):
	// on a wedged-but-alive FUSE server even a stat of the mount root
	// can block in the kernel indefinitely, which would defeat the
	// timeout probe entirely. mountpointResponsive fails fast for a
	// missing/plain path, and the lazy unmount it triggers is a quick
	// no-op (error ignored) when nothing is mounted there.
	if !mountpointResponsive(mountpoint) {
		// Dead mount from a killed previous process: detach it before
		// any MkdirAll/ReadDir touches the path (those can block in the
		// kernel on the dead connection).
		lazyUnmountFuse(mountpoint)
	}
	if err := os.MkdirAll(mountpoint, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(mountpoint)
	if err != nil {
		lazyUnmountFuse(mountpoint)
		if err := os.MkdirAll(mountpoint, 0o755); err != nil {
			return err
		}
		entries, err = os.ReadDir(mountpoint)
		if err != nil {
			return err
		}
	}
	for _, entry := range entries {
		if entry.Name() != virtualMountMarker {
			return fmt.Errorf("%s non e vuota: scegli una cartella vuota per il mount virtuale", mountpoint)
		}
	}
	marker := filepath.Join(mountpoint, virtualMountMarker)
	if _, err := os.Stat(marker); err != nil {
		if os.IsNotExist(err) {
			return os.WriteFile(marker, []byte("mount virtuale NASBox\n"), 0o644)
		}
		return err
	}
	return nil
}

// virtualMount serves the opt-in online-only mount. Default (read-write)
// mode backs the mount with the real synced folder: opening a
// not-yet-materialized file downloads it into the synced folder (and
// records its baseline, so the engine does not re-upload it), edits land
// in the synced folder and propagate through the normal engine/watcher.
// --read-only keeps the phase-1 behavior: separate cache, no writes.
// The index refreshes whenever the NAS manifest revision moves.
func virtualMount(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	flags := flag.NewFlagSet("mount", flag.ContinueOnError)
	mountpointFlag := flags.String("mountpoint", "", "cartella di mount (default: <local_root>-virtual)")
	cacheFlag := flags.String("cache-dir", "", "cache locale dei contenuti (default: stato/virtual-cache)")
	cacheMBFlag := flags.Int64("cache-size-mb", -1, "cap cache in MiB (0 = illimitata; default da config virtual_cache_max_mb, 2048)")
	readOnlyFlag := flags.Bool("read-only", false, "mount sola lettura su cache separata (fase 1); default: read-write sul root sincronizzato")
	if err := flags.Parse(rest); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if len(flags.Args()) > 0 {
		fmt.Fprintln(os.Stderr, "uso: nasbox mount [--mountpoint DIR] [--cache-dir DIR] [--cache-size-mb N]")
		os.Exit(2)
	}
	if err := startupUpdateRecovery(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Probe the routes once: with the NAS off the mount must not also wait
	// for the SSH timeout before falling back to the saved index.
	client, routeErr := remote.NewResolved(cfg)
	if routeErr != nil {
		client = remote.NewWithConnection(cfg, remote.Connection{Host: cfg.String("nas_lan")})
	}
	syncedRoot := cfg.LocalRoot() // read-only mode repoints local_root below
	indexPath := filepath.Join(virtualStateDir(), "virtual-index.json.gz")
	manifest, lastRev, startedOffline, err := initialVirtualManifest(func() (map[string]classify.RemoteState, int, error) {
		if routeErr != nil {
			return nil, 0, routeErr
		}
		if err := bootstrapWith(client, cfg, syncedRoot); err != nil {
			return nil, 0, fmt.Errorf("bootstrap NAS fallito: %w", err)
		}
		// Read the revision BEFORE the full export (runner's rule): the
		// cursor may lag the snapshot but must never jump ahead of it.
		revision := 0
		if status, statusErr := client.JournalStatus(); statusErr == nil {
			revision, _ = strconv.Atoi(status["MANIFEST_REVISION"])
		}
		raw, err := client.ManifestExport("")
		if err != nil {
			return nil, 0, fmt.Errorf("manifest NAS non disponibile: %w", err)
		}
		parsed, err := remote.ParseManifest(raw)
		if err != nil {
			return nil, 0, fmt.Errorf("manifest NAS non valido: %w", err)
		}
		return parsed, revision, nil
	}, indexPath, cfg.RepositoryID())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	savedIndex := newVirtualIndex(indexPath, cfg.RepositoryID())
	if !startedOffline {
		savedIndex.Update(manifest, lastRev)
	}
	defer func() {
		if err := savedIndex.Flush(); err != nil {
			fmt.Fprintf(os.Stderr, "virtualfs: indice locale non salvato: %v\n", err)
		}
	}()
	// offline makes opens of online-only files fail at once. It is cleared
	// only when the index is aligned with the NAS again.
	var offline atomic.Bool
	offline.Store(startedOffline)
	entriesFromManifest := func(m map[string]classify.RemoteState) []virtualfs.Entry {
		out := make([]virtualfs.Entry, 0, len(m))
		for p, st := range m {
			if st.Kind != "FILE" {
				continue
			}
			out = append(out, virtualfs.Entry{Path: p, Digest: st.Digest, Size: st.Size, MTimeNS: st.MTimeNS, Causal: st.Causal})
		}
		return out
	}
	entries := entriesFromManifest(manifest)
	stateDir := virtualStateDir()
	// Ghost (consultation) mode mounts read-only regardless of backing:
	// the mount is a view, never a write path into the synced folder.
	readOnly := *readOnlyFlag || cfg.Ghost() || ghostFlag
	cacheDir := *cacheFlag
	backingDir := cfg.LocalRoot()
	if readOnly {
		if cacheDir == "" {
			cacheDir = filepath.Join(stateDir, "virtual-cache")
		}
		backingDir = cacheDir
	}
	mountpoint := *mountpointFlag
	if mountpoint == "" {
		// Phase-3 (virtual_files) installs mount the user's folder itself;
		// transitional read-write mode mounts beside the real folder.
		if vm := cfg.String("virtual_mountpoint"); vm != "" {
			mountpoint = vm
		} else {
			mountpoint = cfg.LocalRoot() + "-virtual"
		}
	}
	if readOnly {
		// The phase-1 cache must stay disjoint from the synced folder:
		// fetch writes into it would otherwise land in the real tree
		// while read-only mode promised they never would.
		if err := validateDisjointDirs(backingDir, cfg.LocalRoot()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	// Single-mount lock (separate from the GUI instance lock: the mount
	// may run alongside the GUI).
	lockFile, err := os.OpenFile(filepath.Join(stateDir, "virtual-mount.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer lockFile.Close()
	if err := filelock.Lock(lockFile, true, true); err != nil {
		fmt.Fprintln(os.Stderr, "mount virtuale gia attivo (lock in uso)")
		os.Exit(1)
	}
	defer filelock.Unlock(lockFile)

	if err := prepareVirtualMountpoint(mountpoint); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	maxCache := *cacheMBFlag
	if maxCache < 0 {
		maxCache = int64(cfg.Int("virtual_cache_max_mb"))
		if maxCache == 0 {
			maxCache = 2048
		}
	}
	var maxCacheBytes int64
	if maxCache > 0 {
		maxCacheBytes = maxCache << 20
	}
	// Fetch backend root: read-write mode fetches straight into the real
	// synced folder (cfg already points there); read-only mode points it
	// at the separate cache. This dedicated process may mutate cfg after
	// bootstrap/manifest load — the GUI has its own process and config.
	if readOnly {
		if err := cfg.Set("local_root", backingDir, false); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	var store *state.Store
	if !readOnly {
		// Baseline recording on materialization (see hook below) needs the
		// shared state store, opened with the original local_root.
		opened, err := state.Open(cfg)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		store = opened
		defer store.Close()
	}
	transfers := transfer.NewForConfig(cfg, client)
	// OnAccess fires on every mount open; throttle the SQLite update per
	// path so repeated reads/opens do not hammer the shared state DB.
	var accessMu sync.Mutex
	lastAccessTouch := map[string]time.Time{}
	fsys, err := virtualfs.New(entries, virtualfs.Options{
		BackingDir:    backingDir,
		ReadOnly:      readOnly,
		SeparateCache: readOnly,
		MaxCacheBytes: maxCacheBytes,
		Excluded: func(rel string) bool {
			return engine.ExcludedPath(cfg, rel)
		},
		Fetch: func(rel string) error {
			if offline.Load() {
				return virtualfs.ErrOffline
			}
			return transfers.DownloadPath(rel)
		},
		OnMaterialized: func(rel string, e virtualfs.Entry) {
			if store == nil || e.Digest == "" {
				return
			}
			repository := cfg.LocalRepositoryID()
			baseline := state.EntryState{
				Digest: e.Digest, Size: e.Size, MTimeNS: e.MTimeNS, Causal: e.Causal,
			}
			if err := store.RecordEntry(repository, rel, baseline); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: baseline %s non registrata: %v\n", rel, err)
				return
			}
			// Align the local observation with the freshly recorded baseline:
			// the fetched bytes were not a local edit, so the next pass must
			// reuse this causal instead of inventing a newer local version.
			if err := store.RecordVirtualObservation(repository, rel, baseline); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: osservazione %s non allineata: %v\n", rel, err)
				return
			}
			// Materialized: it is a real backing file now, no longer a
			// placeholder (engine reads it from the backing scan).
			if err := store.DeleteVirtualOnly(repository, rel); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: rimozione registro %s: %v\n", rel, err)
			}
			// Track the auto-materialized file for later auto-eviction;
			// existing pin/modified/deadline fields are preserved.
			if err := store.MarkVirtualMaterialized(repository, rel, time.Now()); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: registrazione materializzato %s: %v\n", rel, err)
			}
		},
		OnAccess: func(rel string) {
			if store == nil {
				return
			}
			now := time.Now()
			accessMu.Lock()
			if last, ok := lastAccessTouch[rel]; ok && now.Sub(last) < time.Minute {
				accessMu.Unlock()
				return
			}
			if len(lastAccessTouch) > 4096 {
				lastAccessTouch = map[string]time.Time{}
			}
			lastAccessTouch[rel] = now
			accessMu.Unlock()
			if err := store.TouchVirtualAccess(cfg.LocalRepositoryID(), rel, now); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: ultimo accesso %s non aggiornato: %v\n", rel, err)
			}
		},
		OnUnlink: func(rel string) {
			if store == nil {
				return
			}
			repository := cfg.LocalRepositoryID()
			if err := store.DeleteVirtualOnly(repository, rel); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: rimozione registro %s (unlink): %v\n", rel, err)
			}
			if err := store.DeleteVirtualMaterialized(repository, rel); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: rimozione materializzato %s (unlink): %v\n", rel, err)
			}
		},
		OnRename: func(srcRel, dstRel string) {
			if store == nil {
				return
			}
			repository := cfg.LocalRepositoryID()
			if err := store.DeleteVirtualMaterializedPrefix(repository, srcRel); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: rimozione materializzato %s (rename): %v\n", srcRel, err)
			}
			// A stale row at the destination (from a previously deleted
			// path) must not carry its eviction deadline onto the renamed file.
			if err := store.DeleteVirtualMaterializedPrefix(repository, dstRel); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: rimozione materializzato %s (rename): %v\n", dstRel, err)
			}
			if err := store.DeleteVirtualOnly(repository, srcRel); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: rimozione registro %s (rename): %v\n", srcRel, err)
			}
			if err := store.DeleteVirtualOnly(repository, dstRel); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: rimozione registro %s (rename): %v\n", dstRel, err)
			}
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	handle, err := fsys.Mount(mountpoint)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer handle.Unmount()
	mode := "read-write"
	if readOnly {
		mode = "read-only"
	}
	fmt.Printf("mount virtuale %s: %s (%d file indicizzati, backing %s)\n", mode, mountpoint, len(entries), backingDir)
	fmt.Println("Ctrl+C o 'nasbox-go unmount' per smontare. L'indice si aggiorna da solo a ogni revisione NAS.")

	// Index refresh: when the NAS manifest revision moves, replay the
	// delta onto our manifest map and rebuild the FS index. The cursor
	// advances only after a successful Refresh; any mismatch (regressed
	// revision, base mismatch, parse failure) falls back to a full reload
	// read revision-first, exactly like the runner's loadManifest.
	refreshSeconds := cfg.Int("virtual_refresh_seconds")
	if refreshSeconds <= 0 {
		refreshSeconds = 60
	}
	done := make(chan struct{})
	defer close(done)
	go watchVirtualMount(mountpoint, done)
	statusRev := func() (int, error) {
		status, err := client.JournalStatus()
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(status["MANIFEST_REVISION"])
	}
	// The first snapshot after an offline start must not drop local copies.
	rebase := startedOffline
	apply := func(next map[string]classify.RemoteState, revision int) error {
		replace := fsys.Refresh
		if rebase {
			replace = fsys.Rebase
		}
		if err := replace(entriesFromManifest(next)); err != nil {
			return err
		}
		rebase = false
		manifest, lastRev = next, revision
		savedIndex.Update(next, revision)
		return nil
	}
	reloadFull := func() {
		revBefore, err := statusRev()
		if err != nil {
			fmt.Fprintf(os.Stderr, "virtualfs: refresh (stato): %v\n", err)
			return
		}
		raw, err := client.ManifestExport("")
		if err != nil {
			fmt.Fprintf(os.Stderr, "virtualfs: refresh (export): %v\n", err)
			return
		}
		parsed, err := remote.ParseManifest(raw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "virtualfs: refresh (parse): %v\n", err)
			return
		}
		if err := apply(parsed, revBefore); err != nil {
			fmt.Fprintf(os.Stderr, "virtualfs: refresh (indice): %v\n", err)
		}
	}
	setOffline := func(value bool) {
		if offline.Swap(value) == value {
			return
		}
		if value {
			fmt.Fprintln(os.Stderr, "virtualfs: NAS non raggiungibile, restano disponibili i file su questo PC")
		} else {
			fmt.Println("virtualfs: NAS di nuovo raggiungibile, indice aggiornato")
		}
	}
	// reconnect looks for a working route (LAN, WAN, bastion) and, after an
	// offline start, repeats the repository checks skipped at mount time.
	bootstrapped := !startedOffline
	reconnect := func() bool {
		if _, _, err := client.RefreshConnection(); err != nil {
			return false
		}
		if !bootstrapped {
			if err := bootstrapWith(client, cfg, syncedRoot); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: riconnessione: %v\n", err)
				return false
			}
			bootstrapped = true
		}
		return true
	}
	pause := func(wait time.Duration) bool {
		select {
		case <-done:
			return false
		case <-time.After(wait):
			return true
		}
	}
	const offlineRetry = 15 * time.Second
	const errorRetry = 5 * time.Second // WaitForRevision returns at once while behind
	go func() {
		// Wake on the NAS change feed (same primitive the sync engine uses)
		// so a remote change reaches the mount within a second or two; if
		// the feed is unavailable fall back to polling every
		// refreshSeconds, exactly as before.
		for {
			select {
			case <-done:
				return
			default:
			}
			if !bootstrapped && !reconnect() {
				if !pause(offlineRetry) {
					return
				}
				continue
			}
			// Coming back from offline the revision is compared right away.
			if !offline.Load() {
				wait, waitErr := client.WaitForRevision(lastRev, 55)
				if waitErr != nil {
					if !reconnect() {
						setOffline(true)
					} else if !pause(time.Duration(refreshSeconds) * time.Second) {
						return
					}
				} else if wait.Result == "TIMEOUT" {
					continue
				}
			}
			if offline.Load() && !reconnect() {
				if !pause(offlineRetry) {
					return
				}
				continue
			}
			rev, err := statusRev()
			if err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: refresh (stato): %v\n", err)
				if !pause(errorRetry) {
					return
				}
				continue
			}
			if rev == lastRev {
				setOffline(false)
				continue
			}
			if rev < lastRev {
				reloadFull()
				if lastRev == rev {
					setOffline(false)
				} else if !pause(errorRetry) {
					return
				}
				continue
			}
			raw, err := client.ManifestExport(strconv.Itoa(lastRev))
			if err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: refresh (delta): %v\n", err)
				if !pause(errorRetry) {
					return
				}
				continue
			}
			delta, err := remote.ParseManifestDelta(raw)
			if err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: refresh (parse delta): %v\n", err)
				reloadFull()
				continue
			}
			if delta.FallbackFull {
				// The delta payload already is the complete replacement.
				merged := remote.MergeDelta(nil, delta)
				if err := apply(merged, int(delta.CurrentRevision)); err != nil {
					fmt.Fprintf(os.Stderr, "virtualfs: refresh (indice): %v\n", err)
					if !pause(errorRetry) {
						return
					}
				}
				continue
			}
			if delta.BaseRevision != int64(lastRev) {
				reloadFull()
				continue
			}
			merged := remote.MergeDelta(manifest, delta)
			if err := apply(merged, rev); err != nil {
				fmt.Fprintf(os.Stderr, "virtualfs: refresh (indice): %v\n", err)
				if !pause(errorRetry) {
					return
				}
				continue
			}
			setOffline(false)
		}
	}()

	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	waitDone := make(chan struct{})
	go func() {
		handle.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-signals:
		_ = handle.Unmount()
		select {
		case <-waitDone:
		case <-signals:
			os.Exit(1)
		case <-time.After(5 * time.Second):
			os.Exit(1)
		}
	}
}

// virtualUnmount smonta il mount virtuale (default: <local_root>-virtual).
func virtualUnmount(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	_ = cfgPath
	flags := flag.NewFlagSet("unmount", flag.ContinueOnError)
	mountpointFlag := flags.String("mountpoint", "", "cartella di mount da smontare")
	if err := flags.Parse(rest); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	target := *mountpointFlag
	if target == "" && len(flags.Args()) > 0 {
		target = flags.Arg(0)
	}
	if target == "" {
		cfg, err := loadConfigFrom(cfgPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		// Phase-3 installs mount the user's folder itself; transitional
		// mode mounts beside the real folder.
		if vm := cfg.String("virtual_mountpoint"); vm != "" {
			target = vm
		} else {
			target = cfg.LocalRoot() + "-virtual"
		}
	}
	for _, tool := range []string{"fusermount3", "fusermount"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		out, err := exec.Command(path, "-u", target).CombinedOutput()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %s\n", tool, strings.TrimSpace(string(out)))
			os.Exit(1)
		}
		fmt.Println("smontato:", target)
		return
	}
	fmt.Fprintln(os.Stderr, "fusermount3/fusermount non trovato")
	os.Exit(1)
}

func guiStatus() {
	reply, err := ipc.Send("status", "")
	if err != nil {
		fmt.Println(err)
		os.Exit(3)
	}
	fmt.Println(reply)
}

// integrate installs (or with --remove removes) the file-manager entries.
func integrate(args []string) {
	remove := len(args) > 0 && args[0] == "--remove"
	var result integration.Result
	var err error
	if remove {
		result, err = integration.Remove()
	} else {
		binary, exeErr := os.Executable()
		if exeErr != nil {
			fmt.Fprintln(os.Stderr, exeErr)
			os.Exit(1)
		}
		result, err = integration.Install(binary)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("aggiornati: %s\n", strings.Join(result.Changed, ", "))
	if len(result.Skipped) > 0 {
		fmt.Printf("non installati: %s\n", strings.Join(result.Skipped, ", "))
	}
}
