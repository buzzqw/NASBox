// Package transfer wraps rsync for the Go client. It reuses rsync's own delta
// algorithm (rolling checksum) instead of building a block index on the NAS.
package transfer

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nasbox-go/internal/config"
	"nasbox-go/internal/history"
	"nasbox-go/internal/paths"
	"nasbox-go/internal/remote"
)

// runRsync is the single rsync spawn point. Tests replace it to capture the
// exact argv (synthetic commands) without starting a real transfer.
var runRsync = func(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "rsync", args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if vanishedOnly(err) {
			return nil, nil
		}
		return stderr.Bytes(), fmt.Errorf("rsync: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil, nil
}

type Transfer struct {
	cfg    *config.Config
	client *remote.Client
	// ctxMu guards ctx: Cancel (UI goroutine) replaces it while a pass is
	// reading it on the runner goroutine. Same pattern as the chunks backend.
	ctxMu sync.RWMutex
	ctx   context.Context

	// replaceClient overrides the NAS calls of UploadReplace in tests.
	replaceClient replaceRemote

	observerMu sync.Mutex
	onProgress ProgressHandler
	onFile     FileHandler

	hintMu    sync.Mutex
	sizeHints map[string]int64
}

func New(cfg *config.Config, client *remote.Client) *Transfer {
	return &Transfer{cfg: cfg, client: client, ctx: context.Background()}
}

// SetContext makes in-flight transfers cancellable.
func (t *Transfer) SetContext(ctx context.Context) {
	if ctx != nil {
		t.ctxMu.Lock()
		t.ctx = ctx
		t.ctxMu.Unlock()
	}
}

func (t *Transfer) context() context.Context {
	t.ctxMu.RLock()
	defer t.ctxMu.RUnlock()
	if t.ctx == nil {
		return context.Background()
	}
	return t.ctx
}

// sshArgs returns the rsync -e value from the same SSHBuilder used by server
// commands and updates, so ports, jump, pinning and multiplexing never drift.
func (t *Transfer) sshArgs() string { return t.client.Builder().EArg() }

func (t *Transfer) remoteSpec(path string) string { return t.client.Builder().RemoteSpec(path) }

func (t *Transfer) bandwidthLimit(upload bool) int {
	if upload {
		if limit := t.cfg.Int("bandwidth_upload_kbps"); limit > 0 {
			return limit
		}
	} else if limit := t.cfg.Int("bandwidth_download_kbps"); limit > 0 {
		return limit
	}
	return t.cfg.Int("bandwidth_kbps")
}

// remoteRsyncPath is the private rsync the NAS advertises, if any. The system
// binary keeps serving DSM; the client only asks this one for its own transfers
// via --rsync-path. Empty means "use whatever the login shell finds", which is
// the behaviour of every release before the capability existed.
func (t *Transfer) remoteRsyncPath() string {
	return strings.TrimSpace(t.cfg.String("nas_rsync_path"))
}

// withRemoteRsync inserts --rsync-path when the NAS offered one. It must come
// before the endpoints (the last two arguments of every command we build).
func (t *Transfer) withRemoteRsync(args []string) []string {
	path := t.remoteRsyncPath()
	if path == "" {
		return args
	}
	option := "--rsync-path=" + path
	for _, existing := range args {
		if strings.HasPrefix(existing, "--rsync-path=") {
			return args
		}
	}
	return append(args[:len(args)-2:len(args)-2], append([]string{option}, args[len(args)-2:]...)...)
}

func (t *Transfer) shouldCompress() bool {
	switch strings.ToLower(t.cfg.String("compression_mode")) {
	case "on":
		return true
	case "off":
		return false
	default:
		ip := net.ParseIP(t.client.Connection().Host)
		return ip == nil || !ip.IsPrivate()
	}
}

// DownloadPath fetches one remote relative path into the same local path.
func (t *Transfer) DownloadPath(relative string) error {
	return t.downloadPath(relative, false)
}

// DownloadPathWithBackup keeps the current local file in the local trash before
// rsync replaces it.
func (t *Transfer) DownloadPathWithBackup(relative string) error {
	return t.downloadPath(relative, true)
}

func (t *Transfer) downloadPath(relative string, backup bool) error {
	if relative == "" {
		return fmt.Errorf("percorso remoto vuoto")
	}
	if err := t.client.ValidateHostKeyPin(context.Background()); err != nil {
		return err
	}
	root := t.cfg.LocalRoot()
	local, err := paths.SafeDestination(root, relative)
	if err != nil {
		return err
	}
	// The NAS runs rsync 3.1.2, which rejects --mkpath (rsync >= 3.2.3): the
	// local parent directory is created here instead.
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return err
	}
	remotePath := strings.TrimSuffix(t.cfg.RemotePrefix(), "/") + "/" + relative
	args := []string{
		"-a", "--partial", "--partial-dir=.sync-partial",
		"--ignore-times", "--protect-args", "-e", t.sshArgs(),
		t.remoteSpec(remotePath), local,
	}
	args = t.withRemoteRsync(args)
	if limit := t.bandwidthLimit(false); limit > 0 {
		args = append(args[:1], append([]string{"--bwlimit", fmt.Sprint(limit)}, args[1:]...)...)
	}
	if t.shouldCompress() {
		args = append(args, "--compress")
	}
	if backup {
		backupArgs, err := localBackupArgs()
		if err != nil {
			return err
		}
		args = append(args[:len(args)-2:len(args)-2], append(backupArgs, args[len(args)-2:]...)...)
	}
	_, err = t.runObserved(t.context(), nil, false, 1, args)
	return err
}

// BuildCommand returns the exact rsync argv for a batch (also used by tests).
func (t *Transfer) BuildCommand(paths []string, upload bool) ([]string, []byte) {
	root := t.cfg.LocalRoot()
	remoteSpec := t.remoteSpec(strings.TrimSuffix(t.cfg.RemotePrefix(), "/") + "/")
	args := []string{
		"-a", "--partial", "--partial-dir=.sync-partial", "--fuzzy",
		// No --mkpath: rsync forwards options to the NAS (rsync 3.1.2), which
		// aborts on unknown ones. --files-from implies --relative, so parent
		// directories are created anyway.
		"--delay-updates", "--ignore-times", "--protect-args",
		"--files-from=-", "--from0", "-e", t.sshArgs(),
	}
	if t.shouldCompress() {
		args = append(args, "--compress")
	}
	if limit := t.bandwidthLimit(upload); limit > 0 {
		args = append(args, "--bwlimit", fmt.Sprint(limit))
	}
	source, destination := remoteSpec, root
	if upload {
		source, destination = root, remoteSpec
	}
	args = append(args, source, destination)
	args = t.withRemoteRsync(args)
	var payload bytes.Buffer
	for _, path := range paths {
		payload.WriteString(path)
		payload.WriteByte(0)
	}
	return args, payload.Bytes()
}

func (t *Transfer) run(paths []string, upload bool) error {
	if len(paths) == 0 {
		return nil
	}
	if err := t.client.ValidateHostKeyPin(context.Background()); err != nil {
		return err
	}
	args, payload := t.BuildCommand(paths, upload)
	_, err := t.runObserved(t.context(), payload, upload, len(paths), args)
	return err
}

func (t *Transfer) Upload(paths []string) error { return t.run(paths, true) }

// Download replaces local files with the NAS version. Every local file it
// overwrites is first kept in the local history (rsync --backup into the
// trash, same layout as the Python client): when a conflict is resolved in
// favour of the NAS, the local edit stays recoverable instead of being lost.
func (t *Transfer) Download(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	if err := t.client.ValidateHostKeyPin(context.Background()); err != nil {
		return err
	}
	args, payload := t.BuildCommand(paths, false)
	backup, err := localBackupArgs()
	if err != nil {
		return err
	}
	args = append(args[:len(args)-2:len(args)-2], append(backup, args[len(args)-2:]...)...)
	_, err = t.runObserved(t.context(), payload, false, len(paths), args)
	return err
}

func localBackupArgs() ([]string, error) {
	dir, err := history.TrashDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	stamp := now.Format("2006-01-02") + "--" + strings.Replace(now.Format("15-04-05.000000"), ".", "-", 1) + "Z"
	return []string{"--backup", "--backup-dir=" + dir, "--suffix=-" + stamp}, nil
}

// UploadStaged copies files into a private NAS tree and publishes them in one
// server transaction. The canonical path is never written by rsync directly.
func (t *Transfer) UploadStaged(paths []string, device string, files []remote.StagedFile) error {
	if len(paths) == 0 {
		return nil
	}
	if err := t.client.ValidateHostKeyPin(context.Background()); err != nil {
		return err
	}
	txID := "stage-" + time.Now().UTC().Format("20060102-150405-000000")
	stagingDir, err := t.client.CreateRemoteStaging(txID)
	if err != nil {
		return err
	}
	defer t.client.CleanupRemoteStaging(stagingDir)
	args, payload := t.BuildCommand(paths, true)
	args[len(args)-1] = t.remoteSpec(stagingDir)
	stderr, err := t.runObserved(t.context(), payload, true, len(paths), args)
	if err != nil {
		return fmt.Errorf("rsync staging: %w: %s", err, strings.TrimSpace(string(stderr)))
	}
	ok, err := t.client.StagingPublish(stagingDir, txID, device, files)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("publish staging non riuscito")
	}
	return nil
}

// DownloadHistoryVersion copies a NAS history version (.sync-trash/<trashRel>)
// onto the local file relative, through a temporary sibling and an atomic
// rename. The caller saves the current local file first.
func (t *Transfer) DownloadHistoryVersion(trashRel, relative string) error {
	if strings.Contains(trashRel, "..") || strings.HasPrefix(trashRel, "/") || trashRel == "" {
		return fmt.Errorf("percorso storico NAS non valido")
	}
	if err := t.client.ValidateHostKeyPin(context.Background()); err != nil {
		return err
	}
	local, err := paths.SafeDestination(t.cfg.LocalRoot(), relative)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return err
	}
	temporary := filepath.Join(filepath.Dir(local), "."+filepath.Base(local)+".nasbox-restore")
	remotePath := strings.TrimSuffix(t.cfg.RemotePrefix(), "/") + "/.sync-trash/" + trashRel
	args := []string{"-a", "--protect-args", "-e", t.sshArgs(), t.remoteSpec(remotePath), temporary}
	args = t.withRemoteRsync(args)
	if _, err := runRsync(t.context(), nil, args...); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return os.Rename(temporary, local)
}
