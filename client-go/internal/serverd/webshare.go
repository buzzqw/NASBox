package serverd

import (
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

// Link di condivisione: un file scaricabile da chiunque abbia l'indirizzo,
// con scadenza e revoca. Il token è casuale (192 bit); l'elenco sta in
// state/share-links.json (0600). Il link serve sempre come allegato e mai il
// contenuto inline, per la stessa ragione per cui l'HTML dell'utente non viene
// mai mostrato dalla UI. Chi non conosce un token valido riceve 404 e, dopo
// troppi tentativi, 429.

const (
	shareTokenBytes = 24
	shareMaxLinks   = 1000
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
	// Optional password: only a salt+hash are stored (sha256 of salt:password),
	// verification is stateless (HTTP Basic Auth prompt), no server session.
	PassSalt string `json:"pass_salt,omitempty"`
	PassHash string `json:"pass_hash,omitempty"`
}

func (l shareLink) kind() string {
	if l.Kind == "" {
		return shareKindFile
	}
	return l.Kind
}

func sharePasswordHash(salt, password string) string {
	sum := sha256.Sum256([]byte(salt + ":" + password))
	return hex.EncodeToString(sum[:])
}

func (l shareLink) passwordOK(provided string) bool {
	if l.PassHash == "" {
		return true
	}
	want, _ := hex.DecodeString(l.PassHash)
	got, _ := hex.DecodeString(sharePasswordHash(l.PassSalt, provided))
	return len(want) == len(got) && subtle.ConstantTimeCompare(want, got) == 1
}

type shareStore struct {
	mu    sync.Mutex
	path  string
	links map[string]shareLink
}

var shareStores sync.Map // StateDir -> *shareStore

func (c *Context) shares() *shareStore {
	if existing, ok := shareStores.Load(c.StateDir); ok {
		return existing.(*shareStore)
	}
	store := &shareStore{path: filepath.Join(c.StateDir, "share-links.json"), links: map[string]shareLink{}}
	if data, err := os.ReadFile(store.path); err == nil {
		_ = json.Unmarshal(data, &store.links)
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
	return syncDir(filepath.Dir(s.path))
}

func (s *shareStore) pruneLocked(now time.Time) {
	for token, link := range s.links {
		if link.Expires > 0 && link.Expires <= now.Unix() {
			delete(s.links, token)
		}
	}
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
	token, err := newShareToken()
	if err != nil {
		return "", shareLink{}, err
	}
	link := shareLink{Path: path, Kind: kind, Created: now.Unix()}
	if password != "" {
		saltBytes := make([]byte, 16)
		if _, err := rand.Read(saltBytes); err != nil {
			return "", shareLink{}, err
		}
		link.PassSalt = hex.EncodeToString(saltBytes)
		link.PassHash = sharePasswordHash(link.PassSalt, password)
	}
	if days > 0 {
		link.Expires = now.Add(time.Duration(days) * 24 * time.Hour).Unix()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	if len(s.links) >= shareMaxLinks {
		return "", shareLink{}, errShareLimit
	}
	s.links[token] = link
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
		_ = s.saveLocked()
		return shareLink{}, false
	}
	return link, true
}

// lookup returns a live link and counts the download (legacy file links).
func (s *shareStore) lookup(token string, now time.Time) (shareLink, bool) {
	link, ok := s.peek(token, now)
	if !ok {
		return link, false
	}
	s.recordDownload(token)
	// Re-read: recordDownload saved the incremented counter.
	if again, ok := s.peek(token, now); ok {
		return again, true
	}
	return link, true
}

func (s *shareStore) recordDownload(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok := s.links[token]
	if !ok {
		return
	}
	link.Downloads++
	s.links[token] = link
	_ = s.saveLocked()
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
	_ = s.saveLocked()
}

func (s *shareStore) revoke(token string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok := s.links[token]
	if !ok {
		return false, nil
	}
	delete(s.links, token)
	if err := s.saveLocked(); err != nil {
		s.links[token] = link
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
	s.pruneLocked(now)
	views := make([]shareView, 0, len(s.links))
	for token, link := range s.links {
		views = append(views, shareViewOf(token, base, link))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Created > views[j].Created })
	return views
}

// publicBase builds the address placed in links: WEB_PUBLIC_URL when the UI sits
// behind a proxy or a name, otherwise the address the request arrived at.
func (c *Context) publicBase(r *http.Request) string {
	if configured := strings.TrimRight(strings.TrimSpace(c.Config["WEB_PUBLIC_URL"]), "/"); configured != "" {
		return configured
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// handleWebShare creates (POST) or revokes (DELETE) a link and lists them (GET).
// Auth and the anti-CSRF header are enforced by withWebAuth for non-GET methods.
func (c *Context) handleWebShare(w http.ResponseWriter, r *http.Request) {
	store := c.shares()
	switch r.Method {
	case http.MethodGet:
		if !c.webWritable() {
			// The list contains the tokens: only with a password configured.
			http.Error(w, "elenco link disponibile solo con WEB_PASSWORD", http.StatusForbidden)
			return
		}
		writeJSON(w, store.list(time.Now(), c.publicBase(r)))
	case http.MethodDelete:
		ok, err := store.revoke(r.URL.Query().Get("token"))
		if err != nil {
			http.Error(w, "revoca non salvata: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if !ok {
			http.Error(w, "link non trovato", http.StatusNotFound)
			return
		}
		writeJSON(w, map[string]bool{"revoked": true})
	case http.MethodPost:
		relative := r.URL.Query().Get("path")
		if !validRelative(relative) {
			http.Error(w, "percorso non valido", http.StatusBadRequest)
			return
		}
		kind := r.URL.Query().Get("kind")
		if kind == "" {
			kind = shareKindFile
		}
		if kind != shareKindFile && kind != shareKindFolder && kind != shareKindUpload {
			http.Error(w, "tipo link non valido", http.StatusBadRequest)
			return
		}
		// Password only from the POST form body, never the query string
		// (URLs land in access logs and proxies).
		password := ""
		if err := r.ParseForm(); err == nil {
			password = r.FormValue("password")
		}
		full, err := resolveRelativeNoSymlinks(c.ShareRoot, relative)
		if err != nil {
			http.Error(w, "file non trovato", http.StatusNotFound)
			return
		}
		info, err := os.Lstat(full)
		if err != nil {
			http.Error(w, "file non trovato", http.StatusNotFound)
			return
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
		days := 7
		switch r.URL.Query().Get("days") {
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
		token, link, err := store.createWithOptions(relative, days, kind, password, time.Now())
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, errShareLimit) {
				status = http.StatusConflict
			}
			http.Error(w, err.Error(), status)
			return
		}
		writeJSON(w, shareViewOf(token, c.publicBase(r), link))
	default:
		http.Error(w, "metodo non consentito", http.StatusMethodNotAllowed)
	}
}

// shareLinkID is the short, non-reversible identifier written to the
// download log (never the token itself).
func shareLinkID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])[:8]
}

// logShareAccess appends one small audit line per served download/upload
// to state/share-downloads.log (rotated at 5 MiB). This is the entire
// cost of "who downloaded what" on the NAS: one append per download.
func (c *Context) logShareAccess(token string, link shareLink, rel string, r *http.Request, size int64) {
	line := fmt.Sprintf("%d\t%s\t%s\t%s\t%s\t%d\n",
		time.Now().Unix(), shareLinkID(token), link.kind(), encodeField(rel), clientIP(r), size)
	path := filepath.Join(c.StateDir, "share-downloads.log")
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

// serveSharedFile answers /s/<token> without credentials. Link kinds:
// file (legacy, download), folder (browse + download within), upload
// (receive-only drop). An optional password gates every kind via HTTP
// Basic Auth (stateless: the browser prompt is the UI, the server keeps
// no session).
func (c *Context) serveSharedFile(w http.ResponseWriter, r *http.Request, guard *webGuard) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cache-Control", "no-store")
	if !safeMethod(r.Method) && r.Method != http.MethodPost {
		http.Error(w, "metodo non consentito", http.StatusMethodNotAllowed)
		return
	}
	ip, now := clientIP(r), time.Now()
	if guard.blocked(ip, now) {
		w.Header().Set("Retry-After", "600")
		http.Error(w, "troppi tentativi, riprova più tardi", http.StatusTooManyRequests)
		return
	}
	token := strings.TrimPrefix(r.URL.Path, "/s/")
	link, ok := shareLink{}, false
	if len(token) >= 16 && len(token) <= 128 && !strings.ContainsAny(token, "/.") {
		link, ok = c.shares().peek(token, now)
	}
	if !ok {
		guard.fail(ip, now)
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost && link.kind() != shareKindUpload {
		http.Error(w, "metodo non consentito", http.StatusMethodNotAllowed)
		return
	}
	if link.PassHash != "" {
		_, provided, hasAuth := r.BasicAuth()
		if !hasAuth || !link.passwordOK(provided) {
			guard.fail(ip, now)
			w.Header().Set("WWW-Authenticate", `Basic realm="NASBox"`)
			http.Error(w, "password non valida", http.StatusUnauthorized)
			return
		}
	}
	switch link.kind() {
	case shareKindUpload:
		c.serveShareUpload(w, r, token, link)
	case shareKindFolder:
		c.serveShareFolder(w, r, token, link)
	default:
		full, err := resolveRelativeNoSymlinks(c.ShareRoot, link.Path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		c.serveShareFile(w, r, token, link, link.Path, full, info.Size())
	}
}

// serveShareFile serves one file as attachment, counting/logging full GET
// downloads (range and HEAD requests are not counted).
func (c *Context) serveShareFile(w http.ResponseWriter, r *http.Request, token string, link shareLink, rel, full string, size int64) {
	setDownloadHeaders(w, filepath.Base(full), false)
	if r.Method == http.MethodGet && r.Header.Get("Range") == "" {
		c.shares().recordDownload(token)
		c.logShareAccess(token, link, rel, r, size)
	}
	http.ServeFile(w, r, full)
}

func splitShareSubpath(sub string) ([]string, bool) {
	sub = strings.Trim(sub, "/")
	if sub == "" {
		return nil, true
	}
	parts := strings.Split(sub, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.Contains(part, "\\") {
			return nil, false
		}
	}
	return parts, true
}

// serveShareFolder browses within the linked folder: listings are plain
// HTML pages, file entries download through the same token. The requested
// subpath can never escape the linked folder (component-wise resolution).
func (c *Context) serveShareFolder(w http.ResponseWriter, r *http.Request, token string, link shareLink) {
	linkFull, err := resolveRelativeNoSymlinks(c.ShareRoot, link.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info, err := os.Lstat(linkFull); err != nil || !info.IsDir() {
		http.NotFound(w, r)
		return
	}
	sub := r.URL.Query().Get("p")
	parts, valid := splitShareSubpath(sub)
	if !valid {
		http.NotFound(w, r)
		return
	}
	rel := link.Path
	if len(parts) > 0 {
		rel = link.Path + "/" + strings.Join(parts, "/")
	}
	full, err := resolveRelativeNoSymlinks(c.ShareRoot, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if full != linkFull && !strings.HasPrefix(full, linkFull+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Lstat(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		c.serveShareFile(w, r, token, link, rel, full, info.Size())
		return
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		http.Error(w, "elenco non disponibile", http.StatusInternalServerError)
		return
	}
	const maxListed = 5000
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString("<!doctype html><meta charset=utf-8><title>NASBox</title><body style=\"font-family:sans-serif\">")
	b.WriteString("<h2>" + html.EscapeString(filepath.Base(full)) + "</h2><ul>")
	if len(parts) > 0 {
		parent := strings.Join(parts[:len(parts)-1], "/")
		b.WriteString(`<li><a href="?p=` + url.QueryEscape(parent) + `">..</a></li>`)
	}
	listed := 0
	for _, entry := range entries {
		if listed >= maxListed {
			break
		}
		listed++
		childRel := entry.Name()
		if len(parts) > 0 {
			childRel = strings.Join(parts, "/") + "/" + entry.Name()
		}
		label := html.EscapeString(entry.Name())
		if entry.IsDir() {
			label += "/"
		}
		b.WriteString(`<li><a href="?p=` + url.QueryEscape(childRel) + `">` + label + `</a></li>`)
	}
	b.WriteString("</ul>")
	if len(entries) > maxListed {
		b.WriteString("<p>Elenco troncato.</p>")
	}
	b.WriteString("</body>")
	_, _ = io.WriteString(w, b.String())
}

// serveShareUpload is the receive-only drop: GET shows a minimal form,
// POST ingests files into the linked folder through the same chunk
// pipeline as authenticated web uploads.
func (c *Context) serveShareUpload(w http.ResponseWriter, r *http.Request, token string, link shareLink) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>NASBox - invio file</title>"+
			"<body style=\"font-family:sans-serif\"><h2>Invio file</h2>"+
			"<form method=\"post\" enctype=\"multipart/form-data\">"+
			"<input type=\"file\" name=\"file\" multiple required> "+
			"<button type=\"submit\">Invia</button></form></body>")
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "metodo non consentito", http.StatusMethodNotAllowed)
		return
	}
	// Target folder re-resolved now (it may have moved since link creation).
	dirAbs, err := resolveRelativeNoSymlinks(c.ShareRoot, link.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info, err := os.Lstat(dirAbs); err != nil || !info.IsDir() {
		http.NotFound(w, r)
		return
	}
	store, err := c.chunkStore()
	if err != nil {
		http.Error(w, "invio non disponibile", http.StatusInternalServerError)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, c.webMaxUploadBytes())
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "richiesta non valida", http.StatusBadRequest)
		return
	}
	type stagedFile struct{ name, tmp string }
	var files []stagedFile
	defer func() {
		for _, f := range files {
			_ = os.Remove(f.tmp)
		}
	}()
	tmpDir := filepath.Join(c.StateDir, "chunks", "tmp")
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
			http.Error(w, "caricamento interrotto o troppo grande", status)
			return
		}
		if part.FileName() == "" {
			continue
		}
		name := cleanUploadName(part.FileName())
		if name == "" || len(files) >= webMaxUploadFiles {
			http.Error(w, "file non valido o troppi file", http.StatusBadRequest)
			return
		}
		tmp, err := os.CreateTemp(tmpDir, "share-upload-*")
		if err != nil {
			http.Error(w, "invio non disponibile", http.StatusInternalServerError)
			return
		}
		files = append(files, stagedFile{name, tmp.Name()})
		_, copyErr := io.Copy(tmp, part)
		closeErr := tmp.Close()
		if copyErr != nil || closeErr != nil {
			status := http.StatusBadRequest
			var tooBig *http.MaxBytesError
			if errors.As(copyErr, &tooBig) {
				status = http.StatusRequestEntityTooLarge
			}
			http.Error(w, "caricamento interrotto o troppo grande", status)
			return
		}
	}
	if len(files) == 0 {
		http.Error(w, "nessun file ricevuto", http.StatusBadRequest)
		return
	}
	if _, err := chunkQuotaCurrent(store, c.chunkQuotaLimitBytes()); err != nil {
		http.Error(w, err.Error(), http.StatusInsufficientStorage)
		return
	}
	type ingested struct {
		name, digest string
		size         int64
		chunks       []string
	}
	items := make([]ingested, 0, len(files))
	var totalSize int64
	for _, file := range files {
		digest, size, chunks, err := store.StoreFile(file.tmp, c.ChunkSize())
		if err != nil {
			http.Error(w, "invio non riuscito", http.StatusInternalServerError)
			return
		}
		if err := store.SaveFileMeta(digest, chunks); err != nil {
			http.Error(w, "invio non riuscito", http.StatusInternalServerError)
			return
		}
		items = append(items, ingested{file.name, digest, size, chunks})
		totalSize += size
	}
	savedNames := []string{}
	err = c.withWebLease(webLeaseTimeout, func() error {
		// Re-resolve and re-verify under the lease before publishing.
		if _, err := resolveRelativeNoSymlinks(c.ShareRoot, link.Path); err != nil {
			return err
		}
		if err := verifyPublishPath(c.ShareRoot, link.Path); err != nil {
			return err
		}
		taken := map[string]bool{}
		records := make([]publishRecord, 0, len(items))
		savedNames = savedNames[:0]
		now := time.Now().UnixNano()
		for _, item := range items {
			name, err := uniqueName(dirAbs, item.name, taken)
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
		http.Error(w, "server occupato, riprova", http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		http.Error(w, "invio non riuscito", http.StatusInternalServerError)
		return
	}
	c.shares().recordUpload(token)
	c.logShareAccess(token, link, link.Path, r, totalSize)
	var b strings.Builder
	b.WriteString("<!doctype html><meta charset=utf-8><title>NASBox</title><body style=\"font-family:sans-serif\"><h2>File ricevuti</h2><ul>")
	for _, name := range savedNames {
		b.WriteString("<li>" + html.EscapeString(name) + "</li>")
	}
	b.WriteString("</ul></body>")
	_, _ = io.WriteString(w, b.String())
}
