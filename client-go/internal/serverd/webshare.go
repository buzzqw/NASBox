package serverd

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Link di condivisione: un file, una cartella consultabile o una cartella
// "solo invio" raggiungibili da chiunque abbia l'indirizzo, con scadenza e
// revoca. Il token è casuale (192 bit); l'elenco sta in
// state/share-links.json (0600). I file vengono sempre serviti come allegati e
// mai inline, per la stessa ragione per cui l'HTML dell'utente non viene mai
// mostrato dalla UI. Chi non conosce un token valido riceve 404 e, dopo troppi
// tentativi, 429.

const (
	shareTokenBytes         = 24
	shareMaxLinks           = 1000
	sharePasswordIterations = 120000
	sharePasswordSaltBytes  = 16
	sharePasswordKeyBytes   = 32
	sharePasswordMinRunes   = 4
	shareFlushInterval      = 5 * time.Second
	shareMaxListed          = 5000
	shareDailyMaxEntries    = 4096
)

// Share kinds. "" is the legacy file link (backward compatible).
const (
	shareKindFile   = "file"
	shareKindFolder = "folder"
	shareKindUpload = "upload"
)

type shareLink struct {
	Path      string `json:"path"`
	Kind      string `json:"kind,omitempty"`
	Created   int64  `json:"created"`
	Expires   int64  `json:"expires"` // 0 = mai
	Downloads int    `json:"downloads"`
	Uploads   int    `json:"uploads,omitempty"`
	// Optional password. Current format is versioned in PassHash
	// ("pbkdf2$iter$salt$hash"); legacy links store PassSalt + PassHash =
	// hex(sha256(salt+":"+password)) and keep working (transparently upgraded
	// on the next successful access).
	PassSalt string `json:"pass_salt,omitempty"`
	PassHash string `json:"pass_hash,omitempty"`
}

func (l shareLink) kind() string {
	if l.Kind == "" {
		return shareKindFile
	}
	return l.Kind
}

// legacySharePasswordHash reproduces the old salted SHA-256 format; it is kept
// only to verify existing links and migrate them to PBKDF2.
func legacySharePasswordHash(salt, password string) string {
	sum := sha256.Sum256([]byte(salt + ":" + password))
	return hex.EncodeToString(sum[:])
}

// hashSharePassword derives a PBKDF2-HMAC-SHA256 hash with a random 16-byte
// salt and returns "pbkdf2$<iterations>$<salt hex>$<hash hex>".
func hashSharePassword(password string) (string, error) {
	salt := make([]byte, sharePasswordSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, sharePasswordIterations, sharePasswordKeyBytes)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2$%d$%s$%s", sharePasswordIterations, hex.EncodeToString(salt), hex.EncodeToString(key)), nil
}

func verifySharePassword(storedHash, legacySalt, provided string) bool {
	if storedHash == "" {
		return true
	}
	if strings.HasPrefix(storedHash, "pbkdf2$") {
		parts := strings.Split(storedHash, "$")
		if len(parts) != 4 || parts[0] != "pbkdf2" {
			return false
		}
		iterations, err := strconv.Atoi(parts[1])
		if err != nil || iterations < 10000 || iterations > 2000000 {
			return false
		}
		salt, err := hex.DecodeString(parts[2])
		if err != nil || len(salt) < 8 || len(salt) > 64 {
			return false
		}
		want, err := hex.DecodeString(parts[3])
		if err != nil || len(want) != sharePasswordKeyBytes {
			return false
		}
		got, err := pbkdf2.Key(sha256.New, provided, salt, iterations, len(want))
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(want, got) == 1
	}
	// Legacy format: PassHash = hex(sha256(PassSalt+":"+password)).
	want, err := hex.DecodeString(storedHash)
	if err != nil || len(want) != sha256.Size {
		return false
	}
	sum := sha256.Sum256([]byte(legacySalt + ":" + provided))
	return subtle.ConstantTimeCompare(want, sum[:]) == 1
}

func (l shareLink) passwordOK(provided string) bool {
	return verifySharePassword(l.PassHash, l.PassSalt, provided)
}

func (l shareLink) legacyPassword() bool {
	return l.PassHash != "" && !strings.HasPrefix(l.PassHash, "pbkdf2$")
}

type shareStore struct {
	mu        sync.Mutex
	path      string
	links     map[string]shareLink
	dirty     bool
	lastFlush time.Time
	// daily deduplicates download counters: token -> (hashed requester IP -> UTC day).
	daily map[string]map[string]string
}

var shareStores sync.Map // StateDir -> *shareStore

var shareStoresLoadMu sync.Mutex

func (c *Context) shares() *shareStore {
	if existing, ok := shareStores.Load(c.StateDir); ok {
		return existing.(*shareStore)
	}
	shareStoresLoadMu.Lock()
	defer shareStoresLoadMu.Unlock()
	if existing, ok := shareStores.Load(c.StateDir); ok {
		return existing.(*shareStore)
	}
	store := &shareStore{
		path:  filepath.Join(c.StateDir, "share-links.json"),
		links: map[string]shareLink{},
		daily: map[string]map[string]string{},
	}
	if data, err := os.ReadFile(store.path); err == nil {
		links := map[string]shareLink{}
		if err := json.Unmarshal(data, &links); err != nil {
			// Never silently overwrite a corrupt list: keep a backup copy and
			// start with an empty store.
			logWebError("share-links.json corrotto", err)
			backup := fmt.Sprintf("%s.corrupt-%d", store.path, time.Now().UnixNano())
			if renameErr := os.Rename(store.path, backup); renameErr != nil {
				if writeErr := os.WriteFile(backup, data, 0o600); writeErr != nil {
					logWebError("backup share-links.json corrotto", writeErr)
				} else {
					_ = os.Remove(store.path)
				}
			}
			fmt.Fprintf(os.Stderr, "web: share-links.json corrotto salvato in %s\n", backup)
		} else {
			store.links = links
		}
	} else if !os.IsNotExist(err) {
		logWebError("lettura share-links.json", err)
	}
	actual, _ := shareStores.LoadOrStore(c.StateDir, store)
	return actual.(*shareStore)
}

// saveLocked writes the list atomically. Callers hold s.mu.
func (s *shareStore) saveLocked() error {
	data, err := json.MarshalIndent(s.links, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := syncFile(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := syncDir(filepath.Dir(s.path)); err != nil {
		return err
	}
	s.dirty = false
	s.lastFlush = time.Now()
	return nil
}

// flushLocked saves pending counter increments at most every
// shareFlushInterval unless force is set, avoiding an fsync per download.
func (s *shareStore) flushLocked(now time.Time, force bool) {
	if !s.dirty {
		return
	}
	if !force && !s.lastFlush.IsZero() && now.Sub(s.lastFlush) < shareFlushInterval {
		return
	}
	_ = s.saveLocked()
}

// flush persists pending counters immediately (used by tests).
func (s *shareStore) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushLocked(time.Now(), true)
}

func (s *shareStore) pruneLocked(now time.Time) bool {
	changed := false
	for token, link := range s.links {
		if link.Expires > 0 && link.Expires <= now.Unix() {
			delete(s.links, token)
			delete(s.daily, token)
			s.dirty = true
			changed = true
		}
	}
	return changed
}

func newShareToken() (string, error) {
	buf := make([]byte, shareTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

var errShareLimit = errors.New("troppi link attivi: revoca quelli che non servono")

func (s *shareStore) create(path string, days int, now time.Time) (string, shareLink, error) {
	return s.createWithOptions(path, days, shareKindFile, "", now)
}

func (s *shareStore) createWithOptions(path string, days int, kind, password string, now time.Time) (string, shareLink, error) {
	expiresAt := int64(0)
	if days > 0 {
		expiresAt = now.Add(time.Duration(days) * 24 * time.Hour).Unix()
	}
	return s.createWithExpiry(path, kind, password, expiresAt, now)
}

func (s *shareStore) createWithExpiry(path, kind, password string, expiresAt int64, now time.Time) (string, shareLink, error) {
	token, err := newShareToken()
	if err != nil {
		return "", shareLink{}, err
	}
	link := shareLink{Path: path, Kind: kind, Created: now.Unix(), Expires: expiresAt}
	if password != "" {
		hash, err := hashSharePassword(password)
		if err != nil {
			return "", shareLink{}, err
		}
		link.PassHash = hash
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.pruneLocked(now)
	if len(s.links) >= shareMaxLinks {
		return "", shareLink{}, errShareLimit
	}
	s.links[token] = link
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		delete(s.links, token)
		return "", shareLink{}, err
	}
	return token, link, nil
}

// peek returns a live link without counting anything (page views,
// folder listings and password prompts must not inflate the counters).
func (s *shareStore) peek(token string, now time.Time) (shareLink, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok := s.links[token]
	if !ok {
		return shareLink{}, false
	}
	if link.Expires > 0 && link.Expires <= now.Unix() {
		delete(s.links, token)
		delete(s.daily, token)
		s.dirty = true
		_ = s.saveLocked()
		return shareLink{}, false
	}
	s.flushLocked(now, false)
	return link, true
}

// lookup returns a live link and counts the download (legacy helper).
func (s *shareStore) lookup(token string, now time.Time) (shareLink, bool) {
	link, ok := s.peek(token, now)
	if !ok {
		return link, false
	}
	s.recordDownload(token)
	if again, ok := s.peek(token, now); ok {
		return again, true
	}
	return link, true
}

// recordDownload increments the counter in memory (debounced flush).
func (s *shareStore) recordDownload(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok := s.links[token]
	if !ok {
		return
	}
	link.Downloads++
	s.links[token] = link
	s.dirty = true
	s.flushLocked(time.Now(), false)
}

// recordDownloadOnce counts at most one full download per requester (hashed
// IP, kept only in memory) per link per UTC day. It reports whether the
// counter was incremented.
func (s *shareStore) recordDownloadOnce(token, ip string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok := s.links[token]
	if !ok {
		return false
	}
	for existingToken := range s.daily {
		if _, live := s.links[existingToken]; !live {
			delete(s.daily, existingToken)
		}
	}
	day := now.UTC().Format("2006-01-02")
	sum := sha256.Sum256([]byte(ip))
	key := hex.EncodeToString(sum[:8])
	seen := s.daily[token]
	if seen == nil {
		seen = map[string]string{}
		s.daily[token] = seen
	}
	if len(seen) > 512 {
		for k, d := range seen {
			if d != day {
				delete(seen, k)
			}
		}
	}
	if seen[key] == day {
		return false
	}
	if len(seen) >= shareDailyMaxEntries {
		// Hard cap: reset the approximate per-day window instead of growing
		// without bounds for one token/day.
		seen = map[string]string{}
		s.daily[token] = seen
	}
	seen[key] = day
	link.Downloads++
	s.links[token] = link
	s.dirty = true
	s.flushLocked(now, false)
	return true
}

func (s *shareStore) recordUpload(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok := s.links[token]
	if !ok {
		return
	}
	link.Uploads++
	s.links[token] = link
	s.dirty = true
	s.flushLocked(time.Now(), false)
}

// upgradePassword transparently migrates a legacy salted-SHA-256 hash to
// PBKDF2 after a successful password check.
func (s *shareStore) upgradePassword(token, password string) (shareLink, bool) {
	s.mu.Lock()
	link, ok := s.links[token]
	if !ok || !link.legacyPassword() || !link.passwordOK(password) {
		s.mu.Unlock()
		return link, false
	}
	oldHash := link.PassHash
	s.mu.Unlock()
	newHash, err := hashSharePassword(password)
	if err != nil {
		return link, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok = s.links[token]
	if !ok || link.PassHash != oldHash || !link.legacyPassword() {
		return link, false
	}
	link.PassHash = newHash
	link.PassSalt = ""
	s.links[token] = link
	s.dirty = true
	_ = s.saveLocked()
	return link, true
}

func (s *shareStore) revoke(token string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok := s.links[token]
	if !ok {
		return false, nil
	}
	daily := s.daily[token]
	delete(s.links, token)
	delete(s.daily, token)
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		s.links[token] = link
		if daily != nil {
			s.daily[token] = daily
		}
		return false, err
	}
	return true, nil
}

type shareView struct {
	Token       string `json:"token"`
	URL         string `json:"url"`
	Path        string `json:"path"`
	Kind        string `json:"kind"`
	HasPassword bool   `json:"has_password"`
	Created     int64  `json:"created"`
	Expires     int64  `json:"expires"`
	Downloads   int    `json:"downloads"`
	Uploads     int    `json:"uploads"`
}

func shareViewOf(token, base string, link shareLink) shareView {
	return shareView{
		Token: token, URL: base + "/s/" + token, Path: link.Path, Kind: link.kind(),
		HasPassword: link.PassHash != "", Created: link.Created, Expires: link.Expires,
		Downloads: link.Downloads, Uploads: link.Uploads,
	}
}

func (s *shareStore) list(now time.Time, base string) []shareView {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pruneLocked(now) {
		_ = s.saveLocked()
	} else {
		s.flushLocked(now, false)
	}
	views := make([]shareView, 0, len(s.links))
	for token, link := range s.links {
		views = append(views, shareViewOf(token, base, link))
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Created != views[j].Created {
			return views[i].Created > views[j].Created
		}
		return views[i].Token < views[j].Token
	})
	return views
}

// publicBase builds the address placed in links: a validated WEB_PUBLIC_URL
// when the UI sits behind a proxy or a name, otherwise the validated Host the
// request arrived at. Returns false when neither is usable.
func (c *Context) publicBase(r *http.Request) (string, bool) {
	if base, ok := c.webPublicURL(); ok {
		return base, true
	}
	scheme := c.requestScheme(r)
	host, ok := normalizeWebHost(r.Host, scheme)
	if !ok {
		return "", false
	}
	return scheme + "://" + host, true
}

// handleWebShare creates (POST) or revokes (DELETE) a link and lists them (GET).
// Auth and anti-CSRF are enforced by authenticateWeb; every branch still
// checks webWritable explicitly because link management requires a password.
func (c *Context) handleWebShare(w http.ResponseWriter, r *http.Request) {
	setWebSecurityHeaders(w)
	if !c.webWritable() {
		http.Error(w, "gestione link disponibile solo con WEB_PASSWORD", http.StatusForbidden)
		return
	}
	store := c.shares()
	switch r.Method {
	case http.MethodGet:
		if !c.webWritable() {
			http.Error(w, "elenco link disponibile solo con WEB_PASSWORD", http.StatusForbidden)
			return
		}
		base, ok := c.publicBase(r)
		if !ok {
			http.Error(w, "host non valido", http.StatusBadRequest)
			return
		}
		writeJSON(w, store.list(time.Now(), base))
	case http.MethodDelete:
		if !c.webWritable() {
			http.Error(w, "revoca link disabilitata: imposta WEB_PASSWORD in server.conf", http.StatusForbidden)
			return
		}
		ok, err := store.revoke(r.URL.Query().Get("token"))
		if err != nil {
			logWebError("revoca share", err)
			http.Error(w, "revoca non salvata", http.StatusInternalServerError)
			return
		}
		if !ok {
			http.Error(w, "link non trovato", http.StatusNotFound)
			return
		}
		writeJSON(w, map[string]bool{"revoked": true})
	case http.MethodPost:
		if !c.webWritable() {
			http.Error(w, "creazione link disabilitata: imposta WEB_PASSWORD in server.conf", http.StatusForbidden)
			return
		}
		c.handleWebShareCreate(w, r, store)
	default:
		methodNotAllowed(w, "GET, POST, DELETE")
	}
}

func (c *Context) handleWebShareCreate(w http.ResponseWriter, r *http.Request, store *shareStore) {
	query := r.URL.Query()
	relative := query.Get("path")
	if !validRelative(relative) {
		http.Error(w, "percorso non valido", http.StatusBadRequest)
		return
	}
	kind := query.Get("kind")
	if kind == "" {
		kind = shareKindFile
	}
	if kind != shareKindFile && kind != shareKindFolder && kind != shareKindUpload && kind != "auto" {
		http.Error(w, "tipo link non valido", http.StatusBadRequest)
		return
	}
	// Password only from the POST form body, never the query string
	// (URLs land in access logs and proxies).
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "richiesta non valida", http.StatusBadRequest)
		return
	}
	password := r.PostFormValue("password")
	if password != "" && len([]rune(password)) < sharePasswordMinRunes {
		http.Error(w, "password troppo corta (minimo 4 caratteri)", http.StatusBadRequest)
		return
	}
	full, err := resolveRelativeNoSymlinks(c.ShareRoot, relative)
	if err != nil {
		http.Error(w, "file non trovato", http.StatusNotFound)
		return
	}
	info, err := os.Lstat(full)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		http.Error(w, "file non trovato", http.StatusNotFound)
		return
	}
	if kind == "auto" {
		switch {
		case info.IsDir():
			kind = shareKindFolder
		case info.Mode().IsRegular():
			kind = shareKindFile
		default:
			http.Error(w, "tipo di elemento non supportato", http.StatusBadRequest)
			return
		}
	}
	switch kind {
	case shareKindFile:
		if !info.Mode().IsRegular() {
			http.Error(w, "si possono condividere solo file (usa kind=folder per le cartelle)", http.StatusBadRequest)
			return
		}
	case shareKindFolder, shareKindUpload:
		if !info.IsDir() {
			http.Error(w, "cartella non trovata", http.StatusBadRequest)
			return
		}
	}
	now := time.Now()
	expiresAt := int64(0)
	if raw := query.Get("expires_at"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= now.Unix() {
			http.Error(w, "scadenza non valida", http.StatusBadRequest)
			return
		}
		if parsed > now.Add(10*365*24*time.Hour).Unix() {
			http.Error(w, "scadenza troppo lontana", http.StatusBadRequest)
			return
		}
		expiresAt = parsed
	} else {
		days := 7
		switch query.Get("days") {
		case "1":
			days = 1
		case "7", "":
			days = 7
		case "30":
			days = 30
		case "0":
			days = 0
		default:
			http.Error(w, "scadenza non valida", http.StatusBadRequest)
			return
		}
		if days > 0 {
			expiresAt = now.Add(time.Duration(days) * 24 * time.Hour).Unix()
		}
	}
	base, baseOK := c.publicBase(r)
	if !baseOK {
		http.Error(w, "host non valido", http.StatusBadRequest)
		return
	}
	token, link, err := store.createWithExpiry(relative, kind, password, expiresAt, now)
	if err != nil {
		status := http.StatusInternalServerError
		message := "link non creato"
		if errors.Is(err, errShareLimit) {
			status = http.StatusConflict
			message = errShareLimit.Error()
		} else {
			logWebError("creazione share", err)
		}
		http.Error(w, message, status)
		return
	}
	writeJSON(w, shareViewOf(token, base, link))
}

// shareLinkID is the short, non-reversible identifier written to the
// download log (never the token itself).
func shareLinkID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])[:8]
}

var shareLogMu sync.Mutex

// logShareAccess appends one small audit line per served download/upload
// to state/share-downloads.log (rotated at 5 MiB). The mutex serializes
// rotation and append so concurrent downloads never rename the file mid-write.
func (c *Context) logShareAccess(token string, link shareLink, rel string, r *http.Request, size int64) {
	line := fmt.Sprintf("%d\t%s\t%s\t%s\t%s\t%d\n",
		time.Now().Unix(), shareLinkID(token), link.kind(), encodeField(rel), c.clientIP(r), size)
	path := filepath.Join(c.StateDir, "share-downloads.log")
	shareLogMu.Lock()
	defer shareLogMu.Unlock()
	if info, err := os.Stat(path); err == nil && info.Size() > 5*1024*1024 {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

// --- public share pages ---------------------------------------------------

func formatWebBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(n)
	unit := "B"
	for _, candidate := range units {
		if value < 1024 {
			break
		}
		value /= 1024
		unit = candidate
	}
	if value >= 10 {
		return fmt.Sprintf("%.0f %s", math.Round(value), unit)
	}
	return fmt.Sprintf("%.1f %s", value, unit)
}

func (c *Context) shareErrorPage(w http.ResponseWriter, r *http.Request, status int, title, message string) {
	content := `<section class="share-card center">` +
		`<div class="share-badge" aria-hidden="true">!</div>` +
		`<h1>` + html.EscapeString(title) + `</h1>` +
		`<p class="muted">` + html.EscapeString(message) + `</p></section>`
	writeWebHTML(w, r, status, sharePage(title, "share-page", content))
}

func shareMethodNotAllowed(w http.ResponseWriter, r *http.Request, allow string) {
	w.Header().Set("Allow", allow)
	content := `<section class="share-card center"><h1>Metodo non consentito</h1><p class="muted">Questa pagina non supporta il metodo richiesto.</p></section>`
	writeWebHTML(w, r, http.StatusMethodNotAllowed, sharePage("Metodo non consentito", "share-page", content))
}

// wantsShareHTML reports whether a browser navigation asked for a page rather
// than a direct download. Scripts/curl (no Accept) still get the file bytes.
func wantsShareHTML(r *http.Request) bool {
	if r.URL.Query().Get("download") == "1" {
		return false
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// serveSharedFile answers /s/<token> without admin credentials. Link kinds:
// file (landing page for browsers, direct download for scripts), folder
// (browse + download within) or upload (receive-only drop). An optional
// password gates every kind via HTTP Basic Auth ("NASBox Share" realm).
func (c *Context) serveSharedFile(w http.ResponseWriter, r *http.Request, guard *webGuard) {
	setWebSecurityHeaders(w)
	ip, now := c.clientIP(r), time.Now()
	if wait := guard.retryAfter(ip, now); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		c.shareErrorPage(w, r, http.StatusTooManyRequests, "Troppi tentativi", "Riprova più tardi.")
		return
	}
	token := strings.TrimPrefix(r.URL.Path, "/s/")
	link, ok := shareLink{}, false
	if len(token) >= 16 && len(token) <= 128 && !strings.ContainsAny(token, "/.") {
		link, ok = c.shares().peek(token, now)
	}
	if !ok {
		guard.fail(ip, now)
		c.shareErrorPage(w, r, http.StatusNotFound, "Link non disponibile", "Il link è scaduto, è stato revocato o non esiste.")
		return
	}
	if link.kind() == shareKindUpload {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
			shareMethodNotAllowed(w, r, "GET, HEAD, POST")
			return
		}
	} else if r.Method != http.MethodGet && r.Method != http.MethodHead {
		shareMethodNotAllowed(w, r, "GET, HEAD")
		return
	}
	if link.PassHash != "" {
		_, provided, hasAuth := r.BasicAuth()
		if !hasAuth || !link.passwordOK(provided) {
			guard.fail(ip, now)
			w.Header().Set("WWW-Authenticate", `Basic realm="NASBox Share", charset="UTF-8"`)
			c.shareErrorPage(w, r, http.StatusUnauthorized, "Accesso protetto", "Inserisci la password per continuare.")
			return
		}
		if link.legacyPassword() {
			if updated, ok := c.shares().upgradePassword(token, provided); ok {
				link = updated
			}
		}
	}
	if !validRelative(link.Path) {
		c.shareErrorPage(w, r, http.StatusNotFound, "Link non disponibile", "Il contenuto condiviso non è più disponibile.")
		return
	}
	switch link.kind() {
	case shareKindUpload:
		c.serveShareUpload(w, r, token, link)
	case shareKindFolder:
		c.serveShareFolder(w, r, token, link)
	default:
		full, err := resolveRelativeNoSymlinks(c.ShareRoot, link.Path)
		if err != nil {
			c.shareErrorPage(w, r, http.StatusNotFound, "File non disponibile", "Il file condiviso non è più presente.")
			return
		}
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			c.shareErrorPage(w, r, http.StatusNotFound, "File non disponibile", "Il file condiviso non è più presente.")
			return
		}
		if r.Method == http.MethodGet && wantsShareHTML(r) {
			c.serveShareFilePage(w, r, token, link, full, info.Size())
			return
		}
		c.serveShareFile(w, r, token, link, link.Path, full, info.Size())
	}
}

func (c *Context) serveShareFilePage(w http.ResponseWriter, r *http.Request, token string, link shareLink, full string, size int64) {
	name := filepath.Base(full)
	hint := ""
	if link.Expires > 0 {
		hint = `<p class="muted small">Link valido fino al ` + html.EscapeString(time.Unix(link.Expires, 0).Format("02/01/2006 15:04")) + `</p>`
	}
	content := `<section class="share-card center">` +
		`<div class="share-file-icon" aria-hidden="true">` + shareIconSVG(false) + `</div>` +
		`<h1 class="share-filename">` + html.EscapeString(name) + `</h1>` +
		`<p class="muted">` + html.EscapeString(formatWebBytes(size)) + `</p>` +
		`<a class="btn primary" href="?download=1" download>` + downloadIconSVG() + `Scarica file</a>` + hint +
		`</section>`
	writeWebHTML(w, r, http.StatusOK, sharePage(name, "share-page", content))
}

func downloadIconSVG() string {
	return `<svg class="btn-icon" viewBox="0 0 24 24" width="18" height="18" aria-hidden="true"><path fill="currentColor" d="M11 4h2v8.2l2.6-2.6 1.4 1.4-5 5-5-5 1.4-1.4L11 12.2V4zM5 18h14v2H5v-2z"/></svg>`
}

// serveShareFile serves one file as attachment, counting/logging only full
// GET downloads (HEAD and Range requests are not counted; counters are
// deduplicated per requester/day).
func (c *Context) serveShareFile(w http.ResponseWriter, r *http.Request, token string, link shareLink, rel, full string, size int64) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		shareMethodNotAllowed(w, r, "GET, HEAD")
		return
	}
	setDownloadHeaders(w, filepath.Base(full), false)
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method == http.MethodGet && r.Header.Get("Range") == "" {
		now := time.Now()
		c.shares().recordDownloadOnce(token, c.clientIP(r), now)
		c.logShareAccess(token, link, rel, r, size)
	}
	http.ServeFile(w, r, full)
}

// splitShareSubpath validates every component of ?p=: traversal, backslashes
// and internal names (.sync-trash, .nasbox-staging, .nasbox-root, ...) are
// rejected for root and nested subpaths alike.
func splitShareSubpath(sub string) ([]string, bool) {
	sub = strings.Trim(sub, "/")
	if sub == "" {
		return nil, true
	}
	parts := strings.Split(sub, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\\x00") || internalNames[part] {
			return nil, false
		}
	}
	return parts, true
}

func shareCrumbs(baseLabel string, parts []string) string {
	var b strings.Builder
	b.WriteString(`<nav class="share-crumbs" aria-label="Percorso">`)
	b.WriteString(`<a href="?">` + html.EscapeString(baseLabel) + `</a>`)
	for i, part := range parts {
		target := strings.Join(parts[:i+1], "/")
		b.WriteString(`<span class="crumb-sep" aria-hidden="true">/</span>`)
		b.WriteString(`<a href="?p=` + url.QueryEscape(target) + `">` + html.EscapeString(part) + `</a>`)
	}
	b.WriteString(`</nav>`)
	return b.String()
}

// serveShareFolder browses within the linked folder; file entries download
// through the same token. The requested subpath can never escape the linked
// folder (component-wise resolution) and internal NASBox directories are
// neither listed nor reachable.
func (c *Context) serveShareFolder(w http.ResponseWriter, r *http.Request, token string, link shareLink) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		shareMethodNotAllowed(w, r, "GET, HEAD")
		return
	}
	linkFull, err := resolveRelativeNoSymlinks(c.ShareRoot, link.Path)
	if err != nil {
		c.shareErrorPage(w, r, http.StatusNotFound, "Cartella non disponibile", "La cartella condivisa non è più presente.")
		return
	}
	if info, err := os.Lstat(linkFull); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		c.shareErrorPage(w, r, http.StatusNotFound, "Cartella non disponibile", "La cartella condivisa non è più presente.")
		return
	}
	parts, valid := splitShareSubpath(r.URL.Query().Get("p"))
	if !valid {
		c.shareErrorPage(w, r, http.StatusNotFound, "Percorso non disponibile", "L'elemento richiesto non esiste in questo link.")
		return
	}
	rel := link.Path
	if len(parts) > 0 {
		rel = link.Path + "/" + strings.Join(parts, "/")
	}
	if !validRelative(rel) {
		c.shareErrorPage(w, r, http.StatusNotFound, "Percorso non disponibile", "L'elemento richiesto non esiste in questo link.")
		return
	}
	full, err := resolveRelativeNoSymlinks(c.ShareRoot, rel)
	if err != nil {
		c.shareErrorPage(w, r, http.StatusNotFound, "Percorso non disponibile", "L'elemento richiesto non esiste in questo link.")
		return
	}
	if full != linkFull && !strings.HasPrefix(full, linkFull+string(os.PathSeparator)) {
		c.shareErrorPage(w, r, http.StatusNotFound, "Percorso non disponibile", "L'elemento richiesto non esiste in questo link.")
		return
	}
	info, err := os.Lstat(full)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		c.shareErrorPage(w, r, http.StatusNotFound, "Percorso non disponibile", "L'elemento richiesto non esiste in questo link.")
		return
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			c.shareErrorPage(w, r, http.StatusNotFound, "Percorso non disponibile", "L'elemento richiesto non esiste in questo link.")
			return
		}
		c.serveShareFile(w, r, token, link, rel, full, info.Size())
		return
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		c.shareErrorPage(w, r, http.StatusInternalServerError, "Elenco non disponibile", "Non è stato possibile leggere la cartella.")
		return
	}
	baseLabel := filepath.Base(linkFull)
	var b strings.Builder
	b.WriteString(`<section class="share-card">`)
	b.WriteString(`<header class="share-card-head"><h1>` + html.EscapeString(filepath.Base(full)) + `</h1>`)
	if len(parts) > 0 {
		parent := strings.Join(parts[:len(parts)-1], "/")
		href := "?"
		if parent != "" {
			href = "?p=" + url.QueryEscape(parent)
		}
		b.WriteString(`<a class="btn small" href="` + href + `">Cartella superiore</a>`)
	}
	b.WriteString(`</header>`)
	if len(parts) > 0 {
		b.WriteString(shareCrumbs(baseLabel, parts))
	}
	b.WriteString(`<ul class="share-list">`)
	count := 0
	truncated := false
	empty := true
	for _, entry := range entries {
		name := entry.Name()
		if internalNames[name] {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if count >= shareMaxListed {
			truncated = true
			break
		}
		entryInfo, err := entry.Info()
		if err != nil || entryInfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		childPath := name
		if len(parts) > 0 {
			childPath = strings.Join(parts, "/") + "/" + name
		}
		href := "?p=" + url.QueryEscape(childPath)
		if entryInfo.IsDir() {
			empty = false
			count++
			b.WriteString(`<li class="share-item"><a class="share-item-link" href="` + href + `">` + shareIconSVG(true) +
				`<span class="share-item-name">` + html.EscapeString(name) + `/</span></a></li>`)
		} else if entryInfo.Mode().IsRegular() {
			empty = false
			count++
			b.WriteString(`<li class="share-item"><a class="share-item-link" href="` + href + `">` + shareIconSVG(false) +
				`<span class="share-item-name">` + html.EscapeString(name) + `</span>` +
				`<span class="share-item-size">` + html.EscapeString(formatWebBytes(entryInfo.Size())) + `</span></a></li>`)
		}
	}
	if empty {
		b.WriteString(`</ul><p class="muted center share-empty">Cartella vuota.</p>`)
	} else {
		b.WriteString(`</ul>`)
	}
	if truncated {
		b.WriteString(`<p class="muted small">Elenco troncato: mostra solo i primi ` + strconv.Itoa(shareMaxListed) + ` elementi.</p>`)
	}
	b.WriteString(`</section>`)
	writeWebHTML(w, r, http.StatusOK, sharePage(baseLabel, "share-page", b.String()))
}

// serveShareUpload is the receive-only drop: GET shows a minimal form, POST
// ingests files into the linked folder through the same chunk pipeline as
// authenticated web uploads.
func (c *Context) serveShareUpload(w http.ResponseWriter, r *http.Request, token string, link shareLink) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		maxMB := c.webMaxUploadBytes() / (1024 * 1024)
		content := `<section class="share-card center">` +
			`<h1>Invia file</h1>` +
			`<p class="muted">I file verranno salvati nella cartella condivisa.</p>` +
			`<form class="share-form" method="post" enctype="multipart/form-data">` +
			`<label class="share-drop" for="shareFiles"><strong>Scegli i file</strong><span>puoi selezionarne più di uno</span></label>` +
			`<input id="shareFiles" class="visually-hidden" type="file" name="file" multiple required>` +
			`<button class="btn primary" type="submit">Invia</button>` +
			`<p class="muted small">Dimensione massima per file: ` + html.EscapeString(formatWebBytes(maxMB*1024*1024)) +
			` · massimo ` + strconv.Itoa(webMaxUploadFiles) + ` file per invio.</p>` +
			`</form></section>`
		writeWebHTML(w, r, http.StatusOK, sharePage("Invia file", "share-page", content))
		return
	}
	if r.Method != http.MethodPost {
		shareMethodNotAllowed(w, r, "GET, HEAD, POST")
		return
	}
	armWebUploadDeadline(w)
	// Optional Origin check for browser posts: a mismatched Origin is refused.
	if origin := r.Header.Get("Origin"); origin != "" && !c.sameOrigin(r) {
		c.shareErrorPage(w, r, http.StatusForbidden, "Richiesta non consentita", "Origine della richiesta non valida.")
		return
	}
	if !validRelative(link.Path) {
		c.shareErrorPage(w, r, http.StatusNotFound, "Cartella non disponibile", "La cartella condivisa non è più presente.")
		return
	}
	dirAbs, err := resolveRelativeNoSymlinks(c.ShareRoot, link.Path)
	if err != nil {
		c.shareErrorPage(w, r, http.StatusNotFound, "Cartella non disponibile", "La cartella condivisa non è più presente.")
		return
	}
	if info, err := os.Lstat(dirAbs); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		c.shareErrorPage(w, r, http.StatusNotFound, "Cartella non disponibile", "La cartella condivisa non è più presente.")
		return
	}
	release, ok := c.withShareUploadSlot(w, r)
	if !ok {
		return
	}
	defer release()
	maxBytes := c.webMaxUploadBytes()
	// One public upload request stages at most WEB_MAX_UPLOAD_MB in total.
	totalLimit := maxBytes
	if r.ContentLength > totalLimit {
		c.shareErrorPage(w, r, http.StatusRequestEntityTooLarge, "File troppo grande", "Hai superato il limite di dimensione.")
		return
	}
	store, err := c.chunkStore()
	if err != nil {
		logWebError("share upload: store", err)
		c.shareErrorPage(w, r, http.StatusInternalServerError, "Invio non disponibile", "Riprova più tardi.")
		return
	}
	quotaLimit := c.chunkQuotaLimitBytes()
	var quotaRemaining int64
	if quotaLimit > 0 {
		quotaRemaining, err = webChunkQuotaRemaining(store, quotaLimit)
		if err != nil {
			if errors.Is(err, errChunkQuotaExceeded) {
				c.shareErrorPage(w, r, http.StatusInsufficientStorage, "Spazio non disponibile", "Lo spazio di archiviazione è esaurito.")
			} else {
				logWebError("share upload: quota", err)
				c.shareErrorPage(w, r, http.StatusInternalServerError, "Invio non disponibile", "Riprova più tardi.")
			}
			return
		}
	}
	tmpDir := filepath.Join(c.StateDir, "chunks", "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		logWebError("share upload: tmp dir", err)
		c.shareErrorPage(w, r, http.StatusInternalServerError, "Invio non disponibile", "Riprova più tardi.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, totalLimit)
	reader, err := r.MultipartReader()
	if err != nil {
		c.shareErrorPage(w, r, http.StatusBadRequest, "Richiesta non valida", "Il modulo di invio non è valido.")
		return
	}
	files := []stagedUpload{}
	defer func() {
		for _, f := range files {
			_ = os.Remove(f.tmp)
		}
	}()
	buf := make([]byte, 32*1024)
	var stagedBytes int64
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			status := http.StatusBadRequest
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				status = http.StatusRequestEntityTooLarge
			}
			if status == http.StatusRequestEntityTooLarge {
				c.shareErrorPage(w, r, status, "File troppo grande", "Hai superato il limite di dimensione.")
			} else {
				c.shareErrorPage(w, r, status, "Invio interrotto", "Il caricamento non è andato a buon fine.")
			}
			return
		}
		if part.FileName() == "" {
			continue
		}
		name := cleanUploadName(part.FileName())
		if name == "" {
			c.shareErrorPage(w, r, http.StatusBadRequest, "Nome file non valido", "Uno dei file selezionati non è valido.")
			return
		}
		if len(files) >= webMaxUploadFiles {
			c.shareErrorPage(w, r, http.StatusBadRequest, "Troppi file", "Invia meno file per volta.")
			return
		}
		limitForPart := int64(maxBytes)
		if remainingTotal := totalLimit - stagedBytes; remainingTotal < limitForPart {
			limitForPart = remainingTotal
		}
		if quotaLimit > 0 {
			qrem := quotaRemaining - stagedBytes
			if qrem <= 0 {
				c.shareErrorPage(w, r, http.StatusInsufficientStorage, "Spazio non disponibile", "Lo spazio di archiviazione è esaurito.")
				return
			}
			if qrem < limitForPart {
				limitForPart = qrem
			}
		}
		if limitForPart <= 0 {
			c.shareErrorPage(w, r, http.StatusRequestEntityTooLarge, "File troppo grande", "Hai superato il limite di dimensione.")
			return
		}
		tmp, err := os.CreateTemp(tmpDir, "share-upload-*")
		if err != nil {
			logWebError("share upload: temp file", err)
			c.shareErrorPage(w, r, http.StatusInternalServerError, "Invio non disponibile", "Riprova più tardi.")
			return
		}
		files = append(files, stagedUpload{name: name, tmp: tmp.Name()})
		written, copyErr := io.CopyBuffer(tmp, io.LimitReader(part, limitForPart+1), buf)
		closeErr := tmp.Close()
		if copyErr != nil || closeErr != nil {
			status := http.StatusBadRequest
			var tooBig *http.MaxBytesError
			if errors.As(copyErr, &tooBig) {
				status = http.StatusRequestEntityTooLarge
			}
			if copyErr != nil {
				logWebError("share upload: body", copyErr)
			} else {
				logWebError("share upload: close", closeErr)
			}
			if status == http.StatusRequestEntityTooLarge {
				c.shareErrorPage(w, r, status, "File troppo grande", "Hai superato il limite di dimensione.")
			} else {
				c.shareErrorPage(w, r, status, "Invio interrotto", "Il caricamento non è andato a buon fine.")
			}
			return
		}
		if written > maxBytes || stagedBytes+written > totalLimit {
			c.shareErrorPage(w, r, http.StatusRequestEntityTooLarge, "File troppo grande", "Hai superato il limite di dimensione.")
			return
		}
		if quotaLimit > 0 && stagedBytes+written > quotaRemaining {
			c.shareErrorPage(w, r, http.StatusInsufficientStorage, "Spazio non disponibile", "Lo spazio di archiviazione è esaurito.")
			return
		}
		files[len(files)-1].size = written
		stagedBytes += written
	}
	if len(files) == 0 {
		c.shareErrorPage(w, r, http.StatusBadRequest, "Nessun file ricevuto", "Seleziona almeno un file da inviare.")
		return
	}
	items, err := c.webIngestStaged(store, quotaLimit, files)
	if err != nil {
		if errors.Is(err, errChunkQuotaExceeded) {
			c.shareErrorPage(w, r, http.StatusInsufficientStorage, "Spazio non disponibile", "Lo spazio di archiviazione è esaurito.")
		} else {
			logWebError("share upload: ingest", err)
			c.shareErrorPage(w, r, http.StatusInternalServerError, "Invio non riuscito", "Riprova più tardi.")
		}
		return
	}
	rollbackItems := func() {
		for i := range items {
			items[i].rollback(store)
		}
	}
	var totalSize int64
	for _, item := range items {
		totalSize += item.size
	}
	savedNames := []string{}
	err = c.withWebLease(webLeaseTimeout, func() error {
		// Re-resolve and re-verify under the lease before publishing.
		resolved, err := resolveRelativeNoSymlinks(c.ShareRoot, link.Path)
		if err != nil {
			return errInvalidPath
		}
		resolvedInfo, err := os.Lstat(resolved)
		if err != nil || !resolvedInfo.IsDir() || resolvedInfo.Mode()&os.ModeSymlink != 0 {
			return errWebNotFound
		}
		if err := verifyPublishPath(c.ShareRoot, link.Path); err != nil {
			return errInvalidPath
		}
		taken := map[string]bool{}
		records := make([]publishRecord, 0, len(items))
		savedNames = savedNames[:0]
		now := time.Now().UnixNano()
		for _, item := range items {
			name, err := uniqueName(resolved, item.name, taken)
			if err != nil {
				return err
			}
			taken[name] = true
			rel := link.Path + "/" + name
			records = append(records, publishRecord{
				path: rel, digest: item.digest, size: strconv.FormatInt(item.size, 10),
				mtime: strconv.FormatInt(now, 10), causal: webDevice + ":1", chunks: item.chunks,
			})
			savedNames = append(savedNames, name)
		}
		return c.publishChunkRecords(webDevice, webTxID(), webRunTS(), "create", records)
	})
	if errors.Is(err, errWebBusy) {
		rollbackItems()
		c.shareErrorPage(w, r, http.StatusServiceUnavailable, "Server occupato", "Riprova tra qualche istante.")
		return
	}
	if err != nil {
		rollbackItems()
		logWebError("share upload: publish", err)
		c.shareErrorPage(w, r, http.StatusInternalServerError, "Invio non riuscito", "Riprova più tardi.")
		return
	}
	c.shares().recordUpload(token)
	c.logShareAccess(token, link, link.Path, r, totalSize)
	var b strings.Builder
	b.WriteString(`<section class="share-card center"><div class="share-badge ok" aria-hidden="true">✓</div>`)
	b.WriteString(`<h1>File ricevuti</h1><ul class="share-result-list">`)
	for _, name := range savedNames {
		b.WriteString(`<li>` + html.EscapeString(name) + `</li>`)
	}
	b.WriteString(`</ul><a class="btn primary" href="?">Invia altri file</a></section>`)
	writeWebHTML(w, r, http.StatusOK, sharePage("File ricevuti", "share-page", b.String()))
}
