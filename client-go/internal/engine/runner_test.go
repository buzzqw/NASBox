package engine

import (
	"context"
	"nasbox-go/internal/config"
	"nasbox-go/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasbox-go/internal/i18n"
)

func TestRunnerMergesManifestDelta(t *testing.T) {
	cfg, store, _ := setupTest(t)
	full := "NASBOX_MANIFEST_V1\na.txt\t" + strings.Repeat("a", 64) + "\t1\t1000\t\t\t\n"
	delta := "NASBOX_MANIFEST_DELTA_V1\nBASE_REVISION=1\nCURRENT_REVISION=2\nCHANGED=1\n" +
		"b.txt\t" + strings.Repeat("b", 64) + "\t1\t2000\t\t2000\t\nREMOVED=\n"
	nas := &fakeNAS{config: nasConfig(), manifest: full, delta: delta, revision: 1}
	runner := NewRunner(cfg, store, nas, &fakeTransfer{})

	first, err := runner.loadManifest(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := first["a.txt"]; !ok {
		t.Fatal("full manifest missing a.txt")
	}
	second, err := runner.loadManifest(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := second["a.txt"]; !ok {
		t.Fatal("delta merge lost a.txt")
	}
	if _, ok := second["b.txt"]; !ok {
		t.Fatal("delta merge missed b.txt")
	}
	if runner.manifestRevision != 2 {
		t.Fatalf("revision = %d, want 2", runner.manifestRevision)
	}
	if got := strings.Join(nas.callOrder, ","); got != "journal,manifest:,manifest:1" {
		t.Fatalf("ordine chiamate non sicuro: %s", got)
	}
}

func TestRunnerFallbackFullDoesNotRefetch(t *testing.T) {
	cfg, store, _ := setupTest(t)
	full := "NASBOX_MANIFEST_V1\na.txt\t" + strings.Repeat("a", 64) + "\t1\t1000\t\t\t\n"
	delta := "NASBOX_MANIFEST_DELTA_V1\nBASE_REVISION=1\nCURRENT_REVISION=2\nFALLBACK_FULL=1\nCHANGED=1\n" +
		"b.txt\t" + strings.Repeat("b", 64) + "\t1\t2000\t\t2000\t\nREMOVED=\n"
	nas := &fakeNAS{config: nasConfig(), manifest: full, delta: delta, revision: 1}
	runner := NewRunner(cfg, store, nas, &fakeTransfer{})
	if _, err := runner.loadManifest(true); err != nil {
		t.Fatal(err)
	}
	manifest, err := runner.loadManifest(false)
	if err != nil {
		t.Fatal(err)
	}
	if nas.manifestCalls != 2 || nas.journalCalls != 1 {
		t.Fatalf("fallback ha rifatto l'export: manifest=%d journal=%d", nas.manifestCalls, nas.journalCalls)
	}
	if _, ok := manifest["a.txt"]; ok {
		t.Fatal("il fallback non ha sostituito il baseline")
	}
	if _, ok := manifest["b.txt"]; !ok || runner.manifestRevision != 2 {
		t.Fatalf("fallback non applicato: manifest=%+v revision=%d", manifest, runner.manifestRevision)
	}
}

func TestRunnerReloadsWhenDeltaBaseDoesNotMatch(t *testing.T) {
	cfg, store, _ := setupTest(t)
	full := "NASBOX_MANIFEST_V1\na.txt\t" + strings.Repeat("a", 64) + "\t1\t1000\t\t\t\n"
	delta := "NASBOX_MANIFEST_DELTA_V1\nBASE_REVISION=0\nCURRENT_REVISION=2\nCHANGED=0\nREMOVED=\n"
	nas := &fakeNAS{config: nasConfig(), manifest: full, delta: delta, revision: 1}
	runner := NewRunner(cfg, store, nas, &fakeTransfer{})
	if _, err := runner.loadManifest(true); err != nil {
		t.Fatal(err)
	}
	manifest, err := runner.loadManifest(false)
	if err != nil {
		t.Fatal(err)
	}
	if nas.manifestCalls != 3 || nas.journalCalls != 2 {
		t.Fatalf("base divergente non ha forzato il reload: manifest=%d journal=%d", nas.manifestCalls, nas.journalCalls)
	}
	if _, ok := manifest["a.txt"]; !ok || runner.manifestRevision != 1 {
		t.Fatalf("reload non sicuro: manifest=%+v revision=%d", manifest, runner.manifestRevision)
	}
}

func TestRunnerRequeuesWorkAfterFailedPass(t *testing.T) {
	cfg, store, _ := setupTest(t)
	runner := NewRunner(cfg, store, &fakeNAS{}, &fakeTransfer{})
	runner.markDirty("a.txt")
	runner.markRemoteDirty()
	paths, remoteOnly := runner.takeDirty()
	if len(paths) != 1 || !remoteOnly {
		t.Fatalf("precondition: paths=%v remote=%v", paths, remoteOnly)
	}
	runner.requeueWork(paths, remoteOnly)
	paths, remoteOnly = runner.takeDirty()
	if len(paths) != 1 || paths[0] != "a.txt" || !remoteOnly {
		t.Fatalf("lavoro non rimesso in coda: paths=%v remote=%v", paths, remoteOnly)
	}
}

func TestRunnerFiltersVirtualMaterializationEvents(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("virtual_files", true, false)
	repo := cfg.LocalRepositoryID()
	when := time.Unix(1700000000, 0)
	content := []byte("data")
	entry := state.EntryState{
		Digest: digest("data"), Size: int64(len(content)), MTimeNS: when.UnixNano(), Causal: "dev-a:1",
	}
	if err := store.RecordEntry(repo, "virt.txt", entry); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkVirtualMaterialized(repo, "virt.txt", when); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(root, "virt.txt")
	if err := os.WriteFile(full, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(full, when, when); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "local.txt"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := NewRunner(cfg, store, &fakeNAS{}, &fakeTransfer{})
	got := runner.filterVirtualMaterializationEvents([]string{"virt.txt", "local.txt", "dir", "missing.txt"})
	want := []string{"local.txt", "dir", "missing.txt"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("filtered batch = %v, want %v", got, want)
	}
	// A real edit changes metadata: its event must pass through.
	if err := os.WriteFile(full, []byte("edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := when.Add(time.Minute)
	if err := os.Chtimes(full, later, later); err != nil {
		t.Fatal(err)
	}
	got = runner.filterVirtualMaterializationEvents([]string{"virt.txt"})
	if len(got) != 1 || got[0] != "virt.txt" {
		t.Fatalf("edited materialized file must not be filtered: %v", got)
	}
}

func TestRunnerUsesExistingTranslationKeys(t *testing.T) {
	// The runner emits localized messages using the shared table; no new key
	// may be required for the statuses it produces.
	for _, key := range []string{
		"log.action.cancelled", "metrics.sync_busy_title", "assurance.activity",
		"overview.reason_conflicts", "history.prune_local_body", "audit.running",
		"audit.error", "audit.ok", "audit.differences",
	} {
		if value := i18n.T(key, nil); value == key || value == "" {
			t.Fatalf("missing translation for %q", key)
		}
	}
}

func TestRunnerSchedulesAuditAfterSuccessfulSync(t *testing.T) {
	cfg, store, root := setupTest(t)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := "NASBOX_MANIFEST_V1\na.txt\t" + strings.Repeat("a", 64) + "\t5\t1000\t\t\t\n"
	nas := &fakeNAS{config: nasConfig(), manifest: manifest}

	cfg.Set("mirror_interval_seconds", 3600, false)
	cfg.Set("integrity_audit_enabled", true, false)
	cfg.Set("integrity_check_interval_seconds", 1, false)
	cfg.Set("integrity_startup_delay_seconds", 0, false)
	cfg.Set("integrity_audit_startup_delay_seconds", 0, false)
	cfg.Set("last_integrity_check_ts", float64(time.Now().Add(-2*time.Hour).Unix()), false)

	runner := NewRunner(cfg, store, nas, &fakeTransfer{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.Run(ctx) }()
	runner.SyncNow()

	reportPath := filepath.Join(os.Getenv("XDG_STATE_HOME"), "sync-daemon", "integrity-audit.json")
	deadline := time.After(8 * time.Second)
	for {
		content, err := os.ReadFile(reportPath)
		if err == nil {
			if !strings.Contains(string(content), `"reports"`) ||
				!strings.Contains(string(content), `"path": "a.txt"`) ||
				!strings.Contains(string(content), `"detail"`) {
				t.Fatalf("unexpected audit report: %s", content)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("audit was not scheduled after sync: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func TestNotifyEventCarriesPassCounts(t *testing.T) {
	r := &Runner{events: make(chan Event, 1)}
	counts := SyncCounts{Uploads: 2, Downloads: 3, Deletes: 1, Conflicts: 4}
	r.emitCounts("notify", "summary", counts)
	event := <-r.Events()
	if event.Kind != "notify" || event.Message != "summary" || event.Counts != counts {
		t.Fatalf("notify event lost its counts: %+v", event)
	}
}

func TestRunnerSkipsAuditWhenDisabled(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("mirror_interval_seconds", 3600, false)
	cfg.Set("integrity_audit_enabled", false, false)
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n"}
	runner := NewRunner(cfg, store, nas, &fakeTransfer{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.Run(ctx) }()
	runner.SyncNow()

	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case event := <-runner.Events():
			if event.Kind == "sync" {
				// Give a possible background audit time to write its report.
				time.Sleep(200 * time.Millisecond)
				reportPath := filepath.Join(os.Getenv("XDG_STATE_HOME"), "sync-daemon", "integrity-audit.json")
				if _, err := os.Stat(reportPath); err == nil {
					t.Fatal("audit ran while disabled")
				}
				return
			}
		case <-deadline:
			t.Fatal("runner did not sync")
		}
	}
}

func TestRunnerSyncsImmediatelyAtStartup(t *testing.T) {
	cfg, store, _ := setupTest(t)
	cfg.Set("poll_interval", 3600, false)
	cfg.Set("mirror_interval_seconds", 3600, false)
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n"}
	runner := NewRunner(cfg, store, nas, &fakeTransfer{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.Run(ctx) }()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case event := <-runner.Events():
			if event.Kind == "sync" {
				return
			}
		case <-deadline:
			t.Fatal("runner did not sync at startup")
		}
	}
}

func TestRunnerSyncsAfterFilesystemEvent(t *testing.T) {
	cfg, store, root := setupTest(t)
	cfg.Set("debounce_seconds", float64(1), false)
	if err := os.MkdirAll(filepath.Join(root, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	nas := &fakeNAS{config: nasConfig(), manifest: "NASBOX_MANIFEST_V1\n"}
	runner := NewRunner(cfg, store, nas, &fakeTransfer{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.Run(ctx) }()
	time.Sleep(300 * time.Millisecond) // let the watcher install its inotify watch
	if err := os.WriteFile(filepath.Join(root, "folder", "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(8 * time.Second)
	for {
		select {
		case event := <-runner.Events():
			t.Logf("event: %s %s", event.Kind, event.Message)
			if event.Kind == "sync" {
				return
			}
		case <-deadline:
			t.Fatal("runner did not sync after a filesystem event")
		}
	}
}

func TestPowerSavingIdleOnlyAfterQuietPeriod(t *testing.T) {
	cfg := config.New("")
	r := &Runner{cfg: cfg, activity: make(chan struct{}, 1), lastActivity: time.Now().Add(-time.Hour)}
	if quiet, _ := r.powerSavingIdle(); quiet {
		t.Fatal("power saving must be off by default")
	}
	cfg.Set("power_saving", "auto", false)
	cfg.Set("power_saving_poll_minutes", 7, false)
	quiet, poll := r.powerSavingIdle()
	if !quiet || poll != 7*time.Minute {
		t.Fatalf("quiet=%v poll=%v", quiet, poll)
	}
	r.touchActivity()
	if quiet, _ := r.powerSavingIdle(); quiet {
		t.Fatal("local activity must end the quiet period")
	}
	select {
	case <-r.activity:
	default:
		t.Fatal("activity must wake a sleeping change feed")
	}
}
