// Package ui is the native Fyne client. It supports both X11 and Wayland.
package ui

import (
	"context"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nasbox-go/internal/config"
	"nasbox-go/internal/conflicts"
	"nasbox-go/internal/deletesafety"
	"nasbox-go/internal/diagnostics"
	"nasbox-go/internal/engine"
	"nasbox-go/internal/history"
	"nasbox-go/internal/i18n"
	"nasbox-go/internal/integrity"
	"nasbox-go/internal/metrics"
	"nasbox-go/internal/mirror"
	"nasbox-go/internal/paths"
	"nasbox-go/internal/remote"
	"nasbox-go/internal/selective"
	"nasbox-go/internal/state"
	"nasbox-go/internal/storage"
	"nasbox-go/internal/transfer"
	"nasbox-go/internal/version"
)

// sectionID identifies one of the five top-level navigational areas. The old
// ten flat tabs are grouped underneath these areas as secondary tabs.
const (
	githubProjectURL = "https://github.com/buzzqw/NASBox"
	githubManualURL  = "https://github.com/buzzqw/NASBox/blob/master/MANUAL.md"
	paypalDonateURL  = "https://www.paypal.com/donate/?business=azanzani%40gmail.com&item_name=NASBox"
)

// openExternal opens a link in the default browser. Tests can replace the
// hook so no browser is ever launched during a UI test.
func (c *clientApp) openExternal(raw string) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return
	}
	if c.openURL != nil {
		c.openURL(raw)
		return
	}
	if c.fyneApp != nil {
		_ = c.fyneApp.OpenURL(parsed)
	}
}

type sectionID int

const (
	sectionStatus sectionID = iota
	sectionActivity
	sectionFiles
	sectionNAS
	sectionSettings
)

// Secondary tabs and panes. The many navigate(id, tab) call sites used to pass
// bare integers: inserting a tab silently redirected links to the wrong pane.
const (
	filesTabBrowse = iota
	filesTabConflicts
	filesTabHistory
	filesTabDifferences
)

const (
	nasTabMonitor = iota
	nasTabDevices
	nasTabStorage
)

const (
	settingsTabGeneral = iota
	settingsTabSafety
	settingsTabIntegrity
	settingsTabFolders
	settingsTabAdvanced
	settingsTabAbout
)

// Activity has no tabs: its only distinction is the everyday timeline and the
// technical log.
const (
	activityTimeline = iota
	activityLog
)

// statusLevel drives the semantic colour and the suggested next action of the
// overview banner.
type statusLevel int

const (
	statusStarting statusLevel = iota
	statusOK
	statusProgress
	statusAttention
	statusBlocked
	statusOffline
	statusPaused
)

type clientApp struct {
	cfg             *config.Config
	store           *state.Store
	client          *remote.Client
	transfers       *transfer.Transfer
	transferBackend transfer.Backend
	runner          *engine.Runner
	// ghost keeps the runner idle: no watcher, no change feed, no periodic
	// pull, no automatic upload. Downloads/uploads only happen on demand.
	ghost  bool
	cancel context.CancelFunc

	uiTheme       *nasTheme
	fyneApp       fyne.App
	window        fyne.Window
	setHint       func(string)
	openURL       func(string) // injectable in tests; nil means fyneApp.OpenURL
	syncActive    atomic.Bool
	windowVisible atomic.Bool
	// shortcutsInstalled guards canvas-level shortcuts: buildRoot runs
	// again on language/theme switches, and AddShortcut on the same canvas
	// would otherwise accumulate duplicate handlers (Ctrl+S firing N
	// times after N switches).
	shortcutsInstalled bool
	content            *fyne.Container
	views              map[sectionID]fyne.CanvasObject
	navs               map[sectionID]*navButton
	navActivityBtn     fyne.CanvasObject
	navNASBtn          fyne.CanvasObject
	active             sectionID

	headerTitle  *widget.Label
	headerStatus *widget.Label
	hintLabel    *widget.Label
	eventLabel   *widget.Label

	bannerTitle  *widget.Label
	bannerReason *widget.Label
	bannerBG     *canvas.Rectangle
	bannerGo     func()
	level        statusLevel

	needsCard  *fyne.Container
	needsTitle *widget.Label
	needsHint  *widget.Label
	needsRows  *fyne.Container

	statTracked   *widget.Label
	statConflicts *widget.Label
	statUndo      *widget.Label
	statAudit     *widget.Label

	pauseBtn             *tipButton
	pauseBtnStatus       *tipButton
	cancelBtn            *tipButton
	detailsBtn           *hintButton
	logger               *diagnostics.Logger
	logLines             []string
	activityEvents       []activityEvent
	activityRows         []logRow
	activityTech         bool
	activityList         *widget.List
	activityBox          *fyne.Container
	activityEmpty        *widget.Label
	activitySearch       *widget.Entry
	activityFilter       int
	activityFilterSelect *widget.Select
	activityRetry        *tipButton
	activityToggle       *tipButton
	logEntries           []diagnostics.Entry
	logFiltered          []diagnostics.Entry
	// logRefreshPending coalesces refreshLogView calls: during a busy sync
	// engine events arrive many times a second, and each full filter +
	// activity rebuild (clone + sort) was pure allocation churn that kept
	// the heap near its GC ceiling. UI-thread only (set inside fyne.Do).
	logRefreshPending bool
	confGroups        []conflicts.Group
	conflictBanner    *fyne.Container
	conflictBannerLbl *widget.Label
	confList          *widget.List
	confChoices       []string
	confChoiceList    *widget.List
	confDetail        *widget.Label
	versions          []history.Version
	histList          *widget.List
	histDetail        *widget.Label
	// Rewind controls in the History header (see rewind.go).
	rewindEntry  *widget.Entry
	rewindResult *widget.Label
	rewindAt     int64
	rewindReady  bool
	// Whole-tree rewind date picker (options from --rewind-dates).
	rewindDateSelect  *widget.Select
	rewindDateOptions []remote.RewindDateOption
	historyFilter     *widget.Entry

	browsePath          string
	browseGeneration    uint64
	browseLoading       bool
	browseLoader        func(string) ([]remote.BrowseEntry, error)
	browsePathLabel     *widget.Label
	breadcrumbs         *container.Scroll
	browseSelectedLabel *widget.Label
	downloadPathEntry   *widget.Entry
	browseEntries       []remote.BrowseEntry
	browseList          *widget.List
	browseDeleteBtn     *tipButton
	browseRenameBtn     *tipButton
	browseDownloadBtn   *tipButton
	browsePinBtn        *tipButton
	browseEvictBtn      *tipButton
	browseUploadBtn     *tipButton
	browseVersionsBtn   *tipButton
	browseUpBtn         *tipButton
	browseGoEntry       *widget.Entry
	browseSelection     *fyne.Container // selected file and its actions
	browseActions       *fyne.Container
	downloadNotice      string
	downloadMu          sync.Mutex
	downloadBusy        bool
	downloadPath        string
	mirrorLabel         *widget.Label
	mirrorList          *widget.List
	mirrorEntries       []mirror.Mirror
	selectedMirror      int
	mirrorRemoveBtn     *tipButton
	mirrorToggleBtn     *tipButton
	selectiveDirs       []string
	selectiveList       *widget.List
	nasLabel            *widget.Label
	nasUpdatedLabel     *widget.Label
	virtualMountLabel   *widget.Label
	virtualMountBtn     *tipButton
	// virtualMountState caches the last off-thread mount probe for the
	// needs card: 0 ok/unknown, 1 inactive, 2 stale (mounted, unresponsive).
	virtualMountState int
	// Self-healing of the virtual mount: consecutive bad probes, automatic
	// restart attempts made by the GUI and when the last one happened.
	virtualMu           sync.Mutex
	virtualBadCount     int
	virtualAutoTry      int
	virtualAutoAt       time.Time
	diskValue           *widget.Label
	diskBar             *widget.ProgressBar
	loadValue           *widget.Label
	memoryValue         *widget.Label
	lockValue           *widget.Label
	queueValue          *widget.Label
	devicesLabel        *widget.Label
	deviceList          *widget.List
	deviceEntries       []deviceEntry
	selectedDevice      string
	selectedDeviceLabel *widget.Label
	wideRows            map[fyne.CanvasObject]bool
	tipLayer            *fyne.Container
	palette             *fyne.Container
	paletteEntry        *widget.Entry
	paletteList         *widget.List
	paletteRows         []paletteRow
	paletteOpen         bool
	searchIdx           searchIndex
	historyMode         *widget.Select
	historyDeletedOnly  bool
	versionDeleted      map[string]bool
	searchEntry         *widget.Entry
	searchInfo          *widget.Label
	searchList          *widget.List
	browseSide          *fyne.Container
	searchSide          fyne.CanvasObject
	filePanels          *fyne.Container
	searchHits          []searchHit
	searchSelected      string
	searchTimer         *time.Timer
	searchGen           uint64
	searchRemoteLogged  bool
	searchOpenBtn       *tipButton
	searchFolderBtn     *tipButton
	searchVersionsBtn   *tipButton
	searchCopyBtn       *tipButton
	heldBox             *fyne.Container
	deletesCard         fyne.CanvasObject
	deletesTitle        *widget.Label
	deletesDetail       *widget.Label
	tipTimer            *time.Timer
	tipGen              int
	assignDeviceBtn     *tipButton
	monitorDevicesLabel *widget.Label
	metricsCollector    metrics.Collector
	cpuChart            *metricChart
	loadChart           *metricChart
	netChart            *metricChart
	healthValue         *widget.Label
	cpuValue            *widget.Label
	swapValue           *widget.Label
	netValue            *widget.Label
	ioValue             *widget.Label
	uptimeValue         *widget.Label
	stagingValue        *widget.Label
	metadataValue       *widget.Label
	activityValue       *widget.Label
	storageInsights     storage.Insights
	storageBusy         bool
	storageStatus       *widget.Label
	storageLast         *widget.Label
	storageFolders      *widget.Label
	storageDuplicates   *widget.Label
	storageTrash        *widget.Label
	storageProgress     *widget.ProgressBar
	storageBox          *fyne.Container
	storageAnalyzeBtn   *tipButton
	storageCleanupBtn   *tipButton
	logReload           *hintButton

	resolveBtn  *tipButton
	keepBothBtn *tipButton
	restoreBtn  *tipButton

	fileTabs     *container.AppTabs
	nasTabs      *container.AppTabs
	settingsTabs *container.AppTabs

	// Pane dialogs (former Files tabs): non-nil while the dialog is open,
	// so re-opening raises the existing one instead of stacking copies
	// that reassign the shared pane widget fields.
	conflictsDlg   dialog.Dialog
	differencesDlg dialog.Dialog
	historyDlg     dialog.Dialog

	selectedConflict string
	selectedGroup    string
	selectedVersion  string
	selectedBrowse   string
	// pendingReveal is the synced relative path a file-manager "reveal"
	// request wants selected once its parent folder listing arrives.
	pendingReveal string

	// Redesigned shell (0.19): sidebar status, hero, live transfers, tray.
	statusDot        *canvas.Circle
	lastSyncLabel    *widget.Label
	lastSyncAt       time.Time
	heroCircle       *canvas.Circle
	heroIcon         *widget.Icon
	transferCard     *fyne.Container
	homeBox          *fyne.Container
	advancedHome     []fyne.CanvasObject
	advancedToggle   *widget.Button
	advancedOn       bool
	uiReady          bool
	settingsAll      []*container.TabItem
	navBox           *fyne.Container
	homeTransfer     *transferView
	tabTransfer      *transferView
	tabTransferIdle  *widget.Label
	tabTransferBox   *fyne.Container
	tabTransferPane  fyne.CanvasObject
	confirmDeleteBtn *tipButton
	recentBox        *fyne.Container
	recent           []recentItem
	homeNASLabel     *widget.Label
	homeDiskLabel    *widget.Label
	homeDiskBar      *widget.ProgressBar
	homeHealthLabel  *widget.Label
	homeSummary      [4]*widget.Label
	homeDevicesLabel *widget.Label
	homeTrashLabel   *widget.Label

	diffEntries   []integrity.Difference
	diffExplained *widget.Label
	diffProgress  *widget.Label
	diffHidden    int
	diffAt        string
	ignoredDiffs  map[string]bool
	auditRunning  bool
	diffSummary   *widget.Label
	diffList      *widget.List

	progressMu       sync.Mutex
	statusMu         sync.Mutex
	statusKnown      bool
	lastStatusLevel  statusLevel
	lastStatusReason string
	// What the runner last reported, kept apart from what the banner shows:
	// the visible level also depends on what is waiting for the user.
	runnerLevel      statusLevel
	runnerReason     string
	receivedStatus   bool
	okMu             sync.Mutex
	okTimer          *time.Timer
	okHoldOverride   time.Duration
	progressSince    time.Time
	trayIconState    string
	progress         transfer.Progress
	progressShown    time.Time
	progressTrailing bool

	recentMu       sync.Mutex
	recentPending  []recentItem
	recentFlushing bool
	serverVersion  string

	trayMenu          *fyne.Menu
	traySig           string
	trayBuilt         time.Time
	trayPending       bool
	bandwidthSelect   *widget.Select
	bandwidthUpdating bool
	notifyMu          sync.Mutex
	lastNotify        map[string]time.Time
	syncNotify        *syncNotifier

	emblemMu    sync.Mutex
	markedFiles map[string]bool
	lastEmblem  string
	marked      map[string]bool
}

// Run starts the native client. It blocks until the window/tray exits. When
// the client has no local folder yet it shows the first-run setup wizard and
// only then starts the sync engine, matching the Python client.
func Run(cfg *config.Config, store *state.Store, loggers ...*diagnostics.Logger) {
	selectBackend(cfg)
	detectLanguage(cfg)
	fyneApp := app.NewWithID("it.nasbox.client")
	window := fyneApp.NewWindow(fmt.Sprintf("%s %s", version.AppName, version.AppVersion))
	window.Resize(fyne.NewSize(980, 700))

	var application *clientApp
	openedBySetup := store == nil
	if store == nil || cfg.LocalRoot() == "" {
		showSetupWizard(fyneApp, window, cfg, func() {
			opened, err := state.Open(cfg)
			if err != nil {
				dialog.ShowError(err, window)
				return
			}
			application = startClient(fyneApp, window, cfg, opened, loggers...)
		})
	} else {
		application = startClient(fyneApp, window, cfg, store, loggers...)
	}
	window.ShowAndRun()
	if application != nil {
		application.cancel()
		if openedBySetup && application.store != nil {
			_ = application.store.Close()
		}
	}
}

func startClient(
	fyneApp fyne.App, window fyne.Window, cfg *config.Config, store *state.Store,
	loggers ...*diagnostics.Logger,
) *clientApp {
	client := remote.New(cfg)
	transfers := transfer.New(cfg, client)
	backend := transfer.NewForConfig(cfg, client)
	ctx, cancel := context.WithCancel(context.Background())
	c := &clientApp{
		cfg: cfg, store: store, client: client, transfers: transfers,
		transferBackend: backend,
		ghost:           cfg.Ghost(),
		cancel:          cancel,
		runner:          engine.NewRunner(cfg, store, client, backend, loggers...),
		fyneApp:         fyneApp,
		window:          window,
		uiTheme:         newNAStheme(variantFrom(cfg.String("go_theme"))),
		level:           statusStarting,
	}
	c.syncNotify = newSyncNotifier(c.sendSyncNotification)
	if len(loggers) > 0 {
		c.logger = loggers[0]
	}
	c.storageInsights = storage.Insights{TopFolders: []storage.FolderSize{}, Duplicates: []storage.DuplicateGroup{}}
	c.installTransferObservers()
	c.setTrayIcon("unconfigured")
	c.bannerGo = func() { c.onSync() }
	fyneApp.Settings().SetTheme(c.uiTheme)

	c.setHint = c.setHintText
	window.SetContent(c.buildRoot())
	if c.ghost {
		// A consultation client opens straight on the NAS tree, with the
		// sync-related areas hidden by applyGhostUI().
		c.navigate(sectionFiles, filesTabBrowse)
	} else {
		c.showSection(sectionStatus)
	}
	// Useful for support/diagnostics: open directly on a section. Ghost mode
	// always starts on the browser, regardless of a stale env override.
	if !c.ghost {
		switch strings.ToLower(os.Getenv("NASBOX_START_SECTION")) {
		case "activity":
			c.showSection(sectionActivity)
		case "files":
			c.showSection(sectionFiles)
		case "nas":
			c.showSection(sectionNAS)
		case "settings":
			c.showSection(sectionSettings)
		}
	}
	window.SetOnDropped(func(_ fyne.Position, uris []fyne.URI) {
		// Dropping is only meaningful in the NAS browser: elsewhere it would
		// silently copy files to whatever folder was last open.
		if c.ghost || c.active != sectionFiles {
			return
		}
		locals := make([]string, 0, len(uris))
		for _, uri := range uris {
			if uri != nil && uri.Scheme() == "file" {
				locals = append(locals, uri.Path())
			}
		}
		c.uploadLocalFiles(locals)
	})
	window.SetCloseIntercept(func() {
		c.windowVisible.Store(false)
		window.Hide()
	})
	c.windowVisible.Store(os.Getenv("NASBOX_SERVICE") != "1")
	c.installTray()

	if c.ghost {
		c.applyStatus(statusOK, lt("Modalità consultazione: nessuna sincronizzazione automatica",
			"Consultation mode: no automatic sync"))
	} else {
		c.applyStatus(statusStarting, tr("status.sync_state_starting", nil))
	}
	go c.consumeEvents()
	c.animateTray(func() bool { return c.syncActive.Load() })
	if !c.ghost {
		go func() { _ = c.runner.Run(ctx) }()
	}
	go func() {
		values, err := c.client.PrintConfig()
		if err != nil {
			c.applyStatus(statusOffline, tr("status.diagnostics_offline", nil))
			return
		}
		fyne.Do(func() {
			c.nasLabel.SetText(fmt.Sprintf(tr("ui.nas.config", nil),
				c.cfg.String("nas_lan"), values["VERSION"], values["REPOSITORY_ID"]))
			c.setServerVersion(values["VERSION"])
			c.updateTrashUsage(values)
		})
	}()
	go c.refreshHistory()
	go c.refreshBrowse()
	if !c.ghost {
		go c.refreshConflicts()
		go c.refreshSelective()
		c.refreshMirrorLabel()
		go c.seedRecent()
		go c.watchScanProgress(ctx)
	}
	go c.reloadLog()
	c.refreshStats()
	go c.refreshMonitor()
	c.appendLog(tr("main_window.brand_tagline", nil) + " — " + version.AppVersion)
	c.debugMinSize()
	go c.tickRelativeTimes(ctx)
	go c.autoUpdateLoop(ctx)
	stopIPC := c.startDesktopIntegration()
	go func() {
		<-ctx.Done()
		stopIPC()
	}()
	return c
}

// tickRelativeTimes keeps "2 min fa" style labels current.
func (c *clientApp) syncTransfers() transfer.Backend {
	if c.transferBackend != nil {
		return c.transferBackend
	}
	return c.transfers
}

func (c *clientApp) tickRelativeTimes(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// The full tracked-file index is only a cache for search:
			// release it after minutes of inactivity instead of holding
			// tens of MB for the process lifetime.
			c.freeSearchIndexIfStale(5 * time.Minute)
			fyne.Do(func() {
				c.updateLastSync()
				if !c.windowVisible.Load() {
					// Tray-hidden: skip the widget rebuilds (and the
					// config-file re-read below) until the window is
					// shown again; relative-time labels only move at
					// minute boundaries anyway.
					return
				}
				c.renderRecent()
				c.refreshTransfersPane()
				c.refreshHeld()
			})
			if c.windowVisible.Load() {
				c.refreshMirrorLabel()
			}
		}
	}
}

// detectLanguage honours the configured language; "auto" follows the session
// locale, falling back to Italian as in the legacy client.
func detectLanguage(cfg *config.Config) {
	switch strings.ToLower(cfg.String("language")) {
	case "it", "en":
		i18n.SetLanguage(strings.ToLower(cfg.String("language")))
	default:
		locale := strings.ToLower(os.Getenv("LANG"))
		if strings.HasPrefix(locale, "en") {
			i18n.SetLanguage("en")
		} else {
			i18n.SetLanguage("it")
		}
	}
}

// displayBackend reports the effective display backend for the About pane.
func displayBackend(cfg *config.Config) string {
	choice := strings.ToLower(cfg.String("go_display_backend"))
	if choice == "" || choice == "auto" {
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			return "wayland (auto)"
		}
		return "x11 (auto)"
	}
	return choice
}

// selectBackend must run before app.NewWithID. X11 and Wayland are both
// supported by Fyne; this only selects which one to use.
func selectBackend(cfg *config.Config) {
	choice := strings.ToLower(cfg.String("go_display_backend"))
	if choice == "" || choice == "auto" {
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			choice = "wayland"
		} else {
			choice = "x11"
		}
	}
	if choice == "x11" || choice == "wayland" {
		_ = os.Setenv("FYNE_BACKEND", choice)
	}
}

// ---------------------------------------------------------------------------
// Shell: header, sidebar, content holder and footer
// ---------------------------------------------------------------------------

func (c *clientApp) buildRoot() fyne.CanvasObject {
	c.views = make(map[sectionID]fyne.CanvasObject)
	c.navs = make(map[sectionID]*navButton)
	c.content = container.NewStack()
	// The previous settings widget tree is discarded by the rebuild;
	// forget its wide-row registrations instead of retaining every
	// retired tree in the map for the process lifetime.
	c.wideRows = nil

	sidebar := c.buildSidebar()
	header := c.buildHeader()
	c.buildSections()
	c.setAdvanced(c.cfg.Bool("ui_advanced"), false)
	if c.ghost {
		c.applyGhostUI()
	}
	c.uiReady = true
	c.showSection(c.active)
	c.installShortcuts()
	main := container.NewBorder(header, nil, nil, nil, container.NewPadded(c.content))
	c.tipLayer = container.NewWithoutLayout()
	c.palette = c.buildPalette()
	return container.NewStack(container.NewBorder(nil, nil, sidebar, nil, main), c.palette, c.tipLayer)
}

// applyGhostUI removes everything that belongs to background syncing. The
// consultation client keeps only "File" (browse/download/upload) and
// "Impostazioni" (connection details and updates).
func (c *clientApp) applyGhostUI() {
	for _, id := range []sectionID{sectionStatus, sectionActivity, sectionNAS} {
		if item, ok := c.navs[id]; ok {
			item.Hide()
		}
	}
	if c.advancedToggle != nil {
		c.advancedToggle.Hide()
	}
}

// installShortcuts publishes the shortcuts in the main menu. Canvas-level
// shortcuts are swallowed by a focused widget.Entry (the Fyne driver hands the
// shortcut to the focused Shortcutable and never reaches the canvas), so after
// a click in the search box Ctrl+S, Ctrl+F, F5 and Ctrl+1..5 did nothing. The
// main menu is checked first, so it works in every case and makes the
// shortcuts discoverable.
func (c *clientApp) installShortcuts() {
	if c.window == nil {
		return
	}
	ctrl := func(key fyne.KeyName) fyne.Shortcut {
		return &desktop.CustomShortcut{KeyName: key, Modifier: fyne.KeyModifierControl}
	}
	item := func(label string, shortcut fyne.Shortcut, action func()) *fyne.MenuItem {
		entry := fyne.NewMenuItem(label, action)
		entry.Shortcut = shortcut
		return entry
	}
	file := fyne.NewMenu(tr("ui.menu.file", nil),
		item(tr("ui.action.sync_short", nil), ctrl(fyne.KeyS), c.onSync),
		item(tr("ui.menu.pause_resume", nil), ctrl(fyne.KeyP), c.onPause),
		fyne.NewMenuItemSeparator(),
		item(tr("status.open_folder_btn", nil), nil, c.openLocalFolder),
	)
	view := fyne.NewMenu(tr("ui.menu.view", nil),
		item(tr("main_window.tab_status", nil), ctrl(fyne.Key1), func() { c.showSection(sectionStatus) }),
		item(tr("ui.nav.activity", nil), ctrl(fyne.Key2), func() { c.showSection(sectionActivity) }),
		item(tr("ui.nav.files", nil), ctrl(fyne.Key3), func() { c.showSection(sectionFiles) }),
		item(tr("ui.nav.nas", nil), ctrl(fyne.Key4), func() { c.showSection(sectionNAS) }),
		item(tr("main_window.tab_settings", nil), ctrl(fyne.Key5), func() { c.showSection(sectionSettings) }),
		fyne.NewMenuItemSeparator(),
		item(tr("ui.palette.open", nil), ctrl(fyne.KeyK), c.showPalette),
		item(tr("ui.menu.search", nil), ctrl(fyne.KeyF), c.focusSearch),
		item(tr("ui.menu.refresh", nil), &desktop.CustomShortcut{KeyName: fyne.KeyF5}, c.refreshCurrentSection),
		item(tr("ui.menu.activity_log", nil), ctrl(fyne.KeyL), func() { c.navigate(sectionActivity, activityLog) }),
	)
	help := fyne.NewMenu(tr("ui.menu.help", nil),
		item(tr("ui.link.manual", nil), nil, func() { c.openExternal(githubManualURL) }),
		item(tr("ui.link.github", nil), nil, func() { c.openExternal(githubProjectURL) }),
		item(tr("ui.action.donate", nil), nil, func() { c.openExternal(paypalDonateURL) }),
	)
	c.window.SetMainMenu(fyne.NewMainMenu(file, view, help))
	// Belt and braces: the Fyne driver gives a shortcut to the focused widget
	// before the canvas, and the menu is the primary path. Registering the same
	// shortcuts on the canvas too means Ctrl+K/S/P/F/1..5 still work when the
	// menu path is not available and no text field has the focus.
	if canvas := c.window.Canvas(); canvas != nil && !c.shortcutsInstalled {
		c.shortcutsInstalled = true
		canvas.AddShortcut(ctrl(fyne.KeyK), func(fyne.Shortcut) { c.showPalette() })
		canvas.AddShortcut(ctrl(fyne.KeyS), func(fyne.Shortcut) { c.onSync() })
		canvas.AddShortcut(ctrl(fyne.KeyP), func(fyne.Shortcut) { c.onPause() })
		canvas.AddShortcut(ctrl(fyne.KeyF), func(fyne.Shortcut) { c.focusSearch() })
		canvas.AddShortcut(ctrl(fyne.KeyL), func(fyne.Shortcut) { c.navigate(sectionActivity, activityLog) })
		canvas.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyF5}, func(fyne.Shortcut) { c.refreshCurrentSection() })
		canvas.AddShortcut(ctrl(fyne.Key1), func(fyne.Shortcut) { c.showSection(sectionStatus) })
		canvas.AddShortcut(ctrl(fyne.Key2), func(fyne.Shortcut) { c.showSection(sectionActivity) })
		canvas.AddShortcut(ctrl(fyne.Key3), func(fyne.Shortcut) { c.showSection(sectionFiles) })
		canvas.AddShortcut(ctrl(fyne.Key4), func(fyne.Shortcut) { c.showSection(sectionNAS) })
		canvas.AddShortcut(ctrl(fyne.Key5), func(fyne.Shortcut) { c.showSection(sectionSettings) })
	}
}

func (c *clientApp) refreshCurrentSection() {
	switch c.active {
	case sectionActivity:
		c.appendAction(tr("ui.activity.refreshed", nil))
	case sectionFiles:
		c.appendAction(tr("browse.refresh_btn", nil))
		c.refreshConflicts()
		c.refreshHistory()
		c.refreshBrowse()
	case sectionNAS:
		c.appendAction(tr("ui.action.server_check", nil))
		c.pollMetrics()
	default:
		c.refreshStats()
		c.appendAction(tr("ui.activity.refreshed", nil))
	}
}

func (c *clientApp) sectionLabel(id sectionID) string {
	switch id {
	case sectionStatus:
		return tr("main_window.tab_status", nil)
	case sectionActivity:
		return tr("ui.nav.activity", nil)
	case sectionFiles:
		return tr("ui.nav.files", nil)
	case sectionNAS:
		return tr("ui.nav.nas", nil)
	default:
		return tr("main_window.tab_settings", nil)
	}
}

func (c *clientApp) showSection(id sectionID) {
	if c.content == nil {
		return
	}
	if c.ghost && id != sectionFiles && id != sectionSettings {
		return
	}
	// Deep links (needs card, palette, tray) into the technical sections
	// reveal their nav items for this session; the persisted simple view
	// still applies from the next start.
	if !c.advancedOn && (id == sectionActivity || id == sectionNAS) {
		c.setAdvanced(true, false)
	}
	view, ok := c.views[id]
	if !ok {
		return
	}
	c.active = id
	c.content.Objects = []fyne.CanvasObject{view}
	c.content.Refresh()
	c.headerTitle.SetText(c.sectionLabel(id))
	if c.eventLabel != nil {
		c.eventLabel.SetText(c.sectionLabel(id))
	}
	for section, item := range c.navs {
		item.setSelected(section == id)
	}
}

// navigate switches area and, when requested, a secondary tab inside it.
func (c *clientApp) navigate(id sectionID, tab int) {
	c.showSection(id)
	if id == sectionActivity {
		// One timeline; the technical log is the only different pane.
		if c.activityToggle != nil {
			c.setActivityTech(tab == activityLog)
		}
		return
	}
	if id == sectionFiles {
		// Files is a single browse pane; the former Conflicts/History/
		// Differences tabs are now dialogs (see panedialogs.go), opened
		// from these deep links so no capability is lost.
		switch tab {
		case filesTabConflicts:
			c.showConflictsDialog()
		case filesTabDifferences:
			c.showDifferencesDialog()
		case filesTabHistory:
			c.showHistoryDialog()
		}
		return
	}
	var tabs *container.AppTabs
	switch id {
	case sectionNAS:
		tabs = c.nasTabs
	case sectionSettings:
		tabs = c.settingsTabs
	}
	if tabs != nil && tab >= 0 && tab < len(tabs.Items) {
		tabs.SelectIndex(tab)
	}
}

// ---------------------------------------------------------------------------
// Sections
// ---------------------------------------------------------------------------

func (c *clientApp) buildSections() {
	c.views[sectionStatus] = container.NewVScroll(c.statusView())
	c.views[sectionActivity] = c.activityView()
	c.views[sectionFiles] = c.filesView()
	c.views[sectionNAS] = c.nasView() // each tab scrolls on its own: the tab bar stays put
	c.views[sectionSettings] = c.settingsView()
}

func (c *clientApp) filteredVersions() []history.Version {
	query := ""
	if c.historyFilter != nil {
		query = strings.ToLower(strings.TrimSpace(c.historyFilter.Text))
	}
	onlyDeleted := c.historyMode == nil || c.historyDeletedOnly
	result := make([]history.Version, 0, len(c.versions))
	seen := map[string]bool{}
	for _, version := range c.versions {
		if query != "" && !strings.Contains(strings.ToLower(version.Original), query) {
			continue
		}
		if onlyDeleted {
			// Files that are gone from this PC, newest copy of each only: the
			// list reads like a recycle bin, not like a changelog.
			if !c.versionDeleted[version.Original] || seen[version.Original] {
				continue
			}
			seen[version.Original] = true
		}
		result = append(result, version)
	}
	return result
}

func shortTimestamp(value string) string {
	if len(value) >= 16 {
		return value[5:10] + " " + value[11:16]
	}
	return value
}

func humanBytes(size int64) string {
	switch {
	case size >= 1<<40:
		return fmt.Sprintf("%.1f TB", float64(size)/(1<<40))
	case size >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(size)/(1<<30))
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

func valueOrDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	return value
}

func (c *clientApp) filesView() fyne.CanvasObject {
	// Files is a single browse pane (Dropbox-like): c.fileTabs stays nil.
	// Conflicts, History and Differences are no longer tabs; navigate()
	// deep links open them as dialogs (see panedialogs.go).
	return c.buildBrowsePane()
}

func (c *clientApp) nasView() fyne.CanvasObject {
	c.nasLabel = widget.NewLabel(tr("status.diagnostics_loading", nil))
	c.nasLabel.Wrapping = fyne.TextWrapWord
	c.nasUpdatedLabel = widget.NewLabel("")
	c.devicesLabel = widget.NewLabel(tr("devices.empty", nil))
	c.devicesLabel.Wrapping = fyne.TextWrapWord
	c.monitorDevicesLabel = widget.NewLabel(tr("devices.empty", nil))
	c.monitorDevicesLabel.Wrapping = fyne.TextWrapWord

	// Disk: caption, value and a slim bar (no percentage painted over it: the
	// value already says "77% usato").
	c.diskBar = widget.NewProgressBar()
	c.diskBar.TextFormatter = func() string { return "" }
	diskCaption := widget.NewLabel(tr("metrics.disk_title", nil))
	diskCaption.Importance = widget.LowImportance
	diskCaption.SizeName = theme.SizeNameCaptionText
	c.diskValue = widget.NewLabelWithStyle("—", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	diskCard := c.surface(container.NewVBox(diskCaption, c.diskValue, c.diskBar), "")

	var memoryTile, swapTile, ioTile, uptimeTile, lockTile fyne.CanvasObject
	var queueTile, stagingTile, metadataTile fyne.CanvasObject
	c.memoryValue, memoryTile = c.statTile("—", tr("metrics.memory_title", nil))
	c.swapValue, swapTile = c.statTile("—", tr("metrics.swap_title", nil))
	c.ioValue, ioTile = c.statTile("—", tr("metrics.io_title", nil))
	c.uptimeValue, uptimeTile = c.statTile("—", tr("metrics.uptime_title", nil))
	c.lockValue, lockTile = c.statTile("—", tr("settings.nas_fact_lock_label", nil))
	c.queueValue, queueTile = c.statTile("—", tr("metrics.queue_label", nil))
	c.stagingValue, stagingTile = c.statTile("—", tr("metrics.staging_label", nil))
	c.metadataValue, metadataTile = c.statTile("—", tr("metrics.metadata_label", nil))
	c.healthValue = widget.NewLabel(tr("metrics.status_unknown", nil))
	c.healthValue.Wrapping = fyne.TextWrapWord
	c.activityValue = widget.NewLabel(tr("metrics.activity_idle", nil))
	c.activityValue.Wrapping = fyne.TextWrapWord
	c.activityValue.Importance = widget.LowImportance
	c.nasUpdatedLabel.Importance = widget.LowImportance
	c.nasUpdatedLabel.SizeName = theme.SizeNameCaptionText

	// The CPU, load and network cards carry their detail line (I/O wait,
	// 5/15 min load, down/up rates) under the chart: the same numbers used to
	// be repeated in separate tiles.
	var cpuCard, loadCard, netCard fyne.CanvasObject
	c.cpuChart, cpuCard, c.cpuValue = c.newMetricChart(tr("ui.chart.cpu", nil), " %", 100)
	c.loadChart, loadCard, c.loadValue = c.newMetricChart(tr("ui.chart.load", nil), "", 0)
	c.netChart, netCard, c.netValue = c.newMetricChart(tr("ui.chart.net", nil), " MB/s", 0)
	c.virtualMountLabel = widget.NewLabel("")
	c.virtualMountLabel.Wrapping = fyne.TextWrapWord
	c.virtualMountBtn = plainButton(tr("ui.virtual.mount_restart", nil), theme.ViewRefreshIcon(),
		tr("ui.virtual.mount_restart", nil), widget.LowImportance, c.onVirtualMountRestart, c.setHint)
	summary := c.surface(container.NewVBox(
		container.NewBorder(nil, nil, nil, c.nasUpdatedLabel, c.nasLabel),
		c.healthValue,
		c.activityValue,
		c.virtualMountLabel,
		container.NewHBox(c.virtualMountBtn),
	), "")
	monitorPane := container.NewVBox(
		summary,
		container.NewGridWithColumns(3, cpuCard, loadCard, netCard),
		diskCard,
		tileRows(4, memoryTile, swapTile, uptimeTile, ioTile, lockTile, queueTile, stagingTile, metadataTile),
		c.surface(container.NewVBox(
			widget.NewLabelWithStyle(tr("status.nas_overview_title", nil), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			c.monitorDevicesLabel,
		), ""),
		container.NewHBox(newHintButton(tr("ui.action.server_check", nil), theme.ViewRefreshIcon(),
			tr("ui.action.server_check_hint", nil), widget.MediumImportance, c.onServerCheck, c.setHint)),
	)
	c.deviceList = newRowList(
		func() int { return len(c.deviceEntries) }, 160, 220,
		func(id int, row *listRow) {
			entry := c.deviceEntries[id]
			row.icon.SetResource(theme.ComputerIcon())
			row.name.SetText(c.deviceName(entry))
			row.meta.SetText(c.deviceSubtitle(entry))
		},
	)
	c.deviceList.OnSelected = func(id widget.ListItemID) {
		if int(id) < len(c.deviceEntries) {
			c.selectedDevice = c.deviceEntries[id].ID
			c.updateDevicesLabel()
		}
	}
	c.assignDeviceBtn = plainButton(tr("ui.action.assign_device", nil), theme.DocumentCreateIcon(),
		tr("ui.action.assign_device_hint", nil), widget.MediumImportance, c.onAssignDevice, c.setHint)
	c.assignDeviceBtn.Disable()
	c.selectedDeviceLabel = widget.NewLabel(tr("ui.device.none_selected", nil))
	c.selectedDeviceLabel.Wrapping = fyne.TextWrapWord
	devicesPane := container.NewBorder(
		container.NewVBox(
			c.sectionTitle("", tr("ui.device.assign_note", nil)),
			c.selectedDeviceLabel,
			container.NewHBox(
				c.assignDeviceBtn,
				newHintButton(tr("devices.refresh_btn", nil), theme.ViewRefreshIcon(),
					tr("ui.device.refresh_hint", nil), widget.LowImportance, func() {
						c.appendAction(tr("devices.refresh_btn", nil))
						c.pollMetrics()
					}, c.setHint),
			),
		),
		nil, nil, nil, c.deviceList,
	)
	c.nasTabs = container.NewAppTabs(
		container.NewTabItem(tr("main_window.tab_metrics", nil), container.NewVScroll(inset(capWidth(monitorPane, 760)))),
		container.NewTabItem(tr("devices.title", nil), devicesPane),
		container.NewTabItem(tr("storage.title", nil), c.buildStoragePane()),
	)
	return c.nasTabs
}

func (c *clientApp) updateDevicesLabel() {
	if c.assignDeviceBtn != nil {
		if c.selectedDevice == "" {
			c.assignDeviceBtn.Disable()
		} else {
			c.assignDeviceBtn.Enable()
		}
	}
	if c.selectedDeviceLabel == nil {
		return
	}
	if c.selectedDevice == "" {
		c.selectedDeviceLabel.SetText(tr("ui.device.none_selected", nil))
		return
	}
	c.selectedDeviceLabel.SetText(tr("ui.device.selected", map[string]any{"id": c.selectedDevice}))
}

func (c *clientApp) settingsView() fyne.CanvasObject {
	c.mirrorLabel = widget.NewLabel("")
	c.mirrorLabel.Wrapping = fyne.TextWrapWord
	c.mirrorEntries = mirror.Configured(c.cfg)
	c.mirrorList = newRowList(
		func() int { return len(c.mirrorEntries) }, 260, 140,
		func(id int, row *listRow) {
			entry := c.mirrorEntries[id]
			row.icon.SetResource(theme.FolderIcon())
			row.name.SetText(entry.Source)
			row.meta.SetText(entry.Dest + " · " + mirrorStateShort(entry))
		},
	)
	c.mirrorList.OnSelected = func(id widget.ListItemID) {
		c.selectedMirror = int(id)
		c.updateMirrorButtons()
	}
	c.mirrorRemoveBtn = plainButton(tr("mirrors.remove_btn", nil), theme.DeleteIcon(),
		tr("mirrors.remove_tooltip", nil), widget.DangerImportance, c.onRemoveMirror, c.setHint)
	c.mirrorToggleBtn = plainButton(tr("ui.mirror.disable", nil), theme.MediaPauseIcon(),
		tr("mirrors.col_enabled_tooltip", nil), widget.LowImportance, c.onToggleMirror, c.setHint)
	c.mirrorRemoveBtn.Disable()
	c.mirrorToggleBtn.Disable()
	c.selectiveList = newTextList(
		func() int { return len(c.selectiveDirs) },
		func(id int, label *widget.Label) {
			dir := c.selectiveDirs[id]
			prefix := "☑ "
			if selective.Excluded(c.cfg, dir) {
				prefix = "☐ "
			}
			label.SetText(prefix + dir)
		},
	)
	c.selectiveList.OnSelected = c.onToggleSelective

	general := container.NewVBox(
		c.settingsAppearance(),
		c.settingsDesktop(),
		c.settingsConfigBackup(),
		c.settingsConnection(),
		c.settingsSync(),
		c.listGroup(tr("ui.settings.info_title", nil), "",
			widget.NewLabel(fmt.Sprintf("%s: %s", tr("settings.info_config_label", nil), valueOrDash(c.cfg.Path))),
			widget.NewLabel(fmt.Sprintf("%s: %s", tr("status.config_local_folder", nil), valueOrDash(c.cfg.LocalRoot()))),
		),
	)
	folders := container.NewVBox(
		c.sectionTitle(tr("ui.group.folders", nil), tr("mirrors.authority_note", nil)),
		c.surface(container.NewVBox(
			widget.NewLabelWithStyle(tr("main_window.tab_mirrors", nil), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			c.note(tr("ui.dialog.mirror_note", nil)),
			c.mirrorLabel,
			container.NewGridWrap(fyne.NewSize(1, 140), c.mirrorList),
			buttonRows(2,
				newHintButton(tr("ui.action.sync_folders", nil), theme.ViewRefreshIcon(),
					tr("mirrors.sync_now_tooltip", nil), widget.MediumImportance, c.onMirrorSync, c.setHint),
				newHintButton(tr("ui.action.add_mirror", nil), theme.ContentAddIcon(),
					tr("ui.settings.add_mirror_hint", nil), widget.HighImportance, c.onAddMirror, c.setHint),
				c.mirrorToggleBtn,
				c.mirrorRemoveBtn,
			),
		), ""),
		c.surface(container.NewVBox(
			widget.NewLabelWithStyle(tr("dialogs.selective.title", nil), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			c.note(tr("ui.hint.selective", nil)),
			c.buildSelectiveTree(),
		), ""),
		c.surface(c.excludePatternsSetting(), ""),
	)
	about := c.listGroup(tr("ui.group.about", nil), "",
		widget.NewLabel(fmt.Sprintf("%s: %s %s", strings.TrimSuffix(tr("settings.info_version_label", nil), ":"), version.AppName, version.AppVersion)),
		widget.NewLabel(fmt.Sprintf("%s: %s", strings.TrimSuffix(tr("settings.info_min_server_label", nil), ":"), valueOrDash(c.cfg.String("min_server_version")))),
		container.NewGridWithColumns(2,
			newHintButton(tr("ui.action.check_update", nil), theme.ViewRefreshIcon(),
				tr("main_window.version_tooltip", nil), widget.HighImportance, c.onCheckUpdate, c.setHint),
			newHintButton(tr("ui.server_update.check", nil), theme.StorageIcon(),
				tr("ui.server_update.check_hint", nil), widget.MediumImportance, c.onCheckServerUpdate, c.setHint),
		),
		newHintButton(tr("ui.action.confirm_delete", nil), theme.ConfirmIcon(),
			tr("status.confirm_deletes_tooltip", nil), widget.DangerImportance, c.onConfirmDelete, c.setHint),
		container.NewGridWithColumns(3,
			newHintButton("💛 "+tr("ui.action.donate", nil), nil,
				tr("ui.action.donate_hint", nil), widget.LowImportance,
				func() { c.openExternal(paypalDonateURL) }, c.setHint),
			newHintButton(tr("ui.link.github", nil), nil,
				tr("ui.link.github_hint", nil), widget.LowImportance,
				func() { c.openExternal(githubProjectURL) }, c.setHint),
			newHintButton(tr("ui.link.manual", nil), nil,
				tr("ui.link.manual_hint", nil), widget.LowImportance,
				func() { c.openExternal(githubManualURL) }, c.setHint),
		),
	)
	c.settingsTabs = container.NewAppTabs(
		container.NewTabItem(tr("ui.group.general", nil), container.NewVScroll(inset(general))),
		container.NewTabItem(tr("ui.settings.safety_tab", nil), container.NewVScroll(inset(c.settingsSafety()))),
		container.NewTabItem(tr("ui.settings.integrity_tab", nil), container.NewVScroll(inset(c.settingsIntegrity()))),
		container.NewTabItem(tr("ui.group.folders", nil), container.NewVScroll(inset(folders))),
		container.NewTabItem(tr("ui.settings.advanced_tab", nil), container.NewVScroll(inset(c.settingsAdvanced()))),
		container.NewTabItem(tr("ui.group.about", nil), container.NewVScroll(inset(container.NewVBox(c.buildHealthPane(), about)))),
	)
	c.settingsAll = append([]*container.TabItem(nil), c.settingsTabs.Items...)
	if index, err := strconv.Atoi(os.Getenv("NASBOX_SETTINGS_TAB")); err == nil &&
		index >= 0 && index < len(c.settingsTabs.Items) {
		c.settingsTabs.SelectIndex(index)
	}
	return c.settingsTabs
}

// ---------------------------------------------------------------------------
// Status semantics
// ---------------------------------------------------------------------------

// applyStatus is the entry point for runner events. An identical (level, reason)
// repeated back to back changes nothing on screen, so it is dropped: redrawing
// the banner for the same state is what made the window blink.
func (c *clientApp) applyStatus(level statusLevel, reason string) {
	c.statusMu.Lock()
	c.runnerLevel, c.runnerReason, c.receivedStatus = level, reason, true
	c.statusMu.Unlock()
	fyne.Do(c.renderStatus)
}

// renderStatus merges what the runner reported with what is waiting for the
// user. The banner may say "all synced" only when nothing needs a decision:
// three conflicts used to coexist with a green "Tutto sincronizzato".
// Runs on the UI thread (fyne.Do from applyStatus, direct from refreshNeeds).
func (c *clientApp) renderStatus() {
	c.statusMu.Lock()
	level, reason, received := c.runnerLevel, c.runnerReason, c.receivedStatus
	c.statusMu.Unlock()
	if !received {
		return
	}
	if level == statusOK {
		if summary := c.needsSummary(); summary != "" {
			level, reason = statusAttention, summary
		}
	}
	c.statusMu.Lock()
	same := c.statusKnown && c.lastStatusLevel == level && c.lastStatusReason == reason
	c.statusKnown, c.lastStatusLevel, c.lastStatusReason = true, level, reason
	c.statusMu.Unlock()
	if same {
		return
	}
	c.applyStatusUI(level, reason)
}

// okHold is how long "all synced" waits before it is shown. One change often
// causes two passes a moment apart (the upload, then the one triggered by the
// NAS revision it produced); without the hold the banner flipped in-progress →
// synced → in-progress → synced for a single file.
const okHold = 1200 * time.Millisecond

func (c *clientApp) holdOK(apply func()) {
	c.okMu.Lock()
	defer c.okMu.Unlock()
	if c.okTimer != nil {
		c.okTimer.Stop()
	}
	hold := okHold
	if c.okHoldOverride > 0 {
		hold = c.okHoldOverride
	}
	c.okTimer = time.AfterFunc(hold, apply)
}

// cancelOK drops a pending "all synced" because new work has started.
func (c *clientApp) cancelOK() {
	c.okMu.Lock()
	defer c.okMu.Unlock()
	if c.okTimer != nil {
		c.okTimer.Stop()
		c.okTimer = nil
	}
}

func iconStateForLevel(level statusLevel) string {
	switch level {
	case statusOK:
		return "synced"
	case statusProgress:
		return "syncing"
	case statusPaused:
		return "paused"
	case statusAttention, statusBlocked, statusOffline:
		return "error"
	default:
		return "unconfigured"
	}
}

func (c *clientApp) applyStatusUI(level statusLevel, reason string) {
	// Invariant, enforced at the last possible point: a green "all synced"
	// while something waits for the user is never acceptable, even when a
	// caller skips renderStatus.
	if level == statusOK {
		if summary := c.needsSummary(); summary != "" {
			level, reason = statusAttention, summary
		}
	}
	if strings.TrimSpace(reason) == "" {
		reason = tr("status.sync_state_ready", nil)
	}
	c.level = level
	c.syncActive.Store(level == statusProgress)
	if level != statusProgress {
		c.setTrayIcon(iconStateForLevel(level))
	}
	var title, next, action string
	var colour fyne.ThemeColorName
	var goFn func()
	switch level {
	case statusOK:
		title, next, colour = tr("overview.banner_ok", nil), tr("ui.status.ok_next", nil), theme.ColorNameSuccess
		action, goFn = tr("ui.action.sync_short", nil), func() { c.onSync() }
	case statusProgress:
		title, next, colour = tr("overview.banner_progress", nil), tr("ui.status.progress_next", nil), theme.ColorNamePrimary
		action, goFn = tr("main_window.tab_transfers", nil), func() { c.navigate(sectionActivity, activityTimeline) }
	case statusAttention:
		title, next, colour = tr("overview.banner_warning", nil), tr("ui.status.attention_next", nil), theme.ColorNameWarning
		action, goFn = tr("main_window.tab_log", nil), func() { c.navigate(sectionActivity, activityTimeline) }
		if c.needsSummary() != "" {
			// The reason is already the list of what needs the user; the button
			// opens the first item instead of the raw technical log.
			title, next = tr("ui.status.needs_title", nil), tr("ui.status.needs_action", nil)
			action, goFn = tr("ui.status.needs_action", nil), c.firstNeed
		}
	case statusBlocked:
		title, next, colour = tr("ui.status.blocked", nil), tr("ui.status.blocked_next", nil), theme.ColorNameError
		if len(engine.PendingDeletes.Paths()) > 0 {
			next = lt("scegli qui sotto se eliminarli anche dal NAS o ripristinarli.", "choose below whether to delete them from the NAS too or bring them back.")
		}
		// The decision (held deletions, folder guard confirmation) is on the
		// home page, not in the technical log.
		action, goFn = tr("ui.status.needs_action", nil), func() { c.showSection(sectionStatus) }
	case statusOffline:
		title, next, colour = tr("overview.banner_offline", nil), tr("overview.step_unreachable", nil), theme.ColorNameError
		action, goFn = tr("main_window.tab_settings", nil), func() { c.navigate(sectionSettings, settingsTabGeneral) }
	case statusPaused:
		title, next, colour = tr("ui.status.paused", nil), tr("overview.step_paused", nil), theme.ColorNameWarning
		action, goFn = tr("status.resume_btn", nil), func() { c.onPause() }
	default:
		title, next, colour = tr("status.starting", nil), tr("status.sync_state_starting", nil), theme.ColorNamePrimary
		action, goFn = tr("main_window.tab_status", nil), func() { c.showSection(sectionStatus) }
	}
	c.bannerBG.FillColor = c.bannerTint(colour)
	c.bannerBG.Refresh()
	if c.heroCircle != nil {
		icon, heroColour := heroStyle(level)
		c.heroCircle.FillColor = c.tint(heroColour)
		c.heroCircle.Refresh()
		c.heroIcon.SetResource(theme.NewColoredResource(icon, theme.ColorNameForegroundOnPrimary))
	}
	if c.statusDot != nil {
		_, dotColour := heroStyle(level)
		c.statusDot.FillColor = c.tint(dotColour)
		c.statusDot.Refresh()
	}
	if c.confirmDeleteBtn != nil {
		if level == statusBlocked && len(engine.PendingDeletes.Paths()) == 0 {
			c.confirmDeleteBtn.Show()
		} else {
			c.confirmDeleteBtn.Hide()
		}
	}
	if level == statusOK {
		c.lastSyncAt = time.Now()
	}
	c.updateFolderEmblem(level)
	c.updateLastSync()
	switch level {
	case statusBlocked:
		// Fixed throttle keys: embedding the free-form reason made every
		// distinct message a permanent new map entry.
		c.notify("blocked", title, reason, 30*time.Minute)
	case statusOffline:
		c.notify("offline", title, reason, 2*time.Hour)
	case statusAttention:
		c.notify("attention", title, reason, time.Hour)
	}
	c.bannerTitle.SetText(plainTitle(title))
	c.bannerReason.SetText(reason)
	c.bannerGo = goFn
	if c.headerStatus != nil {
		c.headerStatus.SetText(plainTitle(title))
	}
	c.refreshTray()
	if c.detailsBtn != nil {
		c.detailsBtn.SetText(action)
		c.detailsBtn.hint = fmt.Sprintf("%s: %s", tr("assurance.guidance_title", nil), next)
		// The header already has Sync and Pause/Resume: repeating them in the
		// banner showed the same buttons twice. The banner button only appears
		// when it leads somewhere else (Transfers, Log, Settings).
		if level == statusOK || level == statusPaused || level == statusStarting {
			c.detailsBtn.Hide()
		} else {
			c.detailsBtn.Show()
		}
	}
	if c.pauseBtnStatus != nil {
		c.pauseBtnStatus.Hide()
	}
	if c.cancelBtn != nil {
		if level == statusProgress {
			c.cancelBtn.Show()
		} else {
			c.cancelBtn.Hide()
		}
	}
	if c.homeBox != nil {
		c.homeBox.Refresh()
	}
}

// looksOffline tells a connection problem from an error the NAS itself
// reported. A bare "ssh" in the text used to count: any remote command that
// exited 1 ("ssh: exit status 1") was shown as "Offline" although the NAS was
// reachable. ssh exits 255 when it cannot connect.
func looksOffline(message string) bool {
	lower := strings.ToLower(message)
	for _, token := range []string{
		"offline", "unreachable", "irraggiungibile", "non raggiungibile", "connection refused",
		"connection timed out", "connection closed", "connection reset", "no route to host",
		"no such host", "could not resolve", "network is", "broken pipe", "timeout",
		"exit status 255",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func (c *clientApp) prependLine(target *[]string, line string) {
	entry := time.Now().Format("15:04:05") + "  " + line
	*target = append([]string{entry}, (*target)...)
	if len(*target) > 300 {
		*target = (*target)[:300]
	}
}

// appendAction records a user action once in the human-oriented timeline and
// once in the technical log.
func (c *clientApp) appendAction(line string) {
	c.appendActivity(line)
	c.appendLog(line)
}

func (c *clientApp) appendLog(line string) {
	fyne.Do(func() {
		entry := diagnostics.Entry{
			Timestamp: time.Now(), Level: "INFO", Action: "UI", Path: "-", Detail: line,
		}
		c.logEntries = append([]diagnostics.Entry{entry}, c.logEntries...)
		if len(c.logEntries) > 3000 {
			c.logEntries = c.logEntries[:3000]
		}
		c.prependLine(&c.logLines, line)
		c.scheduleLogViewRefresh()
		if c.eventLabel != nil {
			c.eventLabel.SetText(line)
		}
	})
}

// reloadLog replaces the in-memory rows with the persisted events written by
// the shared diagnostics logger, newest first.
func (c *clientApp) reloadLog() {
	if c.logger == nil {
		return
	}
	entries, err := c.logger.Recent(3000)
	if err != nil {
		c.appendAction(fmt.Sprintf("%s: %v", tr("ui.log.reload_failed", nil), err))
		return
	}
	reversed := make([]diagnostics.Entry, 0, len(entries))
	for index := len(entries) - 1; index >= 0; index-- {
		reversed = append(reversed, entries[index])
	}
	fyne.Do(func() {
		c.logEntries = reversed
		c.refreshLogView()
	})
}

// refreshLogView applies the search box to the technical entries and redraws
// the timeline. Technical rows are the only ones filtered here: the other
// filters pick their rows from the same search text in buildActivityRows.
func (c *clientApp) refreshLogView() {
	c.logFiltered = c.logSearchFilter()
	c.refreshActivity()
}

// scheduleLogViewRefresh coalesces bursts of log appends into one view
// rebuild per 250 ms (same pattern as the transfer progress and tray
// refreshes). Must be called on the UI thread (inside fyne.Do), like
// appendLog's closure.
func (c *clientApp) scheduleLogViewRefresh() {
	if c.logRefreshPending {
		return
	}
	c.logRefreshPending = true
	time.AfterFunc(250*time.Millisecond, func() {
		fyne.Do(func() {
			c.logRefreshPending = false
			c.refreshLogView()
		})
	})
}

func shortHint(text string) string {
	if len(text) <= 64 {
		return text
	}
	cut := text[:64]
	if index := strings.LastIndex(cut, " "); index > 32 {
		cut = cut[:index]
	}
	return cut + "…"
}

func (c *clientApp) consumeEvents() {
	for event := range c.runner.Events() {
		switch event.Kind {
		case "sync":
			reason := strings.TrimSpace(event.Message)
			if reason == "" {
				reason = tr("assurance.all_synced", nil)
			}
			// Only a pass that moved something is an entry on the timeline: a
			// watcher pass every second would otherwise repeat the same
			// "0 uploads, 0 downloads" line forever. The status still updates.
			if event.Counts.Uploads+event.Counts.Downloads+event.Counts.Deletes+event.Counts.Conflicts > 0 {
				c.appendSync(reason)
				c.appendLog(reason)
			}
			// The status and the heavy refreshes wait for the hold; if another
			// pass starts meanwhile they never run for this one.
			c.holdOK(func() {
				c.applyStatus(statusOK, reason)
				fyne.Do(c.refreshHeld)
				c.refreshConflicts()
				c.refreshHistory()
				c.refreshStats()
			})
		case "status":
			c.cancelOK()
			c.applyStatus(statusProgress, tr("status.sync_requested", nil))
			message := tr("status.sync_state_active", map[string]any{
				"direction": tr("ui.direction.sync", nil),
			})
			c.appendLog(message)
		case "busy":
			c.cancelOK()
			c.applyStatus(statusProgress, tr("ui.status.nas_busy", nil))
			c.appendLog(event.Message)
		case "blocked":
			c.cancelOK()
			message := event.Message
			if held := len(engine.PendingDeletes.Paths()); held > 0 {
				message = lt(
					fmt.Sprintf("Ho trattenuto %s cancellazioni: serve una tua scelta. Tutto il resto continua a sincronizzarsi.", formatCount(held)),
					fmt.Sprintf("I held back %s deletions: I need your decision. Everything else keeps syncing.", formatCount(held)))
			}
			c.applyStatus(statusBlocked, message)
			c.appendProblem(message)
			c.appendLog(message)
			fyne.Do(c.refreshHeld)
		case "notify":
			// The master switch silences every desktop popup; the timeline row
			// from the sync event is still there.
			if !c.desktopNotificationsEnabled() {
				break
			}
			// The digest is only the desktop popup: the same summary is already
			// one row in the timeline (from the sync event), not a second one.
			// Several syncs can finish within seconds (realtime watcher, chunked
			// deletions). Group their desktop notifications into one digest.
			if c.syncNotify == nil {
				c.syncNotify = newSyncNotifier(c.sendSyncNotification)
			}
			c.syncNotify.add(event.Counts)
		case "error":
			c.cancelOK()
			level := statusAttention
			if looksOffline(event.Message) {
				level = statusOffline
			}
			friendly := humanError(event.Message)
			c.applyStatus(level, friendly)
			c.appendProblem(friendly)
		default:
			c.appendLog(event.Message)
		}
	}
}

// ---------------------------------------------------------------------------
// Data refresh
// ---------------------------------------------------------------------------

func (c *clientApp) refreshStats() {
	tracked := c.store.EntryCount(c.cfg.LocalRepositoryID())
	undo := c.store.UndoCount(c.cfg.LocalRepositoryID(), 24)
	audit := lt("Mai eseguito", "Never run")
	if reports := integrity.Load(); len(reports) > 0 {
		last := reports[len(reports)-1]
		audit = formatCount(len(last.Differences))
	}
	conflictCount := len(c.confGroups)
	fyne.Do(func() {
		if c.statTracked != nil {
			c.statTracked.SetText(formatCount(tracked))
		}
		if c.statConflicts != nil {
			c.statConflicts.SetText(formatCount(conflictCount))
		}
		if c.statUndo != nil {
			c.statUndo.SetText(formatCount(undo))
		}
		if c.statAudit != nil {
			c.statAudit.SetText(audit)
		}
		c.refreshHomeSummary()
		c.refreshDifferences()
	})
}

func (c *clientApp) refreshConflicts() {
	// Conflict copies inside excluded trees (.git, node_modules, user
	// exclude_patterns, selective folders) are not synced and cannot be
	// resolved by the engine: reporting them left a permanent badge with no
	// actionable files.
	groups, err := conflicts.Scan(c.cfg.LocalRoot(), func(rel string) bool {
		return integrity.IsExcludedBy(c.cfg, rel)
	})
	if err != nil {
		return
	}
	fyne.Do(func() {
		previous := len(c.confGroups)
		c.confGroups = groups
		if len(groups) > previous {
			c.notify(fmt.Sprintf("conflicts:%d", len(groups)), tr("ui.notify.conflicts_title", nil),
				tr("ui.tray.conflicts", map[string]any{"count": len(groups)}), 10*time.Minute)
		}
		c.updateNavBadges()
		c.updateConflictBanner()
		c.refreshNeeds()
		c.refreshTray()
		copies := []string{}
		for _, group := range groups {
			copies = append(copies, group.Candidates...)
		}
		c.markConflictCopies(copies)
		found := false
		for _, group := range groups {
			if group.Original == c.selectedGroup {
				found = true
				break
			}
		}
		if !found {
			c.selectedGroup = ""
			c.selectedConflict = ""
			c.confChoices = nil
		}
		c.updateConflictSelection()
		if c.confList != nil {
			c.confList.Refresh()
		}
		if c.confChoiceList != nil {
			c.confChoiceList.Refresh()
		}
		c.refreshStats()
	})
}

func (c *clientApp) refreshHistory() {
	versions, err := history.List()
	if err != nil {
		return
	}
	deleted := make(map[string]bool, len(versions))
	root := c.cfg.LocalRoot()
	for _, version := range versions {
		if _, known := deleted[version.Original]; known {
			continue
		}
		_, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(version.Original)))
		deleted[version.Original] = os.IsNotExist(statErr)
	}
	fyne.Do(func() {
		c.versionDeleted = deleted
		c.versions = versions
		if c.selectedVersion != "" {
			if _, ok := c.historyVersion(c.selectedVersion); !ok {
				c.selectedVersion = ""
			}
		}
		c.updateHistorySelection()
		if c.histList != nil {
			c.histList.Refresh()
		}
	})
}

func (c *clientApp) refreshBrowse() {
	c.browseGeneration++
	generation := c.browseGeneration
	path := c.browsePath
	loader := c.browseLoader
	if loader == nil {
		loader = c.client.BrowseList
	}
	c.browseLoading = true
	c.browseEntries = nil
	c.selectedBrowse = ""
	c.updateBreadcrumbs()
	c.updateBrowseSelection()
	if c.browseList != nil {
		c.browseList.UnselectAll()
		c.browseList.Refresh()
	}
	go func() {
		entries, err := loader(path)
		fyne.Do(func() {
			if generation != c.browseGeneration {
				return // risposta di una cartella che l'utente ha gia' lasciato
			}
			c.browseLoading = false
			if err != nil {
				c.appendLog(fmt.Sprintf("%s: %s", tr("browse.nas_unreachable_title", nil), err))
				c.updateBrowseSelection()
				return
			}
			c.browseEntries = sortBrowse(entries, c.cfg.String("browse_sort"))
			c.updateBreadcrumbs()
			c.updateBrowseSelection()
			if c.browseList != nil {
				c.browseList.Refresh()
			}
			c.applyPendingReveal()
		})
	}()
}

func (c *clientApp) refreshSelective() {
	dirs := selective.ListDirectories(c.cfg.LocalRoot(), 1000)
	fyne.Do(func() {
		c.selectiveDirs = dirs
		if c.selectiveList != nil {
			c.selectiveList.Refresh()
		}
	})
}

// mirrorStateShort is the compact state shown in the mirror row.
func mirrorStateShort(entry mirror.Mirror) string {
	switch {
	case !entry.Enabled:
		return tr("mirrors.state_disabled", nil)
	case strings.TrimSpace(entry.Error) != "":
		return tr("mirrors.state_error", nil)
	case entry.LastSync <= 0:
		return tr("mirrors.last_sync_never", nil)
	default:
		return tr("mirrors.last_sync", map[string]any{
			"when": relativeTime(time.Unix(int64(entry.LastSync), 0), time.Now()),
		})
	}
}

// refreshMirrorLabel reads client.json off the UI thread and publishes the
// result there: the scheduled mirror pass writes last_sync/error, and the
// settings page used to show only "Attivo" forever.
func (c *clientApp) refreshMirrorLabel() {
	entries := mirror.Configured(c.cfg)
	lines := make([]string, 0, len(entries))
	for _, item := range entries {
		line := fmt.Sprintf("%s → %s · %s", item.Source, item.Dest, mirrorStateShort(item))
		if detail := strings.TrimSpace(item.Error); detail != "" {
			line += "\n    " + detail
		}
		lines = append(lines, line)
	}
	text := tr("mirrors.last_sync_never", nil)
	if len(lines) > 0 {
		text = strings.Join(lines, "\n")
	}
	fyne.Do(func() {
		c.mirrorEntries = entries
		if c.mirrorLabel != nil {
			c.mirrorLabel.SetText(text)
		}
		if c.mirrorList != nil {
			c.mirrorList.Refresh()
		}
		c.updateMirrorButtons()
	})
}

func (c *clientApp) updateMirrorButtons() {
	if c.mirrorRemoveBtn == nil || c.mirrorToggleBtn == nil {
		return
	}
	if c.selectedMirror < 0 || c.selectedMirror >= len(c.mirrorEntries) {
		c.mirrorRemoveBtn.Disable()
		c.mirrorToggleBtn.Disable()
		return
	}
	c.mirrorRemoveBtn.Enable()
	c.mirrorToggleBtn.Enable()
	label := tr("ui.mirror.disable", nil)
	if !c.mirrorEntries[c.selectedMirror].Enabled {
		label = tr("ui.mirror.enable", nil)
	}
	c.mirrorToggleBtn.SetText(label)
}

func (c *clientApp) refreshMonitor() {
	for {
		// Nobody is looking (window in the tray): do not query the NAS every
		// minute. The home card and the monitor refresh when it reopens.
		if c.windowVisible.Load() || c.window == nil {
			c.pollMetrics()
			c.refreshVirtualMountLabel()
		}
		seconds := c.cfg.Int("metrics_refresh_seconds")
		if seconds <= 0 {
			seconds = 30
		}
		time.Sleep(time.Duration(seconds) * time.Second)
	}
}

func (c *clientApp) pollMetrics() {
	values, err := c.client.Metrics()
	if err == nil {
		fyne.Do(func() { c.updateMetricsUI(values) })
	} else {
		fyne.Do(func() {
			if c.nasUpdatedLabel != nil {
				c.nasUpdatedLabel.SetText(tr("ui.nas.metrics_unavailable", nil))
			}
		})
	}
	devices, err := c.client.Devices()
	if err == nil {
		fyne.Do(func() {
			c.updateDevicesUI(devices)
			if c.devicesLabel != nil {
				c.devicesLabel.SetText(tr("ui.device.assign_note", nil))
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Actions
// ---------------------------------------------------------------------------

func (c *clientApp) onSync() {
	if c.ghost {
		return
	}
	c.applyStatus(statusProgress, tr("status.sync_requested", nil))
	c.appendLog(tr("status.sync_requested", nil))
	c.runner.SyncNow()
}

func (c *clientApp) onPause() {
	if c.ghost {
		return
	}
	paused := c.runner.IsPaused() || c.pausedForNow()
	if !paused {
		// Offer the same bounded pauses as the Python client instead of a
		// surprising indefinite pause on the first click.
		c.showPauseDialog()
		return
	}
	c.runner.SetPaused(false)
	_ = c.cfg.Set("paused", false, true)
	_ = c.cfg.Set("pause_until", nil, true)
	c.applyStatus(statusOK, tr("status.sync_state_ready", nil))
	fyne.Do(func() {
		if c.pauseBtn != nil {
			c.pauseBtn.SetText(labelPause(false))
		}
		if c.pauseBtnStatus != nil {
			c.pauseBtnStatus.SetText(labelPause(false))
		}
	})
	c.appendLog(tr("status.resume_btn", nil))
}

// pausedForNow reports a timed pause that has not expired yet.
func (c *clientApp) pausedForNow() bool {
	until, ok := c.cfg.Get("pause_until").(float64)
	if !ok {
		return false
	}
	return int64(until) > time.Now().Unix()
}

func (c *clientApp) onAudit() {
	if c.auditRunning {
		return
	}
	c.auditRunning = true
	if c.diffProgress != nil {
		c.diffProgress.SetText(tr("audit.running", nil))
		c.diffProgress.Show()
	}
	c.appendLog(tr("audit.running", nil))
	go func() {
		raw, err := c.client.ManifestExport("")
		if err != nil {
			c.appendLog(tr("audit.error", map[string]any{"detail": err.Error()}))
			fyne.Do(func() { c.finishAudit() })
			return
		}
		manifest, err := remote.ParseManifest(raw)
		if err != nil {
			c.appendLog(tr("audit.error", map[string]any{"detail": err.Error()}))
			fyne.Do(func() { c.finishAudit() })
			return
		}
		report := integrity.Run(c.cfg, manifest, version.AppVersion, func(done, total int) {
			fyne.Do(func() {
				if c.diffProgress != nil && c.auditRunning {
					c.diffProgress.SetText(tr("ui.differences.bulk_progress", map[string]any{
						"done": formatCount(done), "total": formatCount(total),
					}))
				}
			})
		})
		c.appendLog(fmt.Sprintf("%s — %d, %d", report.Status, report.FilesChecked, len(report.Differences)))
		fyne.Do(func() {
			// Ignore/verify decisions belong to one report only. A new audit
			// must show every difference again, even if the path is unchanged.
			c.ignoredDiffs = map[string]bool{}
			c.finishAudit()
			c.refreshStats()
		})
	}()
}

// finishAudit clears the running state whether the audit succeeded or not.
func (c *clientApp) finishAudit() {
	c.auditRunning = false
	if c.diffProgress != nil {
		c.diffProgress.Hide()
	}
}

func (c *clientApp) onPreview() {
	c.appendLog(tr("transfers.queue_scan_running", map[string]any{"seconds": 0}))
	go func() {
		raw, err := c.client.ManifestExport("")
		if err != nil {
			c.appendLog(tr("audit.error", map[string]any{"detail": err.Error()}))
			return
		}
		manifest, err := remote.ParseManifest(raw)
		if err != nil {
			c.appendLog(tr("audit.error", map[string]any{"detail": err.Error()}))
			return
		}
		report, err := engine.Preview(c.cfg, c.store, manifest)
		if err != nil {
			c.appendLog(tr("audit.error", map[string]any{"detail": err.Error()}))
			return
		}
		c.appendLog(report.Summary())
		fyne.Do(func() { c.showPreviewDialog(report) })
	}()
}

func (c *clientApp) onUndo() {
	c.appendAction(tr("ui.action.undo", nil))
	dialog.ShowConfirm(tr("ui.confirm.undo_title", nil), tr("ui.confirm.undo_body", nil), func(ok bool) {
		if !ok {
			c.appendAction(tr("ui.action.cancelled", nil))
			return
		}
		go func() {
			entries, err := c.store.RecentUndo(c.cfg.LocalRepositoryID(), 24, 500)
			if err != nil || len(entries) == 0 {
				c.appendLog(tr("status.last_problem_none", nil))
				return
			}
			requests := make([]remote.RestoreRequest, 0, len(entries))
			batchByPath := map[string]string{}
			for _, item := range entries {
				requests = append(requests, remote.RestoreRequest{Path: item.Path, VersionTS: item.VersionTS})
				batchByPath[item.Path] = item.BatchID
			}
			statuses, err := c.client.RestoreBatch(requests, c.store.DeviceID())
			if err != nil {
				c.appendLog(tr("history.restore_failed_title", nil) + ": " + err.Error())
				return
			}
			restored := 0
			for path, status := range statuses {
				if status == "RESTORED" {
					_ = c.store.MarkUndoApplied(c.cfg.LocalRepositoryID(), batchByPath[path], []string{path})
					restored++
				}
			}
			c.appendAction(tr("history.restore_all_done_body", map[string]any{"count": restored}))
			c.refreshStats()
		}()
	}, c.window)
}

func (c *clientApp) onResolveConflict() {
	if c.selectedConflict == "" {
		c.appendLog(tr("conflicts.copy_name_none", nil))
		return
	}
	chosen := c.selectedConflict
	c.appendAction(tr("ui.action.resolve", nil) + ": " + chosen)
	dialog.ShowConfirm(tr("conflicts.confirm_title", nil),
		fmt.Sprintf("%s: %s", tr("conflicts.keep_label", nil), chosen), func(ok bool) {
			if !ok {
				c.appendAction(tr("ui.action.cancelled", nil))
				return
			}
			go func() {
				for _, group := range c.confGroups {
					for _, candidate := range group.Candidates {
						if candidate != chosen {
							continue
						}
						if err := conflicts.Resolve(c.cfg.LocalRoot(), group, candidate); err != nil {
							c.appendLog(tr("conflicts.resolve_failed_title", nil) + ": " + err.Error())
						} else {
							c.appendLog(tr("conflicts.resolve_done_title", nil) + ": " + group.Original)
							c.selectedConflict = ""
							c.refreshConflicts()
						}
						return
					}
				}
			}()
		}, c.window)
}

func (c *clientApp) onBrowseUp() {
	parts := strings.Split(strings.Trim(c.browsePath, "/"), "/")
	parent := ""
	if len(parts) > 0 && parts[0] != "" {
		parent = strings.Join(parts[:len(parts)-1], "/")
	}
	c.browseTo(parent)
}

func (c *clientApp) onBrowseDelete() {
	if c.selectedBrowse == "" {
		c.appendLog(tr("ui.hint.select_first", nil))
		return
	}
	path := c.selectedBrowse
	if c.browsePath != "" {
		path = c.browsePath + "/" + path
	}
	c.appendAction(tr("browse.delete_btn", nil) + ": " + path)
	retention := tr("browse.retention_never", nil)
	if days := c.cfg.Int("retention_days_remote"); days > 0 {
		retention = tr("browse.retention_days", map[string]any{"days": days})
	}
	dialog.ShowConfirm(tr("browse.confirm_delete_title", nil),
		tr("browse.confirm_delete_body", map[string]any{"names": path, "retention": retention}), func(ok bool) {
			if !ok {
				c.appendAction(tr("ui.action.cancelled", nil))
				return
			}
			go func() {
				status, err := c.client.BrowseDelete(path, remote.RunTimestamp(), c.store.DeviceID())
				if err != nil {
					c.appendLog(tr("browse.delete_failed_title", nil) + ": " + err.Error())
					return
				}
				c.appendAction(tr("log.action.browse_delete", nil) + ": " + status)
				c.selectedBrowse = ""
				c.refreshBrowse()
			}()
		}, c.window)
}

func (c *clientApp) onBrowseRename() {
	if c.selectedBrowse == "" {
		c.appendLog(tr("ui.hint.select_first", nil))
		return
	}
	current := c.selectedBrowse
	c.appendAction(tr("browse.rename_btn", nil) + ": " + current)
	entry := widget.NewEntry()
	entry.SetText(current)
	content := container.NewVBox(
		widget.NewLabel(tr("browse.rename_prompt", map[string]any{"name": current})),
		entry,
		c.note(tr("browse.path_label", map[string]any{"path": valueOrDash(c.browsePath)})),
	)
	confirm := dialog.NewCustomConfirm(
		tr("browse.rename_btn", nil), tr("ui.action.save", nil), tr("ui.action.cancelled", nil),
		content, func(ok bool) {
			if !ok {
				c.appendAction(tr("ui.action.cancelled", nil))
				return
			}
			if strings.TrimSpace(entry.Text) == "" {
				c.appendLog(tr("browse.rename_invalid_name", nil))
				return
			}
			dst := strings.TrimSpace(entry.Text)
			if strings.Contains(dst, "/") {
				c.appendLog(tr("browse.rename_invalid_name", nil))
				return
			}
			src, target := current, dst
			if c.browsePath != "" {
				src = c.browsePath + "/" + src
				target = c.browsePath + "/" + dst
			}
			go func() {
				status, err := c.client.BrowseRename(src, target, remote.RunTimestamp(), c.store.DeviceID())
				if err != nil {
					c.appendLog(tr("browse.rename_failed_title", nil) + ": " + err.Error())
					return
				}
				c.appendLog(tr("log.action.browse_rename", nil) + ": " + status)
				c.refreshBrowse()
			}()
		}, c.window,
	)
	confirm.Resize(fyne.NewSize(480, 190))
	confirm.Show()
}

func (c *clientApp) onToggleSelective(id widget.ListItemID) {
	if int(id) >= len(c.selectiveDirs) {
		return
	}
	dir := c.selectiveDirs[id]
	excluded := []string{}
	for _, text := range selective.ExcludedPaths(c.cfg) {
		if text != dir {
			excluded = append(excluded, text)
		}
	}
	if !selective.Excluded(c.cfg, dir) {
		excluded = append(excluded, dir)
	}
	selective.SetExcluded(c.cfg, excluded)
	c.selectiveList.Refresh()
	c.appendLog(tr("settings.selective_btn", nil) + ": " + dir)
}

func (c *clientApp) onAddMirror() {
	c.appendAction(tr("ui.action.add_mirror", nil))
	source := widget.NewEntry()
	source.SetPlaceHolder(tr("ui.hint.mirror_source", nil))
	destination := widget.NewEntry()
	destination.SetPlaceHolder(tr("ui.hint.mirror_dest", nil))
	choose := plainButton(tr("mirrors.choose_folder", nil), theme.FolderOpenIcon(),
		tr("mirrors.source_tooltip", nil), widget.LowImportance, func() {
			dialog.NewFolderOpen(func(uri fyne.ListableURI, err error) {
				if err != nil || uri == nil {
					return
				}
				source.SetText(uri.Path())
			}, c.window).Show()
		}, c.setHint)
	content := container.NewVBox(
		widget.NewLabel(tr("ui.hint.mirror_source", nil)),
		container.NewBorder(nil, nil, nil, choose, source),
		widget.NewLabel(tr("ui.hint.mirror_dest", nil)), destination,
	)
	confirm := dialog.NewCustomConfirm(
		tr("ui.action.add_mirror", nil), tr("ui.action.save", nil), tr("ui.action.cancel_short", nil),
		content, func(ok bool) {
			if !ok {
				c.appendAction(tr("ui.action.cancelled", nil))
				return
			}
			src := strings.TrimSpace(source.Text)
			dst := strings.Trim(strings.TrimSpace(destination.Text), "/")
			if src == "" || dst == "" {
				c.appendLog(tr("ui.mirror.invalid", nil))
				return
			}
			// The engine validates again before every destructive pass; doing
			// it here too means the user sees the reason while adding it.
			if err := mirror.ValidateMirror(c.cfg, src, dst); err != nil {
				c.appendLog(tr("ui.mirror.invalid", nil) + ": " + err.Error())
				dialog.ShowError(err, c.window)
				return
			}
			values, _ := c.cfg.Get("mirrors").([]any)
			values = append(values, map[string]any{
				"source":  src,
				"dest":    dst,
				"enabled": true,
			})
			if !c.persistSetting("mirrors", values) {
				return
			}
			c.appendAction(tr("ui.mirror.added", map[string]any{
				"source": strings.TrimSpace(source.Text), "dest": strings.TrimSpace(destination.Text),
			}))
			c.refreshMirrorLabel()
		}, c.window,
	)
	confirm.Resize(fyne.NewSize(520, 220))
	confirm.Show()
}

func (c *clientApp) onRemoveMirror() {
	if c.selectedMirror < 0 || c.selectedMirror >= len(c.mirrorEntries) {
		c.appendLog(tr("ui.mirror.invalid", nil))
		return
	}
	entry := c.mirrorEntries[c.selectedMirror]
	dialog.ShowConfirm(tr("mirrors.remove_confirm_title", nil),
		tr("mirrors.remove_confirm_body", map[string]any{"source": entry.Source}),
		func(ok bool) {
			if !ok {
				c.appendAction(tr("ui.action.cancelled", nil))
				return
			}
			raw, _ := c.cfg.Get("mirrors").([]any)
			kept := make([]any, 0, len(raw))
			for _, item := range raw {
				values, _ := item.(map[string]any)
				if source, _ := values["source"].(string); source == entry.Source {
					continue
				}
				kept = append(kept, item)
			}
			if c.persistSetting("mirrors", kept) {
				c.selectedMirror = -1
				c.appendAction(tr("mirrors.remove_btn", nil) + ": " + entry.Source)
				c.refreshMirrorLabel()
			}
		}, c.window)
}

func (c *clientApp) onToggleMirror() {
	if c.selectedMirror < 0 || c.selectedMirror >= len(c.mirrorEntries) {
		c.appendLog(tr("ui.mirror.invalid", nil))
		return
	}
	entry := c.mirrorEntries[c.selectedMirror]
	raw, _ := c.cfg.Get("mirrors").([]any)
	updated := make([]any, 0, len(raw))
	for _, item := range raw {
		values, _ := item.(map[string]any)
		source, _ := values["source"].(string)
		if source == entry.Source {
			values["enabled"] = !entry.Enabled
		}
		updated = append(updated, item)
	}
	if c.persistSetting("mirrors", updated) {
		c.appendAction(fmt.Sprintf("%s: %s", tr("mirrors.col_enabled", nil), entry.Source))
		c.refreshMirrorLabel()
	}
}

func (c *clientApp) onMirrorSync() {
	c.appendLog(tr("mirrors.state_syncing", nil))
	go func() {
		count, err := mirror.SyncOnce(c.cfg, c.client)
		if err != nil {
			c.appendLog(tr("mirrors.error_title", nil) + ": " + err.Error())
			return
		}
		c.appendLog(tr("ui.log.mirror_done", map[string]any{"count": count}))
		// In virtual mode the mirror writes hardlinks into the backing tree;
		// the normal sync pass is what uploads the changes to the NAS.
		if c.cfg.Bool("virtual_files") {
			c.onSync()
		}
		c.refreshMirrorLabel()
	}()
}

func (c *clientApp) onCheckUpdate() { go c.checkClientUpdate(true) }

func (c *clientApp) onRestoreVersion() {
	if c.selectedVersion == "" {
		c.appendLog(tr("history.restore_failed_body", nil))
		return
	}
	chosen := c.selectedVersion
	target, ok := c.historyVersion(chosen)
	if !ok {
		c.appendLog(tr("history.restore_failed_body", nil))
		return
	}
	c.appendAction(tr("ui.action.restore", nil) + ": " + chosen)
	dialog.ShowConfirm(tr("history.confirm_restore_title", nil),
		tr("history.confirm_restore_body", map[string]any{
			"path": target.Original, "timestamp": target.Timestamp,
		}), func(ok bool) {
			if !ok {
				c.appendAction(tr("ui.action.cancelled", nil))
				return
			}
			go func() {
				if err := history.Restore(target, c.cfg.LocalRoot()); err != nil {
					c.appendLog(tr("history.restore_failed_title", nil) + ": " + err.Error())
				} else {
					c.appendLog(tr("history.restore_done_body", map[string]any{"path": target.Original}))
					c.selectedVersion = ""
					c.refreshHistory()
					fyne.Do(func() {
						done := dialog.NewConfirm(lt("File ripristinato", "File restored"),
							lt(target.Original+" è tornato nella tua cartella.", target.Original+" is back in your folder."),
							func(show bool) {
								if show {
									c.openContainingFolder(target.Original)
								}
							}, c.window)
						done.SetConfirmText(lt("Mostra cartella", "Show folder"))
						done.SetDismissText(lt("Chiudi", "Close"))
						done.Show()
					})
				}
			}()
		}, c.window)
}

func (c *clientApp) setLanguage(language string) {
	if i18n.Current() == language && c.cfg.String("language") == language {
		return
	}
	i18n.SetLanguage(language)
	c.cfg.Set("language", language, true)
	c.window.SetContent(c.buildRoot())
	c.showSection(c.active)
	c.appendLog(tr("settings.language_title", nil) + ": " + language)
}

func (c *clientApp) onConfirmDelete() {
	c.appendAction(tr("ui.action.confirm_delete", nil))
	dialog.ShowConfirm(tr("ui.confirm.mass_delete_title", nil), tr("ui.confirm.mass_delete_body", nil), func(ok bool) {
		if !ok {
			c.appendAction(tr("ui.action.cancelled", nil))
			return
		}
		until, err := deletesafety.Shared().Confirm(c.cfg)
		if err != nil {
			c.appendLog(tr("ui.confirm.mass_delete_failed", map[string]any{"detail": err.Error()}))
			return
		}
		c.appendAction(tr("ui.confirm.mass_delete_done", map[string]any{"time": time.Unix(int64(until), 0).Format("15:04:05")}))
		c.runner.SyncNowForce()
	}, c.window)
}

func (c *clientApp) onCancel() {
	c.appendAction(tr("ui.action.cancel", nil))
	c.runner.Cancel()
}

func (c *clientApp) onDownloadPath() {
	if c.downloadPathEntry == nil {
		return
	}
	relative := strings.Trim(strings.TrimSpace(c.downloadPathEntry.Text), "/")
	if relative == "" {
		c.appendLog(tr("ui.file.download_empty", nil))
		return
	}
	c.startDownload(relative)
}

func (c *clientApp) onBrowseDownload() {
	if c.selectedBrowse == "" {
		c.appendLog(tr("ui.hint.select_first", nil))
		return
	}
	c.startDownload(c.joinBrowsePath(c.selectedBrowse))
}

// onBrowseGo "mounts" another NAS folder in the browser: it only changes the
// root of the tree shown here, it never changes the sync configuration.
func (c *clientApp) onBrowseGo(text string) {
	path := strings.Trim(strings.TrimSpace(text), "/")
	if path == "" {
		c.browseTo("")
		return
	}
	c.browseTo(path)
}

func (c *clientApp) onBrowseUpload() {
	dlg := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil || reader == nil {
			return
		}
		local := reader.URI().Path()
		_ = reader.Close()
		c.uploadLocalFiles([]string{local})
	}, c.window)
	dlg.Show()
}

// uploadLocalFiles uploads one or more local files to the folder currently
// shown in the NAS browser. It is the single path used by the dialog and by
// drag and drop, so both behave the same.
func (c *clientApp) uploadLocalFiles(locals []string) {
	if len(locals) == 0 {
		return
	}
	if c.browseUploadBtn != nil {
		c.browseUploadBtn.Disable()
	}
	uploads := make([]transfer.LocalUpload, 0, len(locals))
	skipped := 0
	for _, local := range locals {
		info, err := os.Stat(local)
		if err != nil || !info.Mode().IsRegular() {
			skipped++
			continue
		}
		uploads = append(uploads, transfer.LocalUpload{
			Local: local, Remote: c.joinBrowsePath(filepath.Base(local)),
		})
	}
	if len(uploads) == 0 {
		if c.browseUploadBtn != nil {
			c.browseUploadBtn.Enable()
		}
		c.appendLog(tr("browse.upload_failed_title", nil) + ": " + tr("ui.browse.drop_invalid", nil))
		return
	}
	c.uploadBatch(uploads, skipped, nil)
}

// uploadPairs sends exactly the given local/remote pairs. Used by the
// difference dialog, where the remote path is known and must not depend on the
// folder currently shown in the browser.
func (c *clientApp) uploadPairs(uploads []transfer.LocalUpload) {
	c.uploadBatch(uploads, 0, nil)
}

// uploadBatch sends the files and calls onDone on the UI thread with the
// outcome: the bulk difference dialog uses it to retire the entries it fixed.
func (c *clientApp) uploadBatch(uploads []transfer.LocalUpload, skipped int, onDone func(bool)) {
	if len(uploads) == 0 {
		return
	}
	device := "ghost"
	if c.store != nil {
		device = c.store.DeviceID()
	}
	go func() {
		uploadErr := transfer.UploadLocalFiles(c.cfg, c.client, c.syncTransfers(), device, uploads)
		fyne.Do(func() {
			if c.browseUploadBtn != nil {
				c.browseUploadBtn.Enable()
			}
			if uploadErr != nil {
				c.appendLog(tr("browse.upload_failed_title", nil) + ": " + uploadErr.Error())
				c.showDownloadNotice(tr("browse.upload_failed_title", nil) + ": " + uploadErr.Error())
				dialog.ShowError(uploadErr, c.window)
				if onDone != nil {
					onDone(false)
				}
				return
			}
			done := lt("Caricato sul NAS: ", "Uploaded to the NAS: ") + uploads[0].Remote
			if len(uploads) > 1 {
				done = tr("ui.browse.uploaded", map[string]any{"count": formatCount(len(uploads))})
			}
			if skipped > 0 {
				done += " · " + tr("ui.browse.drop_skipped", map[string]any{"count": formatCount(skipped)})
			}
			c.appendAction(done)
			c.showDownloadNotice(done)
			c.refreshBrowse()
			if onDone != nil {
				onDone(true)
			}
		})
	}()
}

func (c *clientApp) startDownload(relative string) {
	if relative == "" {
		return
	}
	// A file that is already here with the same size and date would be copied
	// again for nothing: rsync's own quick check says it is up to date, and the
	// transfer used to finish with no visible effect at all (a 90 MB file whose
	// content was already identical looked like a dead button).
	if c.downloadAlreadyLocal(relative) {
		c.appendAction(tr("ui.file.download_already", map[string]any{"path": relative}))
		c.showDownloadNotice(tr("ui.file.download_already", map[string]any{"path": relative}))
		dialog.ShowInformation(tr("ui.file.download_already_title", nil),
			tr("ui.file.download_already_body", map[string]any{"path": relative}), c.window)
		return
	}
	c.downloadMu.Lock()
	if c.downloadBusy {
		busy := c.downloadPath
		c.downloadMu.Unlock()
		message := tr("ui.file.download_busy", map[string]any{"path": busy})
		c.appendLog(message)
		dialog.ShowInformation(tr("ui.action.download", nil), message, c.window)
		return
	}
	c.downloadBusy, c.downloadPath = true, relative
	c.downloadMu.Unlock()
	if c.browseDownloadBtn != nil {
		c.browseDownloadBtn.Disable()
	}
	c.appendAction(tr("ui.file.download_started", map[string]any{"path": relative}))
	c.showDownloadNotice(tr("ui.file.download_started", map[string]any{"path": relative}))
	go func() {
		// Walk directories in the client: the chunk backend cannot fetch a
		// folder in one verb, while rsync can. One helper covers both.
		if err := transfer.DownloadRemotePath(c.client, c.syncTransfers(), relative); err != nil {
			c.appendLog(tr("browse.download_failed_title", nil) + ": " + err.Error())
			fyne.Do(func() {
				c.finishDownload()
				c.showDownloadNotice(tr("browse.download_failed_title", nil) + ": " + err.Error())
				dialog.ShowError(fmt.Errorf("%s: %s", tr("browse.download_failed_title", nil), err), c.window)
			})
			return
		}
		done := tr("ui.file.download_done", map[string]any{"path": relative})
		c.appendAction(done)
		fyne.Do(func() {
			c.finishDownload()
			c.showDownloadNotice(done)
			c.refreshBrowse()
			c.refreshStats()
		})
	}()
}

// showDownloadNotice keeps the outcome of a manual download visible in the
// File tab, where the activity list is not on screen.
func (c *clientApp) showDownloadNotice(text string) {
	fyne.Do(func() {
		c.downloadNotice = text
		c.updateBrowseSelection()
	})
}

// finishDownload releases the "one download at a time" guard.
func (c *clientApp) finishDownload() {
	c.downloadMu.Lock()
	c.downloadBusy, c.downloadPath = false, ""
	c.downloadMu.Unlock()
	for _, btn := range []*tipButton{c.browseDownloadBtn, c.browsePinBtn, c.browseEvictBtn} {
		if btn != nil {
			if c.selectedBrowse == "" {
				btn.Disable()
			} else {
				btn.Enable()
			}
		}
	}
	c.drainPinQueue()
}

// browseEntryFor returns the listing entry of the folder being browsed, when
// the path belongs to it.
func (c *clientApp) browseEntryFor(relative string) (remote.BrowseEntry, bool) {
	dir, name := "", relative
	if index := strings.LastIndex(relative, "/"); index >= 0 {
		dir, name = relative[:index], relative[index+1:]
	}
	if dir != c.browsePath || name == "" {
		return remote.BrowseEntry{}, false
	}
	for _, entry := range c.browseEntries {
		if entry.Name == name && entry.Kind != "DIR" {
			return entry, true
		}
	}
	return remote.BrowseEntry{}, false
}

// downloadAlreadyLocal mirrors rsync's quick check (size and date): the local
// file is the same one the NAS has, so downloading it again would only cost
// bandwidth. A file changed locally no longer matches and is re-downloaded.
func (c *clientApp) downloadAlreadyLocal(relative string) bool {
	entry, ok := c.browseEntryFor(relative)
	if !ok {
		return false
	}
	local, err := paths.SafeDestination(c.cfg.LocalRoot(), relative)
	if err != nil {
		return false
	}
	stat, err := os.Stat(local)
	if err != nil || !stat.Mode().IsRegular() {
		return false
	}
	if stat.Size() != entry.Size {
		return false
	}
	return entry.MTime <= 0 || stat.ModTime().Unix() == entry.MTime
}

func (c *clientApp) onKeepBoth() {
	if c.selectedConflict == "" {
		c.appendLog(tr("ui.hint.select_first", nil))
		return
	}
	c.appendAction(tr("ui.action.keep_both", nil) + ": " + c.selectedConflict)
	go func() {
		for _, group := range c.confGroups {
			for _, candidate := range group.Candidates {
				if candidate != c.selectedConflict {
					continue
				}
				kept, err := conflicts.KeepBoth(c.cfg.LocalRoot(), group, candidate)
				if err != nil {
					c.appendLog(tr("ui.conflict.keep_both_failed", map[string]any{"detail": err.Error()}))
				} else {
					c.appendAction(tr("ui.conflict.keep_both_done", map[string]any{"path": kept}))
					c.selectedConflict = ""
					c.refreshConflicts()
				}
				return
			}
		}
	}()
}

func (c *clientApp) onRemoteRestore() {
	c.appendAction(tr("ui.action.remote_restore", nil))
	pathEntry := widget.NewEntry()
	pathEntry.SetPlaceHolder(tr("ui.history.remote_path_hint", nil))
	versionEntry := widget.NewEntry()
	versionEntry.SetPlaceHolder(tr("ui.history.remote_version_hint", nil))
	content := container.NewVBox(
		widget.NewLabel(tr("ui.history.remote_path", nil)), pathEntry,
		widget.NewLabel(tr("ui.history.remote_version", nil)), versionEntry,
		c.note(tr("ui.history.remote_warning", nil)),
	)
	confirm := dialog.NewCustomConfirm(
		tr("ui.action.remote_restore", nil), tr("ui.action.restore", nil), tr("ui.action.cancel_short", nil),
		content, func(ok bool) {
			if !ok {
				c.appendAction(tr("ui.action.cancelled", nil))
				return
			}
			path := strings.TrimSpace(pathEntry.Text)
			version := strings.TrimSpace(versionEntry.Text)
			if path == "" || version == "" {
				c.appendLog(tr("ui.history.remote_invalid", nil))
				return
			}
			go func() {
				status, err := c.client.RestoreVersion(path, version, c.store.DeviceID())
				if err != nil {
					c.appendLog(tr("ui.history.remote_failed", map[string]any{"detail": err.Error()}))
					return
				}
				c.appendAction(tr("ui.history.remote_done", map[string]any{"status": status}))
			}()
		}, c.window,
	)
	confirm.Resize(fyne.NewSize(520, 250))
	confirm.Show()
}

func (c *clientApp) onPrune() {
	c.appendAction(tr("ui.action.prune", nil))
	days := c.cfg.Int("retention_days_local")
	if days <= 0 {
		days = 30
	}
	count, size, older, err := history.Summary(days)
	if err != nil {
		c.appendLog(tr("ui.history.prune_failed", map[string]any{"detail": err.Error()}))
		return
	}
	if count == 0 {
		dialog.ShowInformation(lt("Storico vuoto", "History is empty"),
			lt("Non ci sono versioni nel cestino di questo PC: non c'è nulla da pulire.",
				"There are no versions in this PC's trash: nothing to clean."), c.window)
		return
	}
	oldChoice := lt(fmt.Sprintf("Solo le versioni più vecchie di %d giorni (%s)", days, formatCount(older)),
		fmt.Sprintf("Only versions older than %d days (%s)", days, formatCount(older)))
	allChoice := lt(fmt.Sprintf("Tutto lo storico (%s versioni, %s)", formatCount(count), humanBytes(size)),
		fmt.Sprintf("The whole history (%s versions, %s)", formatCount(count), humanBytes(size)))
	choice := widget.NewRadioGroup([]string{oldChoice, allChoice}, nil)
	choice.SetSelected(oldChoice)
	note := widget.NewLabel(lt("Sono le copie dei file sostituiti o eliminati, tenute su questo PC. I file attuali non vengono toccati.",
		"These are copies of replaced or deleted files kept on this PC. Current files are not touched."))
	note.Wrapping = fyne.TextWrapWord
	content := container.NewVBox(note, choice)
	dialog.ShowCustomConfirm(lt("Pulisci storico", "Clean history"), lt("Pulisci", "Clean"), lt("Annulla", "Cancel"), content, func(ok bool) {
		if !ok {
			c.appendAction(tr("ui.action.cancelled", nil))
			return
		}
		everything := choice.Selected == allChoice
		go func() {
			cutoff := time.Now().AddDate(0, 0, -days)
			if everything {
				cutoff = time.Now().Add(24 * time.Hour)
			}
			removed, freed, err := history.PruneBefore(cutoff)
			fyne.Do(func() {
				if err != nil {
					c.appendLog(tr("ui.history.prune_failed", map[string]any{"detail": err.Error()}))
					return
				}
				message := lt(fmt.Sprintf("Rimosse %s versioni, liberati %s.", formatCount(removed), humanBytes(freed)),
					fmt.Sprintf("Removed %s versions, freed %s.", formatCount(removed), humanBytes(freed)))
				if removed == 0 {
					message = lt(fmt.Sprintf("Nessuna versione è più vecchia di %d giorni: non c'era nulla da rimuovere. Puoi cambiare il periodo in Impostazioni › Avanzate, oppure scegliere «Tutto lo storico».", days),
						fmt.Sprintf("No version is older than %d days: nothing to remove. You can change the period in Settings › Advanced, or choose “The whole history”.", days))
				}
				c.appendAction(message)
				dialog.ShowInformation(lt("Pulisci storico", "Clean history"), message, c.window)
				go c.refreshHistory()
			})
		}()
	}, c.window)
}

func (c *clientApp) onAssignDevice() {
	if c.selectedDevice == "" {
		c.appendLog(tr("ui.hint.select_first", nil))
		return
	}
	name := widget.NewEntry()
	name.SetPlaceHolder(tr("ui.hint.device_name", nil))
	ip := widget.NewEntry()
	ip.SetPlaceHolder(tr("ui.hint.device_ip", nil))
	labels, _ := c.cfg.Get("device_labels").(map[string]any)
	if label, ok := labels[c.selectedDevice].(map[string]any); ok {
		name.SetText(strings.TrimSpace(fmt.Sprint(label["name"])))
		ip.SetText(strings.TrimSpace(fmt.Sprint(label["ip"])))
	}
	c.appendAction(tr("ui.action.assign_device", nil) + ": " + c.selectedDevice)
	content := container.NewVBox(
		widget.NewLabel(tr("ui.device.id", nil)+": "+c.selectedDevice),
		widget.NewLabel(tr("ui.hint.device_name", nil)), name,
		widget.NewLabel(tr("ui.hint.device_ip", nil)), ip,
	)
	confirm := dialog.NewCustomConfirm(
		tr("ui.action.assign_device", nil), tr("ui.action.save", nil), tr("ui.action.cancel_short", nil), content,
		func(ok bool) {
			if !ok {
				c.appendAction(tr("ui.action.cancelled", nil))
				return
			}
			if labels == nil {
				labels = map[string]any{}
			}
			labels[c.selectedDevice] = map[string]any{
				"name": strings.TrimSpace(name.Text),
				"ip":   strings.TrimSpace(ip.Text),
			}
			if !c.persistSetting("device_labels", labels) {
				return
			}
			c.appendAction(tr("ui.device.saved", map[string]any{"id": c.selectedDevice}))
			c.updateDevicesLabel()
			if c.deviceList != nil {
				c.deviceList.Refresh()
			}
		}, c.window,
	)
	confirm.Resize(fyne.NewSize(460, 240))
	confirm.Show()
}

func (c *clientApp) onServerCheck() {
	c.appendAction(tr("ui.action.server_check", nil))
	go func() {
		minimum := c.cfg.String("min_server_version")
		if minimum == "" {
			minimum = "3.16.0"
		}
		outdated, current, err := c.client.ServerOutdated(minimum)
		if err != nil {
			c.appendLog(tr("ui.server.check_failed", map[string]any{"detail": err.Error()}))
			return
		}
		if outdated {
			c.appendAction(tr("ui.server.outdated", map[string]any{"current": current, "minimum": minimum}))
		} else {
			c.appendAction(tr("ui.server.ok", map[string]any{"version": current}))
		}
		c.pollMetrics()
	}()
}

func (c *clientApp) onInstallUpdate() { go c.checkClientUpdate(true) }

func (c *clientApp) setTheme(value string) {
	if c.cfg.String("go_theme") == value && variantFrom(value) == c.uiTheme.variant {
		return
	}
	if !c.persistSetting("go_theme", value) {
		return
	}
	c.uiTheme = newNAStheme(variantFrom(value))
	c.fyneApp.Settings().SetTheme(c.uiTheme)
	reason := ""
	if c.bannerReason != nil {
		reason = c.bannerReason.Text
	}
	c.window.SetContent(c.buildRoot())
	c.showSection(c.active)
	c.applyStatusUI(c.level, reason)
	c.appendLog(tr("settings.theme_title", nil) + ": " + value)
}

// updateTrashUsage shows the NAS history size (recorded by the server at
// each maintenance pass, no tree walk) on the home NAS card.
func (c *clientApp) updateTrashUsage(values map[string]string) {
	if c.homeTrashLabel == nil {
		return
	}
	used, err := strconv.ParseInt(values["TRASH_USED_BYTES"], 10, 64)
	if err != nil {
		c.homeTrashLabel.Hide()
		return
	}
	text := tr("ui.home.trash", map[string]any{"size": humanBytes(used)})
	if limit, err := strconv.ParseInt(values["TRASH_MAX_MB"], 10, 64); err == nil && limit > 0 {
		text = tr("ui.home.trash_quota", map[string]any{"size": humanBytes(used), "limit": humanBytes(limit * 1048576)})
		if used >= limit*1048576*95/100 {
			text += " — " + tr("ui.home.trash_full", nil)
		}
	}
	c.homeTrashLabel.SetText(text)
	c.homeTrashLabel.Show()
}
