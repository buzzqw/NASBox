package ui

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func itoa(value int) string { return strconv.Itoa(value) }

// The hero keeps its geometry across status changes. Without a reserved width
// for the action button the text column grew when the button was hidden, the
// reason wrapped differently and the whole card jumped while syncing.
const (
	bannerActionWidth = 140
	bannerMinHeight   = 92
)

// plainTitle drops the leading emoji some status strings carry: the hero and
// the sidebar already show a coloured icon.
func plainTitle(text string) string {
	runes := []rune(strings.TrimSpace(text))
	start := 0
	for start < len(runes) && !unicode.IsLetter(runes[start]) && !unicode.IsDigit(runes[start]) {
		start++
	}
	return string(runes[start:])
}

// statusView is the home page. It answers, in this order: am I in sync? what
// is happening right now? what changed recently? is the NAS healthy?
func (c *clientApp) statusView() fyne.CanvasObject {
	c.pauseBtnStatus = plainButton(labelPause(c.runner.Paused()), theme.MediaPauseIcon(),
		tr("status.pause_tooltip", nil), widget.MediumImportance, c.onPause, c.setHint)
	c.detailsBtn = newHintButton(tr("ui.action.sync_short", nil), theme.ViewRefreshIcon(),
		tr("ui.action.details_hint", nil), widget.HighImportance, func() {
			if c.bannerGo != nil {
				c.bannerGo()
			}
		}, c.setHint)

	numberTracked, trackedTile := c.kpiTile(theme.DocumentIcon(), tr("assurance.stat_tracked", nil), tr("ui.tip.tracked", nil),
		func() { c.navigate(sectionFiles, filesTabBrowse) })
	numberConflicts, conflictsTile := c.kpiTile(theme.WarningIcon(), tr("assurance.stat_conflicts", nil), tr("ui.tip.conflicts", nil),
		func() { c.navigate(sectionFiles, filesTabConflicts) })
	numberUndo, undoTile := c.kpiTile(theme.ContentUndoIcon(), tr("ui.stat.undo", nil), tr("ui.tip.undo", nil),
		func() { c.navigate(sectionFiles, filesTabHistory) })
	numberAudit, auditTile := c.kpiTile(theme.ConfirmIcon(), tr("overview.stat_audit", nil), tr("ui.tip.audit", nil),
		func() { c.navigate(sectionFiles, filesTabDifferences) })
	c.statTracked, c.statConflicts, c.statUndo, c.statAudit = numberTracked, numberConflicts, numberUndo, numberAudit
	stats := container.NewGridWithColumns(4, trackedTile, conflictsTile, undoTile, auditTile)

	c.confirmDeleteBtn = plainButton(tr("ui.action.confirm_delete", nil), theme.ConfirmIcon(),
		tr("status.confirm_deletes_tooltip", nil), widget.DangerImportance, c.onConfirmDelete, c.setHint)
	c.confirmDeleteBtn.Hide()
	more := container.NewHBox(
		newHintButton(tr("ui.action.preview_short", nil), theme.VisibilityIcon(),
			tr("transfers.queue_note", nil), widget.LowImportance, c.onPreview, c.setHint),
		newHintButton(tr("ui.action.audit_short", nil), theme.ConfirmIcon(),
			tr("audit.run_now_tooltip", nil), widget.LowImportance, c.onAudit, c.setHint),
		newHintButton(tr("ui.action.undo_short", nil), theme.ContentUndoIcon(),
			tr("ui.action.undo_hint", nil), widget.LowImportance, c.onUndo, c.setHint),
		layout.NewSpacer(),
	)

	columns := container.NewGridWithColumns(2, c.buildRecentCard(), c.buildNASCard())
	toolsTitle := c.cardTitle(tr("ui.home.more_actions", nil))
	// Counters and technical tools are for people who want them: the simple
	// home is the state, what changed and the NAS space.
	c.advancedHome = []fyne.CanvasObject{stats, toolsTitle, more}
	c.homeBox = container.NewVBox(
		c.buildBanner(),
		c.buildNeedsCard(),
		c.buildHeldCards(),
		c.confirmDeleteBtn,
		c.buildTransferCard(),
		stats,
		columns,
		c.bandwidthRow(),
		c.buildHomeSummary(),
		c.buildHomeLinks(),
		toolsTitle,
		more,
	)
	c.refreshNeeds()
	return container.NewPadded(c.homeBox)
}

// buildBanner is the hero: a large semantic status icon, title, reason and the
// suggested next step with its action button.
func (c *clientApp) buildBanner() fyne.CanvasObject {
	c.bannerTitle = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	c.bannerTitle.SizeName = theme.SizeNameSubHeadingText
	c.bannerReason = widget.NewLabel("")
	c.bannerReason.Wrapping = fyne.TextWrapWord
	// No ellipsis: with a single line truncated the end of the longest reasons
	// (the ones that matter) disappeared, and the banner is the only place that
	// shows them.
	c.bannerReason.Truncation = fyne.TextTruncateClip
	c.bannerBG = canvas.NewRectangle(c.bannerTint(theme.ColorNamePrimary))
	c.bannerBG.CornerRadius = 14
	c.heroCircle = canvas.NewCircle(c.tint(theme.ColorNamePrimary))
	c.heroIcon = widget.NewIcon(theme.InfoIcon())
	hero := container.NewStack(
		container.NewGridWrap(fyne.NewSize(56, 56), c.heroCircle),
		container.NewCenter(container.NewGridWrap(fyne.NewSize(30, 30), c.heroIcon)),
	)
	// Only title and reason live in the hero: the "what to do now" sentence
	// repeated the button and its tooltip, and cost a whole line of height.
	// Spacers centre the text without shrinking a wrapping label to one word.
	// No height cap: a truncated reason loses the end of the messages that
	// matter ("ho trattenuto 2.034 cancellazioni..."), and there is no tooltip
	// to recover it. The minimum height above keeps the card stable.
	text := container.NewVBox(layout.NewSpacer(),
		container.NewVBox(c.bannerTitle, c.bannerReason),
		layout.NewSpacer())
	// Reserve the button slot even when the button is hidden: otherwise the
	// text column widens and rewraps, changing the card height on every pass.
	action := minWidth(container.NewVBox(layout.NewSpacer(), c.detailsBtn, c.pauseBtnStatus, layout.NewSpacer()), bannerActionWidth)
	body := container.NewBorder(nil, nil,
		container.NewPadded(container.NewCenter(hero)), container.NewPadded(action), text)
	// Tighter vertical padding: with Strumenti avanzati open the home page
	// must fit without scrolling on a 760 px high window.
	return minHeight(container.NewStack(c.bannerBG,
		container.New(layout.NewCustomPaddedLayout(10, 10, 16, 16), body)), bannerMinHeight)
}

// heroStyle maps a status level to its icon and semantic colour.
func heroStyle(level statusLevel) (fyne.Resource, fyne.ThemeColorName) {
	switch level {
	case statusOK:
		return theme.ConfirmIcon(), theme.ColorNameSuccess
	case statusProgress:
		return theme.ViewRefreshIcon(), theme.ColorNamePrimary
	case statusAttention, statusPaused:
		if level == statusPaused {
			return theme.MediaPauseIcon(), theme.ColorNameWarning
		}
		return theme.WarningIcon(), theme.ColorNameWarning
	case statusBlocked, statusOffline:
		return theme.ErrorIcon(), theme.ColorNameError
	default:
		return theme.InfoIcon(), theme.ColorNamePrimary
	}
}

// buildTransferCard shows the live rsync progress; hidden while idle.
func (c *clientApp) buildTransferCard() fyne.CanvasObject {
	c.homeTransfer = newTransferView()
	card := c.surface(c.homeTransfer.content, theme.ColorNamePrimary)
	c.transferCard = container.NewVBox(card)
	c.transferCard.Hide()
	return c.transferCard
}

// setTransferCardVisible shows or hides the live card and re-lays out the
// home page: a container does not resize a child that becomes visible.
func (c *clientApp) setTransferCardVisible(visible bool) {
	if c.transferCard == nil || c.transferCard.Visible() == visible {
		return
	}
	if visible {
		c.transferCard.Show()
	} else {
		c.transferCard.Hide()
	}
	if c.homeBox != nil {
		c.homeBox.Refresh()
	}
}

// kpiTile is a clickable KPI card: icon, big number, caption.
func (c *clientApp) kpiTile(icon fyne.Resource, caption, tip string, onTap func()) (*widget.Label, fyne.CanvasObject) {
	number := widget.NewLabelWithStyle("—", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	number.SizeName = theme.SizeNameSubHeadingText
	// A long value ("Nessun audit eseguito") must not widen the tile: four
	// tiles share one row and the page minimum is four times the widest.
	number.Truncation = fyne.TextTruncateEllipsis
	label := widget.NewLabel(caption)
	label.Importance = widget.LowImportance
	label.Truncation = fyne.TextTruncateEllipsis
	content := container.NewBorder(nil, nil, nil, widget.NewIcon(theme.NewPrimaryThemedResource(icon)),
		container.NewVBox(number, label))
	card := newTapCard(c, content, onTap)
	card.tip = tip
	return number, card
}

func (c *clientApp) cardTitle(text string) fyne.CanvasObject {
	label := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	return label
}

// buildRecentCard lists the latest files moved by NASBox, newest first.
func (c *clientApp) buildRecentCard() fyne.CanvasObject {
	c.recentBox = container.New(layout.NewCustomPaddedVBoxLayout(0))
	all := widget.NewButtonWithIcon(tr("ui.home.see_all", nil), theme.NavigateNextIcon(), func() {
		c.navigate(sectionActivity, activityTimeline)
	})
	all.Importance = widget.LowImportance
	c.renderRecent()
	return c.surface(container.NewBorder(
		container.NewBorder(nil, nil, c.cardTitle(tr("ui.home.recent_title", nil)), all),
		nil, nil, nil, c.recentBox,
	), "")
}

// buildNASCard summarises the NAS: host, disk usage, server and devices.
func (c *clientApp) buildNASCard() fyne.CanvasObject {
	c.homeNASLabel = widget.NewLabel(fmt.Sprintf("%s · %s", valueOrDash(c.cfg.String("nas_lan")),
		valueOrDash(c.cfg.String("remote_prefix"))))
	c.homeNASLabel.Wrapping = fyne.TextWrapWord
	c.homeDiskLabel = widget.NewLabel(tr("status.diagnostics_loading", nil))
	c.homeDiskLabel.Importance = widget.LowImportance
	c.homeDiskLabel.Wrapping = fyne.TextWrapWord
	c.homeDiskBar = widget.NewProgressBar()
	c.homeDiskBar.TextFormatter = func() string { return "" }
	// Reuses the metrics the NAS page already polls (every 30 s while the
	// window is visible): no extra SSH call, no extra load on the NAS.
	c.homeHealthLabel = widget.NewLabel(tr("status.diagnostics_loading", nil))
	c.homeHealthLabel.Importance = widget.LowImportance
	c.homeHealthLabel.Wrapping = fyne.TextWrapWord
	c.homeDevicesLabel = widget.NewLabel("")
	c.homeDevicesLabel.Importance = widget.LowImportance
	c.homeDevicesLabel.Wrapping = fyne.TextWrapWord
	c.homeTrashLabel = widget.NewLabel("")
	c.homeTrashLabel.Importance = widget.LowImportance
	// Wrap: this text grows ("... quota piena: ...") and two cards share a row,
	// so an unwrapped line doubled the minimum width of the whole page.
	c.homeTrashLabel.Wrapping = fyne.TextWrapWord
	c.homeTrashLabel.Hide()
	open := widget.NewButtonWithIcon(tr("ui.home.nas_details", nil), theme.NavigateNextIcon(), func() {
		c.navigate(sectionNAS, nasTabMonitor)
	})
	open.Importance = widget.LowImportance
	return c.surface(container.NewVBox(
		container.NewBorder(nil, nil, c.cardTitle(tr("ui.home.nas_title", nil)), open),
		c.homeNASLabel,
		c.homeDiskBar,
		c.homeDiskLabel,
		c.homeHealthLabel,
		c.homeDevicesLabel,
		c.homeTrashLabel,
	), "")
}

// buildHomeSummary uses the empty space of the simple home to show a compact
// seven-day balance, computed from the local events already in memory: no
// extra request to the NAS and no extra worker.
func (c *clientApp) buildHomeSummary() fyne.CanvasObject {
	titles := []string{
		tr("ui.home.summary_up", nil), tr("ui.home.summary_down", nil),
		tr("ui.home.summary_deleted", nil), tr("ui.home.summary_conflicts", nil),
	}
	tiles := make([]fyne.CanvasObject, 4)
	for index := range tiles {
		var label *widget.Label
		label, tiles[index] = c.statTile("0", titles[index])
		c.homeSummary[index] = label
	}
	return c.surface(container.NewVBox(
		container.NewVBox(
			widget.NewLabelWithStyle(tr("ui.home.summary_title", nil), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			c.note(tr("ui.home.summary_note", nil)),
		),
		container.NewGridWithColumns(4, tiles...),
	), "")
}

func (c *clientApp) refreshHomeSummary() {
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	var counts [4]int
	for _, item := range c.recent {
		if item.At.Before(cutoff) {
			continue
		}
		switch item.Kind {
		case "up":
			counts[0]++
		case "down":
			counts[1]++
		case "del":
			counts[2]++
		case "conflict":
			counts[3]++
		}
	}
	fyne.Do(func() {
		for index, label := range c.homeSummary {
			if label != nil {
				label.SetText(formatCount(counts[index]))
			}
		}
	})
}

func (c *clientApp) buildHomeLinks() fyne.CanvasObject {
	return container.NewHBox(
		widget.NewLabelWithStyle(tr("ui.home.quick_links", nil), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		newHintButton(tr("ui.link.github", nil), nil, tr("ui.link.github_hint", nil),
			widget.LowImportance, func() { c.openExternal(githubProjectURL) }, c.setHint),
		newHintButton("💛 "+tr("ui.action.donate", nil), nil, tr("ui.action.donate_hint", nil),
			widget.LowImportance, func() { c.openExternal(paypalDonateURL) }, c.setHint),
		newHintButton(tr("ui.link.manual", nil), nil, tr("ui.link.manual_hint", nil),
			widget.LowImportance, func() { c.openExternal(githubManualURL) }, c.setHint),
	)
}

// ---------------------------------------------------------------------------
// tapCard: a surface that behaves like a button (hover + tap).
// ---------------------------------------------------------------------------

type tapCard struct {
	widget.BaseWidget
	plain   bool // list row: no border, hover background only
	app     *clientApp
	content fyne.CanvasObject
	onTap   func()
	bg      *canvas.Rectangle
	hovered bool
	focused bool
	tip     string
}

// newTapRow is a borderless clickable list row.
func newTapRow(c *clientApp, content fyne.CanvasObject, onTap func()) *tapCard {
	t := newTapCard(c, content, onTap)
	t.plain = true
	t.bg.FillColor = colorTransparent
	t.bg.CornerRadius = 8
	return t
}

func newTapCard(c *clientApp, content fyne.CanvasObject, onTap func()) *tapCard {
	t := &tapCard{app: c, content: content, onTap: onTap}
	t.bg = canvas.NewRectangle(c.tint(colorNameSurface))
	t.bg.CornerRadius = 12
	t.bg.StrokeColor = c.tint(theme.ColorNameSeparator)
	t.ExtendBaseWidget(t)
	return t
}

func (t *tapCard) Tapped(*fyne.PointEvent) {
	if t.tip != "" {
		t.app.setHint("")
	}
	if t.onTap != nil {
		t.onTap()
	}
}
func (t *tapCard) MouseIn(event *desktop.MouseEvent) {
	t.hovered = true
	t.Refresh()
	if t.tip != "" {
		tipPointer = event.AbsolutePosition
		t.app.setHint(t.tip)
	}
}
func (t *tapCard) MouseMoved(event *desktop.MouseEvent) { tipPointer = event.AbsolutePosition }
func (t *tapCard) MouseOut() {
	t.hovered = false
	t.Refresh()
	if t.tip != "" {
		t.app.setHint("")
	}
}
func (t *tapCard) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (t *tapCard) FocusGained()   { t.focused = true; t.Refresh() }
func (t *tapCard) FocusLost()     { t.focused = false; t.Refresh() }
func (t *tapCard) TypedRune(rune) {}
func (t *tapCard) TypedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyReturn || event.Name == fyne.KeySpace {
		t.Tapped(&fyne.PointEvent{})
	}
}

func (t *tapCard) CreateRenderer() fyne.WidgetRenderer {
	// List rows (plain) carry no extra padding: the labels already have inner
	// padding, and doubling it spread the rows far apart.
	var padded fyne.CanvasObject = t.content
	if !t.plain {
		padded = container.NewPadded(t.content)
	}
	r := &tapCardRenderer{t: t, objects: []fyne.CanvasObject{t.bg, padded}, padded: padded}
	r.Layout(t.Size())
	return r
}

type tapCardRenderer struct {
	t       *tapCard
	objects []fyne.CanvasObject
	padded  fyne.CanvasObject
}

func (r *tapCardRenderer) Layout(size fyne.Size) {
	// A stroked, rounded rectangle smaller than its radius cannot be drawn
	// by the software painter (used for captures and tests).
	if r.t.plain || size.Width < 2*r.t.bg.CornerRadius+2 || size.Height < 2*r.t.bg.CornerRadius+2 {
		r.t.bg.StrokeWidth = 0
	} else {
		r.t.bg.StrokeWidth = 1
	}
	r.t.bg.Resize(size)
	r.padded.Resize(size)
}
func (r *tapCardRenderer) MinSize() fyne.Size           { return r.padded.MinSize() }
func (r *tapCardRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *tapCardRenderer) Destroy()                     {}
func (r *tapCardRenderer) Refresh() {
	r.Layout(r.t.Size())
	switch {
	case r.t.plain && r.t.hovered:
		r.t.bg.FillColor = r.t.app.tint(theme.ColorNameHover)
	case r.t.plain:
		r.t.bg.FillColor = colorTransparent
	case r.t.hovered:
		r.t.bg.StrokeColor = r.t.app.tint(theme.ColorNamePrimary)
	default:
		r.t.bg.StrokeColor = r.t.app.tint(theme.ColorNameSeparator)
	}
	if r.t.focused {
		r.t.bg.StrokeColor = r.t.app.tint(theme.ColorNameFocus)
		r.t.bg.StrokeWidth = 2
	}
	r.t.bg.Refresh()
	r.padded.Refresh()
}

// ---------------------------------------------------------------------------
// Relative time ("2 min fa") for recent items and the last sync.
// ---------------------------------------------------------------------------

func relativeTime(at time.Time, now time.Time) string {
	if at.IsZero() {
		return "—"
	}
	delta := now.Sub(at)
	switch {
	case delta < 45*time.Second:
		return tr("ui.time.now", nil)
	case delta < time.Hour:
		return tr("ui.time.minutes", map[string]any{"n": int(delta.Minutes() + 0.5)})
	case delta < 24*time.Hour && at.Day() == now.Day():
		return at.Format("15:04")
	case delta < 48*time.Hour:
		return tr("ui.time.yesterday", map[string]any{"time": at.Format("15:04")})
	default:
		return at.Format("02/01 15:04")
	}
}

func splitPath(relative string) (string, string) {
	dir, name := path.Split(relative)
	if dir == "" {
		return name, "NASBox"
	}
	return name, path.Clean(dir)
}
