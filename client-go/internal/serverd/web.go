package serverd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The Status page polls /api/metrics every 15 s while visible. A full probe
// reads several /proc files, scans /proc/diskstats and forks df, so share one
// snapshot for a few seconds across all open tabs.
var webMetricsCache = struct {
	sync.Mutex
	at     map[string]time.Time
	values map[string]map[string]string
}{
	at:     map[string]time.Time{},
	values: map[string]map[string]string{},
}

func cachedWebMetrics(ctx *Context) map[string]string {
	key := ctx.StateDir
	webMetricsCache.Lock()
	defer webMetricsCache.Unlock()
	if value, ok := webMetricsCache.values[key]; ok && time.Since(webMetricsCache.at[key]) < 3*time.Second {
		return value
	}
	value := keyValues(ctx.metricsLines())
	webMetricsCache.values[key] = value
	webMetricsCache.at[key] = time.Now()
	return value
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(value)
}

func keyValues(lines []string) map[string]string {
	out := map[string]string{}
	for _, line := range lines {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			out[key] = value
		}
	}
	return out
}

func (c *Context) statusValues() map[string]string {
	p := c.paths()
	trashBytes, trashFiles, _ := "", "", ""
	if raw := readString(p.TrashUsage); raw != "" {
		fields := strings.Fields(raw)
		if len(fields) >= 3 {
			trashBytes, trashFiles = fields[0], fields[1]
		}
	}
	running := "false"
	if _, ok := c.daemonRunning(); ok {
		running = "true"
	}
	recoveryPending, recoveryErr := c.pendingRecovery()
	recoveryError := ""
	if recoveryErr != nil {
		recoveryError = recoveryErr.Error()
	}
	holder, _, leaseStale, leaseIdle := c.leaseState(time.Now())
	heartbeat := "false"
	if holder.LastActivity > 0 {
		heartbeat = "true"
	}
	return map[string]string{
		"VERSION":                version,
		"RUNNING":                running,
		"SHARE_ROOT":             c.ShareRoot,
		"REPOSITORY_ID":          repositoryID(c.ShareRoot),
		"RETENTION_DAYS":         value(c.Config, "RETENTION_DAYS", "30"),
		"TRASH_MAX_MB":           value(c.Config, "TRASH_MAX_MB", "0"),
		"TRASH_USED_BYTES":       trashBytes,
		"TRASH_FILES":            trashFiles,
		"CHECK_INTERVAL_MINUTES": value(c.Config, "CHECK_INTERVAL_MINUTES", "60"),
		"JOURNAL_BYTES":          strconv.FormatInt(fileSize(p.Journal), 10),
		"MANIFEST_BYTES":         strconv.FormatInt(fileSize(p.Manifest), 10),
		"RECOVERY_PENDING":       strconv.Itoa(recoveryPending),
		"RECOVERY_ERROR":         recoveryError,
		"LEASE_MAX_AGE_MINUTES":  value(c.Config, "SYNC_LOCK_MAX_AGE_MINUTES", "0"),
		"LEASE_IDLE_SECONDS":     strconv.FormatInt(int64(leaseIdle.Seconds()), 10),
		"LEASE_HEARTBEAT":        heartbeat,
		"LEASE_STALE":            strconv.FormatBool(leaseStale),
		"ACCESS_LOG_BYTES":       strconv.FormatInt(fileSize(filepath.Join(p.Dir, "access.log")), 10),
	}
}

// webHandler wires the web UI, the JSON API and the public share links behind
// the access log wrapper.
func (ctx *Context) webHandler() http.Handler {
	return ctx.withAccessLog(http.HandlerFunc(ctx.routeWeb))
}

func (ctx *Context) routeWeb(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	// Public share links: token/password based, never the admin session.
	if strings.HasPrefix(path, "/s/") {
		ctx.serveSharedFile(w, r, ctx.webRuntime().shareGuard)
		return
	}
	// Embedded app shell and static assets are public; the page shows the
	// in-page login screen when /api/session reports no session.
	if path == "/" {
		ctx.serveWebIndex(w, r)
		return
	}
	if strings.HasPrefix(path, "/assets/") {
		ctx.serveWebAsset(w, r)
		return
	}
	if !strings.HasPrefix(path, "/api/") {
		http.NotFound(w, r)
		return
	}
	switch path {
	case "/api/session":
		ctx.handleWebSession(w, r)
		return
	case "/api/login":
		ctx.handleWebLogin(w, r)
		return
	}
	if _, ok := ctx.authenticateWeb(w, r); !ok {
		return
	}
	switch path {
	case "/api/logout":
		ctx.handleWebLogout(w, r)
	case "/api/info":
		ctx.handleWebInfo(w, r)
	case "/api/browse":
		ctx.handleWebBrowse(w, r)
	case "/api/upload":
		ctx.handleWebUpload(w, r)
	case "/api/entry":
		ctx.handleWebEntry(w, r)
	case "/api/delete":
		ctx.handleWebDelete(w, r)
	case "/api/rename":
		ctx.handleWebRename(w, r)
	case "/api/mkdir":
		ctx.handleWebMkdir(w, r)
	case "/api/restore":
		ctx.handleWebRestore(w, r)
	case "/api/share":
		ctx.handleWebShare(w, r)
	case "/api/search":
		ctx.handleWebSearch(w, r)
	case "/api/versions":
		ctx.handleWebVersions(w, r)
	case "/api/download":
		ctx.handleWebDownload(w, r)
	case "/api/history":
		ctx.handleWebHistory(w, r)
	case "/api/recent":
		ctx.handleWebRecent(w, r)
	case "/api/status":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, "GET, HEAD")
			return
		}
		writeJSON(w, ctx.statusValues())
	case "/api/metrics":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, "GET, HEAD")
			return
		}
		writeJSON(w, cachedWebMetrics(ctx))
	case "/api/chunks":
		ctx.handleWebChunks(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (ctx *Context) handleWebInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	writeJSON(w, map[string]any{
		"version": version, "writable": ctx.webWritable(),
		"max_upload_bytes": ctx.webMaxUploadBytes(), "can_share": ctx.webWritable(),
	})
}

type webBrowseEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

const webBrowseMaxEntries = 5000

func (ctx *Context) handleWebBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	query := r.URL.Query()
	relative := query.Get("path")
	if relative != "" && !validRelative(relative) {
		http.Error(w, "percorso non valido", http.StatusBadRequest)
		return
	}
	sortKey := query.Get("sort")
	if sortKey == "" {
		sortKey = "name"
	}
	if sortKey != "name" && sortKey != "size" && sortKey != "mtime" {
		http.Error(w, "ordinamento non valido", http.StatusBadRequest)
		return
	}
	order := query.Get("order")
	if order == "" {
		order = "asc"
	}
	if order != "asc" && order != "desc" {
		http.Error(w, "ordinamento non valido", http.StatusBadRequest)
		return
	}
	target := ctx.ShareRoot
	if relative != "" {
		var err error
		target, err = resolveRelativeNoSymlinks(ctx.ShareRoot, relative)
		if errors.Is(err, errInvalidPath) {
			http.Error(w, "percorso non valido", http.StatusBadRequest)
			return
		}
		if err != nil {
			http.Error(w, "cartella non trovata", http.StatusNotFound)
			return
		}
	}
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		http.Error(w, "cartella non trovata", http.StatusNotFound)
		return
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		logWebError("browse", err)
		http.Error(w, "cartella non leggibile", http.StatusInternalServerError)
		return
	}
	items := make([]webBrowseEntry, 0, len(entries))
	truncated := false
	for _, entry := range entries {
		name := entry.Name()
		if internalNames[name] {
			continue
		}
		if len(items) >= webBrowseMaxEntries {
			truncated = true
			break
		}
		itemInfo, err := os.Lstat(filepath.Join(target, name))
		if err != nil {
			continue
		}
		if itemInfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		kind := ""
		size := int64(0)
		if itemInfo.IsDir() {
			kind = "DIR"
		} else if itemInfo.Mode().IsRegular() {
			kind = "FILE"
			size = itemInfo.Size()
		} else {
			continue
		}
		rel := name
		if relative != "" {
			rel = relative + "/" + name
		}
		items = append(items, webBrowseEntry{
			Name: name, Path: rel, Kind: kind, Size: size, MTime: itemInfo.ModTime().Unix(),
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if (a.Kind == "DIR") != (b.Kind == "DIR") {
			return a.Kind == "DIR"
		}
		cmp := 0
		switch sortKey {
		case "size":
			if a.Size < b.Size {
				cmp = -1
			} else if a.Size > b.Size {
				cmp = 1
			}
		case "mtime":
			if a.MTime < b.MTime {
				cmp = -1
			} else if a.MTime > b.MTime {
				cmp = 1
			}
		default:
			la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if la < lb {
				cmp = -1
			} else if la > lb {
				cmp = 1
			} else if a.Name < b.Name {
				cmp = -1
			} else if a.Name > b.Name {
				cmp = 1
			}
		}
		if cmp == 0 {
			cmp = strings.Compare(a.Name, b.Name)
		}
		if order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})
	writeJSON(w, map[string]any{"path": relative, "entries": items, "truncated": truncated})
}

// validWebDownloadPath allows normal share-relative paths (no internal names)
// and version downloads under .sync-trash/ whose remaining components are
// themselves valid (so .sync-trash/.nasbox-root/... is still rejected).
func validWebDownloadPath(relative string) bool {
	if relative == "" || filepath.IsAbs(relative) || strings.Contains(relative, "\\") {
		return false
	}
	if strings.HasPrefix(relative, ".sync-trash/") {
		return validRelative(strings.TrimPrefix(relative, ".sync-trash/"))
	}
	return validRelative(relative)
}

func (ctx *Context) handleWebDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	relative := r.URL.Query().Get("path")
	if !validWebDownloadPath(relative) {
		http.Error(w, "percorso non valido", http.StatusBadRequest)
		return
	}
	full, err := resolveRelativeNoSymlinks(ctx.ShareRoot, relative)
	if errors.Is(err, errInvalidPath) {
		http.Error(w, "percorso non valido", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "file non trovato", http.StatusNotFound)
		return
	}
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		http.Error(w, "file non trovato", http.StatusNotFound)
		return
	}
	setDownloadHeaders(w, filepath.Base(full), r.URL.Query().Get("inline") == "1")
	http.ServeFile(w, r, full)
}

// --- deleted/history ------------------------------------------------------

type webHistoryRow struct {
	Original string `json:"original"`
	Suffix   string `json:"suffix"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	MTime    int64  `json:"mtime"`
}

const (
	webHistoryDefaultLimit = 100
	webHistoryMaxLimit     = 500
	webHistoryScanMax      = 20000
	webHistoryScanBudget   = 2 * time.Second
)

func (ctx *Context) handleWebHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	query := r.URL.Query()
	limit := webHistoryDefaultLimit
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			http.Error(w, "limit non valido", http.StatusBadRequest)
			return
		}
		if n > webHistoryMaxLimit {
			n = webHistoryMaxLimit
		}
		limit = n
	}
	offset := 0
	rawOffset := query.Get("offset")
	if rawOffset == "" {
		rawOffset = query.Get("index")
	}
	if rawOffset != "" {
		n, err := strconv.Atoi(rawOffset)
		if err != nil || n < 0 {
			http.Error(w, "offset non valido", http.StatusBadRequest)
			return
		}
		offset = n
	}
	var since int64
	if raw := query.Get("since"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			http.Error(w, "since non valido", http.StatusBadRequest)
			return
		}
		since = n
	}
	trash := filepath.Join(ctx.ShareRoot, ".sync-trash")
	rows := []webHistoryRow{}
	deadline := time.Now().Add(webHistoryScanBudget)
	_ = filepath.Walk(trash, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		if len(rows) >= webHistoryScanMax || time.Now().After(deadline) {
			return filepath.SkipAll
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		match := historySuffix.FindStringSubmatch(info.Name())
		if match == nil {
			return nil
		}
		if since > 0 && info.ModTime().Unix() < since {
			return nil
		}
		relative, err := filepath.Rel(trash, path)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(relative)
		// Never expose paths with internal components (or nested internal
		// directories) through the history API.
		if !validRelative(relSlash) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		suffix := match[1] + match[2]
		original := strings.TrimSuffix(relSlash, "-"+suffix)
		if !validRelative(original) {
			return nil
		}
		rows = append(rows, webHistoryRow{
			Original: original,
			Suffix:   suffix,
			Path:     relSlash,
			Size:     info.Size(),
			MTime:    info.ModTime().Unix(),
		})
		return nil
	})
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].MTime != rows[j].MTime {
			return rows[i].MTime > rows[j].MTime
		}
		return rows[i].Path < rows[j].Path
	})
	if offset >= len(rows) {
		writeJSON(w, []webHistoryRow{})
		return
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	writeJSON(w, rows[offset:end])
}

// --- recent ---------------------------------------------------------------

type recentEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

const (
	webRecentCacheTTL  = 45 * time.Second
	webRecentDefault   = 50
	webRecentMax       = 200
	webRecentScanMax   = 20000
	webRecentScanLimit = 2 * time.Second
)

func scanRecentFiles(root string, now time.Time) ([]recentEntry, bool) {
	entries := []recentEntry{}
	truncated := false
	deadline := now.Add(webRecentScanLimit)
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if entry != nil && entry.IsDir() {
				return nil
			}
			return nil
		}
		if path == root {
			return nil
		}
		name := entry.Name()
		if internalNames[name] {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if time.Now().After(deadline) || len(entries) >= webRecentScanMax {
			truncated = true
			return filepath.SkipAll
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		entries = append(entries, recentEntry{
			Name: name, Path: filepath.ToSlash(rel), Size: info.Size(), MTime: info.ModTime().Unix(),
		})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].MTime != entries[j].MTime {
			return entries[i].MTime > entries[j].MTime
		}
		return entries[i].Path < entries[j].Path
	})
	return entries, truncated
}

func (ctx *Context) handleWebRecent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	limit := webRecentDefault
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			http.Error(w, "limit non valido", http.StatusBadRequest)
			return
		}
		if n > webRecentMax {
			n = webRecentMax
		}
		limit = n
	}
	rt := ctx.webRuntime()
	now := time.Now()
	rt.recentMu.Lock()
	if rt.recentAt.IsZero() || now.Sub(rt.recentAt) >= webRecentCacheTTL {
		rt.recentMu.Unlock()
		entries, truncated := scanRecentFiles(ctx.ShareRoot, now)
		rt.recentMu.Lock()
		rt.recent = entries
		rt.recentAt = time.Now()
		rt.recentTruncated = truncated
	}
	entries := rt.recent
	out := entries
	if len(out) > limit {
		out = out[:limit]
	}
	result := make([]recentEntry, len(out))
	copy(result, out)
	rt.recentMu.Unlock()
	writeJSON(w, result)
}

func (ctx *Context) handleWebChunks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	store, err := ctx.chunkStore()
	if err != nil {
		logWebError("chunks store", err)
		http.Error(w, "store chunk non disponibile", http.StatusInternalServerError)
		return
	}
	objects, bytes, err := store.Stats()
	if err != nil {
		logWebError("chunks stats", err)
		http.Error(w, "statistiche dello store non disponibili", http.StatusInternalServerError)
		return
	}
	snapshots, err := store.ListSnapshots()
	if err != nil {
		logWebError("chunks snapshots", err)
		http.Error(w, "statistiche dello store non disponibili", http.StatusInternalServerError)
		return
	}
	limit := parseConfigInt(ctx.Config["CHUNK_MAX_MB"], 0) * 1024 * 1024
	usedPct := 0
	if limit > 0 {
		usedPct = int(bytes * 100 / limit)
	}
	writeJSON(w, map[string]any{
		"objects": objects, "bytes": bytes, "snapshots": len(snapshots), "chunk_size": ctx.ChunkSize(),
		"quota_bytes": limit, "used_percent": usedPct,
		"scrub_hour":         ctx.Config["CHUNK_SCRUB_HOUR"],
		"scrub_window_hours": ctx.Config["CHUNK_SCRUB_WINDOW_HOURS"],
	})
}

func isLoopbackAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func cmdWeb(ctx *Context, args []string) error {
	address := value(ctx.Config, "WEB_LISTEN", "127.0.0.1:8080")
	if len(args) > 0 && args[0] != "" {
		address = args[0]
	}
	if !isLoopbackAddress(address) && !ctx.webWritable() {
		return fmt.Errorf("la UI web non può ascoltare su %s senza password: imposta WEB_USER e WEB_PASSWORD in server.conf", address)
	}
	server := &http.Server{
		Addr: address, Handler: ctx.webHandler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: webUploadDeadline,
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 16 << 10,
	}
	cert, key := ctx.Config["WEB_TLS_CERT"], ctx.Config["WEB_TLS_KEY"]
	if (cert == "") != (key == "") {
		return fmt.Errorf("WEB_TLS_CERT e WEB_TLS_KEY devono essere configurate insieme")
	}
	if cert != "" && key != "" {
		fmt.Printf("NASBox web UI in ascolto su https://%s\n", address)
		return server.ListenAndServeTLS(cert, key)
	}
	fmt.Printf("NASBox web UI in ascolto su http://%s\n", address)
	return server.ListenAndServe()
}
