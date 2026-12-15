package ui

import (
	"fmt"
	"fyne.io/fyne/v2/canvas"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"nasbox-go/internal/config"
	"nasbox-go/internal/conflicts"
	"nasbox-go/internal/diagnostics"
	"nasbox-go/internal/engine"
	"nasbox-go/internal/history"
	"nasbox-go/internal/i18n"
	"nasbox-go/internal/remote"
	"nasbox-go/internal/state"
	"nasbox-go/internal/transfer"
)

// TestCaptureSoftware renders every section with Fyne's software renderer, so
// the UI can be reviewed on machines without a display or Xvfb:
//
//	NASBOX_UI_CAPTURE=/tmp/shots go test ./internal/ui -run TestCaptureSoftware
func TestCaptureSoftware(t *testing.T) {
	dir := os.Getenv("NASBOX_UI_CAPTURE")
	if dir == "" {
		// Always render in CI: these are the only tests that actually draw the
		// screens, and a truncated label or an oversized MinSize used to be
		// invisible until someone ran them by hand.
		dir = t.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	i18n.SetLanguage("it")
	// The selective tree starts a background NAS listing; in this packaged
	// capture process it would race with the test app being destroyed.
	previousLoads := disableBackgroundLoads
	disableBackgroundLoads = true
	t.Cleanup(func() { disableBackgroundLoads = previousLoads })
	// The waiting-file and held-deletion trackers are process globals: this
	// test fills them for the screenshots and must not leak them into the
	// behavioural tests that run after it.
	t.Cleanup(func() {
		for _, issue := range engine.Issues.Snapshot() {
			engine.Issues.Clear(issue.Path)
		}
		engine.PendingDeletes.Set(nil)
	})
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	for _, dir := range []string{"Documenti", "Documenti/Progetti", "Foto", "Musica"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{
		"Documenti/Progetti/preventivo.txt",
		"Documenti/Progetti/preventivo.txt (conflitto da PC-Salotto 2026-11-24--10-30-00-000000Z)",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte("contenuto di esempio\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cfg := config.New("")
	cfg.Set("local_root", root, false)
	cfg.Set("go_theme", "light", false)
	cfg.Set("language", "it", false)
	store, err := state.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	client := remote.New(cfg)
	a := test.NewTempApp(t)
	window := test.NewWindow(nil)
	window.Resize(fyne.NewSize(1180, 800))
	c := &clientApp{
		cfg: cfg, store: store, client: client,
		transfers: transfer.New(cfg, client),
		runner:    engine.NewRunner(cfg, store, client, transfer.New(cfg, client)),
		fyneApp:   a, window: window,
		uiTheme: newNAStheme(theme.VariantLight),
		level:   statusOK,
	}
	c.setHint = c.setHintText
	a.Settings().SetTheme(c.uiTheme)
	c.bannerGo = func() {}
	c.logLines = []string{
		"19:42:01  Sincronizzazione completata: 0 caricamenti, 0 download",
		"19:41:58  Controllo manifest NAS completato",
		"19:41:55  Connessione SSH stabilita",
	}
	c.activityEvents = []activityEvent{
		{Text: "Sincronizzato: ↓ 2 download", Icon: theme.ViewRefreshIcon(), Kind: activitySyncKind, At: time.Now().Add(-18 * time.Hour)},
		{Text: "Audit completo: 4 file, 0 differenze", Icon: theme.InfoIcon(), Kind: activityActionKind, At: time.Now().Add(-18 * time.Hour)},
	}
	c.browsePath = "Documenti/Progetti"
	c.browseEntries = []remote.BrowseEntry{
		{Name: "Archivio", Kind: "DIR", Size: 0},
		{Name: "preventivo.txt", Kind: "FILE", Size: 2048},
		{Name: "note.txt", Kind: "FILE", Size: 512},
	}
	c.confGroups = []conflicts.Group{{
		Original:   "Documenti/Progetti/preventivo.txt",
		Candidates: []string{"Documenti/Progetti/preventivo.txt (conflitto da PC-Salotto 2026-11-24--10-30-00-000000Z)"},
	}}
	c.versions = []history.Version{{
		TrashPath: "/tmp/trash/Documenti/Progetti/preventivo.txt-2026-11-23--18-05-00-000000Z",
		Original:  "Documenti/Progetti/preventivo.txt",
		Timestamp: "2026-11-23--18-05-00-000000Z", Size: 1536,
	}}
	c.versionDeleted = map[string]bool{"Documenti/Progetti/preventivo.txt": true}
	c.selectiveDirs = []string{"Documenti", "Documenti/Progetti", "Foto", "Musica"}
	window.SetContent(c.buildRoot())
	c.showSection(sectionStatus)
	c.applyStatusUI(statusOK, "Tutto sincronizzato. Nessuna modifica in sospeso.")
	c.updateDevicesUI([]string{
		"pc-122|1792910400|42|ACTIVE",
		"pc-134|1792906800|17|",
	})
	c.updateMetricsUI(map[string]string{
		"VERSION": "3.23.0", "DISK_USAGE_PERCENT": "63", "DISK_AVAILABLE_BYTES": "214748364800",
		"LOAD_1": "0.24", "LOAD_5": "0.31", "LOAD_15": "0.28", "MEM_AVAILABLE_BYTES": "3221225472",
		"NASBOX_LOCK_HELD": "false", "NASBOX_LOCK_PHASE": "idle", "NASBOX_QUEUE_COUNT": "0",
	})

	var walk func(o fyne.CanvasObject, depth int, trail string)
	walk = func(o fyne.CanvasObject, depth int, trail string) {
		if o == nil || !o.Visible() {
			return
		}
		trail = trail + fmt.Sprintf("/%T", o)
		// A visible object with a negative size means a container did not
		// re-layout a child (e.g. a card shown with Show()): it renders
		// squashed in the real app and crashes the software painter.
		if r, ok := o.(*canvas.Rectangle); ok && (r.Size().Width < 0 || r.Size().Height < 0) {
			t.Errorf("negative size %v: %s", r.Size(), trail)
		}
		switch v := o.(type) {
		case *fyne.Container:
			for _, child := range v.Objects {
				walk(child, depth+1, trail)
			}
		case fyne.Widget:
			for _, child := range test.WidgetRenderer(v).Objects() {
				walk(child, depth+1, trail)
			}
		}
	}
	save := func(name string) {
		t.Helper()
		walk(window.Content(), 0, "")
		img := window.Canvas().Capture()
		file, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, img); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	c.recent = []recentItem{
		{Path: "Documenti/Progetti/preventivo.txt", Kind: "up", At: now.Add(-1 * time.Minute)},
		{Path: "Foto/2026/mare/IMG_2041.jpg", Kind: "down", At: now.Add(-12 * time.Minute)},
		{Path: "Musica/playlist.m3u", Kind: "up", At: now.Add(-50 * time.Minute)},
		{Path: "Documenti/vecchia-bozza.odt", Kind: "del", At: now.Add(-3 * time.Hour)},
		{Path: "Documenti/Progetti/preventivo.txt", Kind: "conflict", At: now.Add(-26 * time.Hour)},
	}
	c.renderRecent()
	c.refreshTransfersPane()
	c.lastSyncAt = now.Add(-2 * time.Minute)
	c.updateLastSync()
	c.updateMetricsUI(map[string]string{
		"VERSION": "3.27.1", "COLLECTED_AT_EPOCH": "1792910400", "UPTIME_SECONDS": "354300",
		"CPU_TOTAL_TICKS": "1000000", "CPU_IDLE_TICKS": "850000", "CPU_IOWAIT_TICKS": "20000",
		"MEM_TOTAL_BYTES": "1035993088", "MEM_AVAILABLE_BYTES": "330000000",
		"SWAP_TOTAL_BYTES": "2147483648", "SWAP_FREE_BYTES": "1700000000",
		"DISK_USED_BYTES": "12788000000000", "DISK_TOTAL_BYTES": "17430000000000",
		"DISK_AVAILABLE_BYTES": "4020000000000", "DISK_USAGE_PERCENT": "77",
		"DISK_READ_BYTES": "5000000000", "DISK_WRITE_BYTES": "900000000",
		"NET_RX_BYTES": "90000000000", "NET_TX_BYTES": "70000000000",
		"NET_RX_PACKETS": "5000000", "NET_TX_PACKETS": "4000000", "NET_INTERFACE_COUNT": "2",
		"LOAD_1": "0.52", "LOAD_5": "0.50", "LOAD_15": "0.47",
		"NASBOX_LOCK_HELD": "false", "NASBOX_LOCK_PHASE": "idle", "NASBOX_QUEUE_COUNT": "0",
	})
	c.updateDevicesUI([]string{"pc-122|1792910400|42|ACTIVE", "pc-134|1792906800|17|"})
	save("01-status")
	c.setAdvanced(true, false)
	c.showSection(sectionStatus)
	save("01z-advanced-home")
	c.setAdvanced(false, false)
	c.showSection(sectionStatus)
	c.applyStatusUI(statusProgress, "Sincronizzazione in corso")
	c.renderProgress(transfer.Progress{Upload: true, File: "Foto/2026/mare/VID_2044.mp4",
		Percent: 47, Bytes: 734003200, Rate: "21.8MB/s", ETA: "0:42", Done: 2, Total: 12})
	save("01b-status-transfer")
	// Bulk download: thousands of files in one folder fold into one row and
	// the progress block shows files done / bytes with one consistent source.
	bulk := make([]recentItem, 0, 1400)
	for index := 0; index < 1240; index++ {
		bulk = append(bulk, recentItem{Path: fmt.Sprintf("SADE/SADE/images/img%04d.png", 1240-index), Kind: "down", At: now})
	}
	c.recent = append(bulk, c.recent...)
	c.renderRecent()
	c.refreshTransfersPane()
	c.renderProgress(transfer.Progress{File: "SADE/SADE/images/eltab.png", Percent: 53, Bytes: 38000000000,
		TotalBytes: 71000000000, Rate: "16.5 MB/s", ETA: "16:14", Done: 10301, Total: 19445})
	save("01c-status-bulk")
	engine.Issues.BeginPass()
	engine.Issues.Report("Documenti/Contratti/bozza.docx", engine.PhaseRead, "file instabile durante la lettura")
	engine.Issues.Report("Foto/2026/VID_2044.mp4", engine.PhaseUpload, "rsync: send_files failed to open: Permission denied (13)")
	engine.Issues.Report("Archivio/vecchio.zip", engine.PhaseUpload, "boh")
	held := []string{}
	for index := 0; index < 2034; index++ {
		held = append(held, fmt.Sprintf("SADE/SADE/images/img%04d.png", index))
	}
	for index := 0; index < 150; index++ {
		held = append(held, fmt.Sprintf("hw2304847/sistema/f%03d", index))
	}
	engine.PendingDeletes.Set(held)
	c.progress = transfer.Progress{Finished: true}
	c.setTransferCardVisible(false)
	c.applyStatusUI(statusBlocked, "Ho trattenuto 2.184 cancellazioni: serve una tua scelta. Tutto il resto continua a sincronizzarsi.")
	c.refreshHeld()
	c.showSection(sectionStatus)
	save("01d-status-held")
	c.navigate(sectionActivity, activityTimeline)
	save("02f-waiting")
	c.searchIdx.entries = map[string]state.EntryState{
		"Documenti/Progetti/preventivo.txt":             {Digest: "a", Size: 2048, MTimeNS: now.Add(-time.Hour).UnixNano()},
		"Documenti/Progetti/preventivo-2025.pdf":        {Digest: "b", Size: 184320, MTimeNS: now.Add(-48 * time.Hour).UnixNano()},
		"Archivio/2024/Preventivi/Preventivo Rossi.odt": {Digest: "c", Size: 31200, MTimeNS: now.Add(-900 * time.Hour).UnixNano()},
		"Foto/2026/mare/IMG_2041.jpg":                   {Digest: "d", Size: 4200000, MTimeNS: now.Add(-12 * time.Minute).UnixNano()},
	}
	c.searchIdx.at = time.Now()
	c.navigate(sectionFiles, filesTabBrowse)
	c.searchEntry.SetText("preventivo")
	c.setFileSearchMode(true)
	c.runSearch()
	save("03b-search")
	c.showPalette()
	c.paletteEntry.SetText("preventivo")
	c.refreshPalette()
	save("03c-palette")
	c.hidePalette()
	c.searchEntry.SetText("")
	c.setFileSearchMode(false)
	c.runSearch()
	c.navigate(sectionActivity, activityTimeline)
	save("02c-transfers-live")
	logEntries := []diagnostics.Entry{
		{Timestamp: now, Level: "ERROR", Action: "ERROR", Path: "-", Detail: "ssh: exit status 1: "},
		{Timestamp: now, Level: "INFO", Action: "SYNC", Path: "-", Detail: "Ultime 24h: ↑ 0 caricamenti · ↓ 0 download · ✕ 0 eliminazioni, 0 conflitti"},
		{Timestamp: now, Level: "INFO", Action: "PERF", Path: "-", Detail: "manifest: 0.17s (completo=false)"},
		{Timestamp: now, Level: "WARN", Action: "SAFETY_BLOCK", Path: "-", Detail: "Operazione bloccata: 8743 cancellazioni nell'ultima ora, limite 1000"},
	}
	for index := 0; index < 300; index++ {
		logEntries = append(logEntries, diagnostics.Entry{Timestamp: now.Add(-time.Duration(index) * time.Second),
			Level: "INFO", Action: "DOWNLOAD", Path: fmt.Sprintf("SADE/SADE/images/img%04d.png", index)})
	}
	logEntries = append(logEntries,
		diagnostics.Entry{Timestamp: now.Add(-26 * time.Hour), Level: "INFO", Action: "UPLOAD", Path: "Documenti/Progetti/preventivo.txt"},
		diagnostics.Entry{Timestamp: now.Add(-27 * time.Hour), Level: "INFO", Action: "MIRROR", Path: "/home/andres/RPG", Detail: "replica aggiornata in NASBox/RPG"})
	c.logEntries = logEntries
	c.refreshLogView()
	c.navigate(sectionActivity, activityLog)
	save("02d-log")
	c.showTip(tr("ui.tip.audit", nil), fyne.NewPos(700, 300))
	save("02e-tooltip")
	c.hideTip()
	c.navigate(sectionStatus, 0)
	c.applyStatusUI(statusOK, "Tutto sincronizzato. Nessuna modifica in sospeso.")
	c.progress = transfer.Progress{Finished: true}
	c.setTransferCardVisible(false)
	// Seed the last audit so the Differences tab shows real rows in the capture.
	auditDir := filepath.Join(os.Getenv("XDG_STATE_HOME"), "sync-daemon")
	_ = os.MkdirAll(auditDir, 0o700)
	_ = os.WriteFile(filepath.Join(auditDir, "integrity-audit.json"), []byte(fmt.Sprintf(
		`{"reports":[{"status":"differences","finished_at":%d,"files_checked":4210,`+
			`"differences":[{"path":"Documenti/Contratti/bozza.docx","detail":"content_mismatch"},`+
			`{"path":"Foto/2026/mare/IMG_2044.jpg","detail":"missing_local"}]}]}`, now.Unix())), 0o600)
	c.refreshDifferences()
	shots := []struct {
		name    string
		section sectionID
		tab     int
	}{
		{"02-activity", sectionActivity, 0}, {"02b-transfers", sectionActivity, 1}, {"03-files", sectionFiles, 0},
		{"04-conflicts", sectionFiles, 1}, {"05-history", sectionFiles, 2}, {"05b-differences", sectionFiles, 3},
		{"06-nas", sectionNAS, 0}, {"07-devices", sectionNAS, 1}, {"07b-storage", sectionNAS, 2},
		{"08c-security", sectionSettings, 1}, {"08d-integrity", sectionSettings, 2},
		{"08-settings", sectionSettings, 0}, {"08b-folders", sectionSettings, 3}, {"09-advanced", sectionSettings, 4},
	}
	for _, shot := range shots {
		c.navigate(shot.section, shot.tab)
		save(shot.name)
	}
	for index := 0; index < 90; index++ {
		wave := float64(index % 30)
		c.cpuChart.add(12 + wave*1.8 + float64(index%7)*3)
		c.loadChart.add(0.3 + wave/25)
		c.netChart.add(float64((index*37)%23) / 3)
	}
	c.navigate(sectionNAS, nasTabMonitor)
	save("06b-nas-charts")
	c.navigate(sectionSettings, settingsTabAbout)
	save("09b-info-health")
	c.setTheme("dark")
	c.showSection(sectionStatus)
	save("10-status-dark")
	_ = a
}

// TestReportMinSize prints the minimum window size per section (run with -v):
// it is how the "window too wide" regression is found.
func TestReportMinSize(t *testing.T) {
	if os.Getenv("NASBOX_UI_MINSIZE") == "" {
		t.Skip("set NASBOX_UI_MINSIZE=1")
	}
	i18n.SetLanguage("it")
	// The selective tree starts a background NAS listing; in this packaged
	// capture process it would race with the test app being destroyed.
	previousLoads := disableBackgroundLoads
	disableBackgroundLoads = true
	t.Cleanup(func() { disableBackgroundLoads = previousLoads })
	// The waiting-file and held-deletion trackers are process globals: this
	// test fills them for the screenshots and must not leak them into the
	// behavioural tests that run after it.
	t.Cleanup(func() {
		for _, issue := range engine.Issues.Snapshot() {
			engine.Issues.Clear(issue.Path)
		}
		engine.PendingDeletes.Set(nil)
	})
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := config.New("")
	cfg.Set("local_root", t.TempDir(), false)
	store, _ := state.Open(cfg)
	t.Cleanup(func() { _ = store.Close() })
	client := remote.New(cfg)
	a := test.NewTempApp(t)
	window := test.NewWindow(nil)
	window.Resize(fyne.NewSize(1180, 800))
	c := &clientApp{
		cfg: cfg, store: store, client: client, transfers: transfer.New(cfg, client),
		runner:  engine.NewRunner(cfg, store, client, transfer.New(cfg, client)),
		fyneApp: a, window: window, uiTheme: newNAStheme(theme.VariantLight), level: statusOK,
	}
	c.setHint = c.setHintText
	a.Settings().SetTheme(c.uiTheme)
	c.bannerGo = func() {}
	window.SetContent(c.buildRoot())
	t.Logf("root min: %v", window.Content().MinSize())
	for name, view := range map[string]sectionID{"status": sectionStatus, "activity": sectionActivity, "files": sectionFiles, "nas": sectionNAS, "settings": sectionSettings} {
		t.Logf("%-9s min: %v", name, c.views[view].MinSize())
	}
	for name, tabs := range map[string]*container.AppTabs{"settings": c.settingsTabs, "files": c.fileTabs, "nas": c.nasTabs} {
		if tabs == nil {
			continue
		}
		for _, item := range tabs.Items {
			t.Logf("  tab %s/%s min: %v", name, item.Text, item.Content.MinSize())
		}
	}
	t.Logf("  appearance %v desktop %v connection %v sync %v", c.settingsAppearance().MinSize(), c.settingsDesktop().MinSize(), c.settingsConnection().MinSize(), c.settingsSync().MinSize())
	sb := c.buildSidebar()
	t.Logf("sidebar min: %v header: %v", sb.MinSize(), c.buildHeader().MinSize())
}

func TestReportAdvancedRows(t *testing.T) {
	if os.Getenv("NASBOX_UI_MINSIZE") == "" {
		t.Skip()
	}
	i18n.SetLanguage("it")
	// The selective tree starts a background NAS listing; in this packaged
	// capture process it would race with the test app being destroyed.
	previousLoads := disableBackgroundLoads
	disableBackgroundLoads = true
	t.Cleanup(func() { disableBackgroundLoads = previousLoads })
	// The waiting-file and held-deletion trackers are process globals: this
	// test fills them for the screenshots and must not leak them into the
	// behavioural tests that run after it.
	t.Cleanup(func() {
		for _, issue := range engine.Issues.Snapshot() {
			engine.Issues.Clear(issue.Path)
		}
		engine.PendingDeletes.Set(nil)
	})
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := config.New("")
	store, _ := state.Open(cfg)
	t.Cleanup(func() { _ = store.Close() })
	client := remote.New(cfg)
	a := test.NewTempApp(t)
	c := &clientApp{cfg: cfg, store: store, client: client, transfers: transfer.New(cfg, client),
		runner: engine.NewRunner(cfg, store, client, transfer.New(cfg, client)), fyneApp: a,
		uiTheme: newNAStheme(theme.VariantLight), views: map[sectionID]fyne.CanvasObject{}}
	c.setHint = c.setHintText
	a.Settings().SetTheme(c.uiTheme)
	group := c.settingsAdvanced().(*fyne.Container)
	card := group.Objects[1]
	rows := test.WidgetRenderer(card.(fyne.Widget)).Objects()
	var walk func(o fyne.CanvasObject, d int)
	walk = func(o fyne.CanvasObject, d int) {
		if ct, ok := o.(*fyne.Container); ok {
			if d == 0 {
				for _, ch := range ct.Objects {
					t.Logf("row %T min %v", ch, ch.MinSize())
				}
			}
			for _, ch := range ct.Objects {
				walk(ch, d+1)
			}
		}
	}
	for _, r := range rows {
		walk(r, 0)
		if w, ok := r.(fyne.Widget); ok {
			for _, ro := range test.WidgetRenderer(w).Objects() {
				walk(ro, 0)
			}
		}
	}
}

// TestRealStateMinSize measures the window minimum with the real event
// history of this machine (set NASBOX_REAL_STATE=<dir with events.jsonl>).
func TestRealStateMinSize(t *testing.T) {
	dir := os.Getenv("NASBOX_REAL_STATE")
	if dir == "" {
		t.Skip()
	}
	i18n.SetLanguage("it")
	// The selective tree starts a background NAS listing; in this packaged
	// capture process it would race with the test app being destroyed.
	previousLoads := disableBackgroundLoads
	disableBackgroundLoads = true
	t.Cleanup(func() { disableBackgroundLoads = previousLoads })
	// The waiting-file and held-deletion trackers are process globals: this
	// test fills them for the screenshots and must not leak them into the
	// behavioural tests that run after it.
	t.Cleanup(func() {
		for _, issue := range engine.Issues.Snapshot() {
			engine.Issues.Clear(issue.Path)
		}
		engine.PendingDeletes.Set(nil)
	})
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	logger, err := diagnostics.OpenDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.New("")
	cfg.Set("local_root", t.TempDir(), false)
	store, _ := state.Open(cfg)
	t.Cleanup(func() { _ = store.Close() })
	client := remote.New(cfg)
	a := test.NewTempApp(t)
	window := test.NewWindow(nil)
	window.Resize(fyne.NewSize(1180, 800))
	c := &clientApp{
		cfg: cfg, store: store, client: client, transfers: transfer.New(cfg, client), logger: logger,
		runner:  engine.NewRunner(cfg, store, client, transfer.New(cfg, client)),
		fyneApp: a, window: window, uiTheme: newNAStheme(theme.VariantLight), level: statusOK,
	}
	c.setHint = c.setHintText
	a.Settings().SetTheme(c.uiTheme)
	c.bannerGo = func() {}
	window.SetContent(c.buildRoot())
	c.seedRecent()
	c.reloadLog()
	c.applyStatusUI(statusAttention, "ssh: exit status 1: il NAS ha rifiutato lo spostamento SADE/SADE/images/spidvodo.png → LoreKeep/lorekeep/ui/monster/spidvodo.png: esiste gia un percorso con questo nome")
	for name, view := range map[string]sectionID{"status": sectionStatus, "activity": sectionActivity} {
		t.Logf("%-9s min: %v", name, c.views[view].MinSize())
	}
	c.refreshActivity()
	t.Logf("  activity rows=%d min: %v", len(c.activityRows), c.views[sectionActivity].MinSize())
	t.Logf("recent=%d logEntries=%d", len(c.recent), len(c.logEntries))
}

func TestCaptureSetupWizard(t *testing.T) {
	dir := os.Getenv("NASBOX_UI_CAPTURE")
	if dir == "" {
		t.Skip()
	}
	i18n.SetLanguage("it")
	// The selective tree starts a background NAS listing; in this packaged
	// capture process it would race with the test app being destroyed.
	previousLoads := disableBackgroundLoads
	disableBackgroundLoads = true
	t.Cleanup(func() { disableBackgroundLoads = previousLoads })
	// The waiting-file and held-deletion trackers are process globals: this
	// test fills them for the screenshots and must not leak them into the
	// behavioural tests that run after it.
	t.Cleanup(func() {
		for _, issue := range engine.Issues.Snapshot() {
			engine.Issues.Clear(issue.Path)
		}
		engine.PendingDeletes.Set(nil)
	})
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := config.New("")
	a := test.NewTempApp(t)
	window := test.NewWindow(nil)
	window.Resize(fyne.NewSize(760, 560))
	showSetupWizard(a, window, cfg, func() {})
	save := func(name string) {
		file, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		_ = png.Encode(file, window.Canvas().Capture())
	}
	save("00-setup-1")
	for _, button := range findUI[*tipButton](window.Content()) {
		if button.Text == "Avanti" {
			test.Tap(button)
		}
	}
	save("00-setup-2")
}

// TestCaptureGhostSoftware renders the consultation-only window: it must open
// on the browser and hide every section that belongs to background syncing.
func TestCaptureGhostSoftware(t *testing.T) {
	dir := os.Getenv("NASBOX_UI_CAPTURE")
	if dir == "" {
		t.Skip("set NASBOX_UI_CAPTURE=<dir> to render PNG captures")
	}
	i18n.SetLanguage("it")
	// The selective tree starts a background NAS listing; in this packaged
	// capture process it would race with the test app being destroyed.
	previousLoads := disableBackgroundLoads
	disableBackgroundLoads = true
	t.Cleanup(func() { disableBackgroundLoads = previousLoads })
	// The waiting-file and held-deletion trackers are process globals: this
	// test fills them for the screenshots and must not leak them into the
	// behavioural tests that run after it.
	t.Cleanup(func() {
		for _, issue := range engine.Issues.Snapshot() {
			engine.Issues.Clear(issue.Path)
		}
		engine.PendingDeletes.Set(nil)
	})
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := config.New("")
	cfg.Set("mode", "ghost", false)
	cfg.Set("local_root", t.TempDir(), false)
	cfg.Set("go_theme", "light", false)
	store, err := state.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	client := remote.New(cfg)
	a := test.NewTempApp(t)
	window := test.NewWindow(nil)
	window.Resize(fyne.NewSize(1180, 800))
	c := &clientApp{
		cfg: cfg, store: store, client: client, ghost: true,
		transfers: transfer.New(cfg, client),
		runner:    engine.NewRunner(cfg, store, client, transfer.New(cfg, client)),
		fyneApp:   a, window: window,
		uiTheme: newNAStheme(theme.VariantLight),
		level:   statusOK,
	}
	c.setHint = c.setHintText
	a.Settings().SetTheme(c.uiTheme)
	c.bannerGo = func() {}
	c.browsePath = "Documenti"
	c.browseEntries = []remote.BrowseEntry{
		{Name: "Progetti", Kind: "DIR", Size: 0, MTime: time.Now().Add(-time.Hour).Unix()},
		{Name: "preventivo.txt", Kind: "FILE", Size: 2048, MTime: time.Now().Add(-2 * time.Hour).Unix()},
	}
	window.SetContent(c.buildRoot())
	c.navigate(sectionFiles, filesTabBrowse)
	if c.active != sectionFiles {
		t.Fatalf("ghost mode must open on the browser, got %v", c.active)
	}
	for _, id := range []sectionID{sectionStatus, sectionActivity, sectionNAS} {
		if nav := c.navs[id]; nav != nil && nav.Visible() {
			t.Errorf("sync section %v must be hidden in ghost mode", id)
		}
	}
	file, err := os.Create(filepath.Join(dir, "10-ghost-browse.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, window.Canvas().Capture()); err != nil {
		t.Fatal(err)
	}
}
