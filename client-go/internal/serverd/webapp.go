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
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Web UI: autenticazione, sessioni, caricamenti e ricerca.
//
// Regole di sicurezza (la UI può essere esposta fuori casa):
//   - senza WEB_PASSWORD la UI è di sola lettura: solo GET/HEAD/OPTIONS e
//     `--web` rifiuta di ascoltare su un indirizzo che non sia loopback;
//   - con WEB_PASSWORD l'accesso avviene da una pagina di login che crea una
//     sessione server-side (cookie HttpOnly SameSite=Strict); le richieste
//     mutate da sessione richiedono il token CSRF legato alla sessione, quelle
//     con HTTP Basic (script/curl) richiedono X-NASBox-Web: 1 e, se presente,
//     un Origin uguale all'host;
//   - dopo troppi tentativi falliti da uno stesso indirizzo si risponde 429;
//   - un caricamento non scrive mai nella share: passa dal publish transazionale
//     (chunk store, journal, manifest) sotto lo stesso lease dei client, quindi
//     gli altri PC lo ricevono come qualsiasi altro file.

const (
	webDevice            = "web"
	webMaxFailures       = 5
	webFailureWindow     = 10 * time.Minute
	webLeaseTimeout      = 90 * time.Second
	webMaxUploadFiles    = 200
	webDefaultMaxMB      = 4096
	webSearchMaxResult   = 300
	webSearchBudget      = 2 * time.Second
	webSessionCookie     = "NASBOX_SESSION"
	webSessionMax        = 64
	webSessionIdleTTL    = 12 * time.Hour
	webSessionAbsTTL     = 7 * 24 * time.Hour
	webGuardMaxEntries   = 4096
	webGuardSweepPeriod  = time.Minute
	webUploadConcurrency = 2
	// Public share uploads use their own semaphore so an anonymous sender
	// cannot occupy the admin upload slots.
	webShareUploadConcurrency = 2
	// Absolute server-side deadline for any upload request body.
	webUploadDeadline = 30 * time.Minute
)

// webGuard is a bounded per-IP failure window: after webMaxFailures failures
// within webFailureWindow (10 min) an IP is blocked until the oldest failure
// expires. The map is capped at webGuardMaxEntries and swept periodically on
// access so it cannot grow without bound.
type webGuard struct {
	mu        sync.Mutex
	fails     map[string][]time.Time
	lastSweep time.Time
}

func (g *webGuard) recentLocked(ip string, now time.Time) []time.Time {
	kept := g.fails[ip][:0]
	for _, at := range g.fails[ip] {
		if now.Sub(at) < webFailureWindow {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(g.fails, ip)
	} else {
		g.fails[ip] = kept
	}
	return kept
}

func (g *webGuard) sweepLocked(now time.Time) {
	if g.fails == nil {
		g.lastSweep = now
		return
	}
	for ip, times := range g.fails {
		kept := times[:0]
		for _, at := range times {
			if now.Sub(at) < webFailureWindow {
				kept = append(kept, at)
			}
		}
		if len(kept) == 0 {
			delete(g.fails, ip)
		} else {
			g.fails[ip] = kept
		}
	}
	for len(g.fails) > webGuardMaxEntries {
		oldestIP := ""
		var oldest time.Time
		first := true
		for ip, times := range g.fails {
			if len(times) == 0 {
				oldestIP, first = ip, false
				break
			}
			last := times[len(times)-1]
			if first || last.Before(oldest) {
				oldestIP, oldest, first = ip, last, false
			}
		}
		if first {
			break
		}
		delete(g.fails, oldestIP)
	}
	g.lastSweep = now
}

func (g *webGuard) maybeSweepLocked(now time.Time) {
	if len(g.fails) > webGuardMaxEntries || g.lastSweep.IsZero() || now.Sub(g.lastSweep) >= webGuardSweepPeriod {
		g.sweepLocked(now)
	}
}

// retryAfter returns how long the IP must wait before trying again (0 = allowed).
func (g *webGuard) retryAfter(ip string, now time.Time) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.maybeSweepLocked(now)
	recent := g.recentLocked(ip, now)
	if len(recent) < webMaxFailures {
		return 0
	}
	oldest := recent[len(recent)-webMaxFailures]
	wait := webFailureWindow - now.Sub(oldest)
	if wait < time.Second {
		wait = time.Second
	}
	return wait
}

func (g *webGuard) blocked(ip string, now time.Time) bool {
	return g.retryAfter(ip, now) > 0
}

func (g *webGuard) fail(ip string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fails == nil {
		g.fails = map[string][]time.Time{}
	}
	g.maybeSweepLocked(now)
	g.fails[ip] = append(g.recentLocked(ip, now), now)
	if len(g.fails) > webGuardMaxEntries {
		g.sweepLocked(now)
	}
}

func (g *webGuard) reset(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.fails, ip)
}

// clientIP extracts the peer address (no port).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clientIP returns the address used for rate limits and share accounting.
// By default it is the immediate peer (RemoteAddr). Only when the optional
// WEB_TRUST_PROXY=true is configured it trusts X-Forwarded-For (left-most
// valid IP) or X-Real-IP; enable it only behind a reverse proxy that
// overwrites those headers, otherwise clients could spoof their address.
func (c *Context) clientIP(r *http.Request) string {
	if strings.EqualFold(strings.TrimSpace(value(c.Config, "WEB_TRUST_PROXY", "")), "true") {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if ip := net.ParseIP(first); ip != nil {
				return ip.String()
			}
		}
		if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" {
			if ip := net.ParseIP(real); ip != nil {
				return ip.String()
			}
		}
	}
	return clientIP(r)
}

func equalSecret(a, b string) bool {
	ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// requestScheme returns the scheme the browser used to reach us, honouring
// X-Forwarded-Proto only behind an explicitly trusted reverse proxy.
func (c *Context) requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if strings.EqualFold(strings.TrimSpace(value(c.Config, "WEB_TRUST_PROXY", "")), "true") {
		proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
		if strings.EqualFold(proto, "https") {
			return "https"
		}
	}
	return "http"
}

// normalizeWebHost validates a Host header and returns a canonical
// host[:port] (lowercase, default port stripped, IPv6 bracketed).
func normalizeWebHost(raw, scheme string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "/\\?#@ \t\r\n") {
		return "", false
	}
	parsed, err := url.Parse("http://" + raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || strings.ContainsAny(host, " \t\r\n") {
		return "", false
	}
	port := parsed.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", false
		}
		if (scheme == "http" && n == 80) || (scheme == "https" && n == 443) {
			port = ""
		}
	}
	if port != "" {
		return net.JoinHostPort(host, port), true
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]", true
	}
	return host, true
}

// validateWebPublicURL validates WEB_PUBLIC_URL: http/https, a sane host, no
// userinfo/query/fragment and an empty path (or "/"). It returns the
// normalized base without a trailing slash.
func validateWebPublicURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", false
	}
	host, ok := normalizeWebHost(parsed.Host, scheme)
	if !ok {
		return "", false
	}
	return scheme + "://" + host, true
}

func (c *Context) webPublicURL() (string, bool) {
	raw := strings.TrimSpace(c.Config["WEB_PUBLIC_URL"])
	if raw == "" {
		return "", false
	}
	base, ok := validateWebPublicURL(raw)
	if !ok {
		logWebError("WEB_PUBLIC_URL non valido", errors.New("valore ignorato"))
	}
	return base, ok
}

// sameOrigin accepts a request without Origin (non-browser) or whose Origin
// matches the request scheme and host (default ports normalized, no userinfo,
// path, query or fragment).
func (c *Context) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Opaque != "" || parsed.User != nil || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	originScheme := strings.ToLower(parsed.Scheme)
	if originScheme != "http" && originScheme != "https" {
		return false
	}
	requestScheme := c.requestScheme(r)
	if originScheme != requestScheme {
		return false
	}
	originHost, ok := normalizeWebHost(parsed.Host, originScheme)
	if !ok {
		return false
	}
	requestHost, ok := normalizeWebHost(r.Host, requestScheme)
	if !ok {
		return false
	}
	return originHost == requestHost
}

// webMutationOriginOK rejects a mismatched Origin; a request with no Origin
// is accepted only when it carries X-NASBox-Web: 1 (non-browser clients).
func (c *Context) webMutationOriginOK(r *http.Request) bool {
	if r.Header.Get("Origin") != "" {
		return c.sameOrigin(r)
	}
	return r.Header.Get("X-NASBox-Web") == "1"
}

// --- server-side sessions -------------------------------------------------

type webSession struct {
	created  time.Time
	lastSeen time.Time
	csrf     string
}

type webSessionStore struct {
	mu       sync.Mutex
	sessions map[[32]byte]*webSession
	epoch    uint64
	credUser string
	credHash [32]byte
	credSet  bool
}

func newWebSessionStore() *webSessionStore {
	return &webSessionStore{sessions: map[[32]byte]*webSession{}}
}

// syncLocked bumps the epoch and drops every session when WEB_USER or
// WEB_PASSWORD change, so old cookies stop working immediately.
func (s *webSessionStore) syncLocked(user, password string) {
	hash := sha256.Sum256([]byte(password))
	if !s.credSet || s.credUser != user || s.credHash != hash {
		s.credSet = true
		s.credUser = user
		s.credHash = hash
		s.epoch++
		s.sessions = map[[32]byte]*webSession{}
	}
}

func (s *webSessionStore) sweepLocked(now time.Time) {
	for key, sess := range s.sessions {
		if now.Sub(sess.created) >= webSessionAbsTTL || now.Sub(sess.lastSeen) >= webSessionIdleTTL {
			delete(s.sessions, key)
		}
	}
}

func (s *webSessionStore) lookup(token, user, password string, now time.Time) (*webSession, bool) {
	if token == "" {
		return nil, false
	}
	key := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked(user, password)
	sess, ok := s.sessions[key]
	if !ok {
		return nil, false
	}
	if now.Sub(sess.created) >= webSessionAbsTTL || now.Sub(sess.lastSeen) >= webSessionIdleTTL {
		delete(s.sessions, key)
		return nil, false
	}
	sess.lastSeen = now
	copySess := *sess
	return &copySess, true
}

func (s *webSessionStore) create(user, password string, now time.Time) (string, *webSession, error) {
	idBytes := make([]byte, 32)
	if _, err := rand.Read(idBytes); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(idBytes)
	csrfBytes := make([]byte, 32)
	if _, err := rand.Read(csrfBytes); err != nil {
		return "", nil, err
	}
	sess := &webSession{created: now, lastSeen: now, csrf: hex.EncodeToString(csrfBytes)}
	key := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked(user, password)
	s.sweepLocked(now)
	for len(s.sessions) >= webSessionMax {
		var oldestKey [32]byte
		var oldestSeen, oldestCreated time.Time
		first := true
		for k, v := range s.sessions {
			if first || v.lastSeen.Before(oldestSeen) || (v.lastSeen.Equal(oldestSeen) && v.created.Before(oldestCreated)) {
				oldestKey, oldestSeen, oldestCreated, first = k, v.lastSeen, v.created, false
			}
		}
		if first {
			break
		}
		delete(s.sessions, oldestKey)
	}
	s.sessions[key] = sess
	copySess := *sess
	return token, &copySess, nil
}

func (s *webSessionStore) revoke(token string) {
	if token == "" {
		return
	}
	key := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, key)
}

func (s *webSessionStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// --- per-Context web runtime ---------------------------------------------

// webRuntime holds the state that must survive across webHandler() calls for
// the same Context: sessions, rate limiters, upload/search semaphores and the
// Recent scan cache.
type webRuntime struct {
	sessions       *webSessionStore
	basicGuard     *webGuard
	loginGuard     *webGuard
	shareGuard     *webGuard
	uploadSem      chan struct{}
	shareUploadSem chan struct{}
	searchSem      chan struct{}

	recentMu        sync.Mutex
	recentAt        time.Time
	recent          []recentEntry
	recentTruncated bool
}

var webRuntimes sync.Map // *Context -> *webRuntime

func (c *Context) webRuntime() *webRuntime {
	if existing, ok := webRuntimes.Load(c); ok {
		return existing.(*webRuntime)
	}
	rt := &webRuntime{
		sessions:       newWebSessionStore(),
		basicGuard:     &webGuard{},
		loginGuard:     &webGuard{},
		shareGuard:     &webGuard{},
		uploadSem:      make(chan struct{}, webUploadConcurrency),
		shareUploadSem: make(chan struct{}, webShareUploadConcurrency),
		searchSem:      make(chan struct{}, 1),
	}
	actual, _ := webRuntimes.LoadOrStore(c, rt)
	return actual.(*webRuntime)
}

func (c *Context) webPassword() string { return c.Config["WEB_PASSWORD"] }

// webWritable reports whether uploads are enabled (a password is configured).
func (c *Context) webWritable() bool { return c.webPassword() != "" }

func (c *Context) webMaxUploadBytes() int64 {
	mb := parseConfigInt(c.Config["WEB_MAX_UPLOAD_MB"], webDefaultMaxMB)
	if mb <= 0 {
		mb = webDefaultMaxMB
	}
	return mb * 1024 * 1024
}

func (c *Context) webSecureCookie(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(value(c.Config, "WEB_TRUST_PROXY", "")), "true") {
		proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
		if strings.EqualFold(proto, "https") {
			return true
		}
	}
	if base, ok := validateWebPublicURL(c.Config["WEB_PUBLIC_URL"]); ok {
		return strings.HasPrefix(base, "https://")
	}
	return false
}

func (c *Context) setWebSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	cookie := &http.Cookie{
		Name:     webSessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   c.webSecureCookie(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
	}
	if maxAge <= 0 {
		cookie.Expires = time.Unix(1, 0)
	}
	http.SetCookie(w, cookie)
}

type webAuthInfo struct {
	cookie bool
}

// authenticateWeb enforces authentication and anti-CSRF rules for /api/*.
// It writes the error response and returns ok=false when the request must stop.
func (c *Context) authenticateWeb(w http.ResponseWriter, r *http.Request) (webAuthInfo, bool) {
	var info webAuthInfo
	setWebSecurityHeaders(w)
	user, password := value(c.Config, "WEB_USER", ""), c.webPassword()
	if password == "" {
		// Read-only mode: only safe methods.
		if !safeMethod(r.Method) {
			http.Error(w, "operazione disabilitata: imposta WEB_PASSWORD in server.conf", http.StatusForbidden)
			return info, false
		}
		return info, true
	}
	rt := c.webRuntime()
	now := time.Now()
	ip := c.clientIP(r)
	if cookie, err := r.Cookie(webSessionCookie); err == nil && cookie.Value != "" {
		if sess, ok := rt.sessions.lookup(cookie.Value, user, password, now); ok {
			if !safeMethod(r.Method) {
				if !c.webMutationOriginOK(r) {
					http.Error(w, "richiesta non consentita", http.StatusForbidden)
					return info, false
				}
				token := r.Header.Get("X-CSRF-Token")
				if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(sess.csrf)) != 1 {
					http.Error(w, "token CSRF mancante o non valido", http.StatusForbidden)
					return info, false
				}
			}
			info.cookie = true
			return info, true
		}
	}
	if _, _, ok := r.BasicAuth(); ok {
		if wait := rt.basicGuard.retryAfter(ip, now); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
			http.Error(w, "troppi tentativi falliti, riprova più tardi", http.StatusTooManyRequests)
			return info, false
		}
		u, p, _ := r.BasicAuth()
		userOK := equalSecret(u, user)
		passOK := equalSecret(p, password)
		if !(userOK && passOK) {
			rt.basicGuard.fail(ip, now)
			http.Error(w, "autenticazione richiesta", http.StatusUnauthorized)
			return info, false
		}
		rt.basicGuard.reset(ip)
		if !safeMethod(r.Method) {
			if r.Header.Get("X-NASBox-Web") != "1" || !c.sameOrigin(r) {
				http.Error(w, "richiesta non consentita", http.StatusForbidden)
				return info, false
			}
		}
		return info, true
	}
	http.Error(w, "autenticazione richiesta", http.StatusUnauthorized)
	return info, false
}

func (c *Context) webSessionPayload(authenticated bool, csrf string) map[string]any {
	writable := c.webWritable()
	return map[string]any{
		"auth_required":    writable,
		"authenticated":    authenticated,
		"writable":         writable,
		"can_share":        writable,
		"max_upload_bytes": c.webMaxUploadBytes(),
		"version":          version,
		"csrf":             csrf,
	}
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func (c *Context) handleWebSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	setWebSecurityHeaders(w)
	w.Header().Set("Cache-Control", "no-store")
	user, password := value(c.Config, "WEB_USER", ""), c.webPassword()
	if password == "" {
		writeJSON(w, c.webSessionPayload(true, ""))
		return
	}
	rt := c.webRuntime()
	now := time.Now()
	if cookie, err := r.Cookie(webSessionCookie); err == nil && cookie.Value != "" {
		if sess, ok := rt.sessions.lookup(cookie.Value, user, password, now); ok {
			writeJSON(w, c.webSessionPayload(true, sess.csrf))
			return
		}
	}
	if u, p, ok := r.BasicAuth(); ok {
		ip := c.clientIP(r)
		if rt.basicGuard.retryAfter(ip, now) == 0 {
			userOK := equalSecret(u, user)
			passOK := equalSecret(p, password)
			if userOK && passOK {
				rt.basicGuard.reset(ip)
				writeJSON(w, c.webSessionPayload(true, ""))
				return
			}
			rt.basicGuard.fail(ip, now)
		}
	}
	writeJSON(w, c.webSessionPayload(false, ""))
}

type webLoginRequest struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

func (c *Context) handleWebLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	setWebSecurityHeaders(w)
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Origin") != "" && !c.sameOrigin(r) {
		writeJSONError(w, http.StatusForbidden, "richiesta non consentita")
		return
	}
	if !c.webWritable() {
		writeJSONError(w, http.StatusForbidden, "accesso disabilitato: imposta WEB_PASSWORD in server.conf")
		return
	}
	rt := c.webRuntime()
	now := time.Now()
	ip := c.clientIP(r)
	if wait := rt.loginGuard.retryAfter(ip, now); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		writeJSONError(w, http.StatusTooManyRequests, "troppi tentativi falliti, riprova più tardi")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var request webLoginRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		writeJSONError(w, http.StatusBadRequest, "richiesta non valida")
		return
	}
	user, password := value(c.Config, "WEB_USER", ""), c.webPassword()
	userOK := equalSecret(request.User, user)
	passOK := equalSecret(request.Password, password)
	if !(userOK && passOK) {
		rt.loginGuard.fail(ip, now)
		writeJSONError(w, http.StatusUnauthorized, "credenziali non valide")
		return
	}
	rt.loginGuard.reset(ip)
	// Session fixation protection: a previously presented cookie is revoked
	// before the new session token is issued.
	if cookie, err := r.Cookie(webSessionCookie); err == nil && cookie.Value != "" {
		rt.sessions.revoke(cookie.Value)
	}
	token, sess, err := rt.sessions.create(user, password, now)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "sessione non creata")
		return
	}
	c.setWebSessionCookie(w, r, token, int(webSessionAbsTTL/time.Second))
	writeJSON(w, c.webSessionPayload(true, sess.csrf))
}

func (c *Context) handleWebLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if cookie, err := r.Cookie(webSessionCookie); err == nil && cookie.Value != "" {
		c.webRuntime().sessions.revoke(cookie.Value)
	}
	c.setWebSessionCookie(w, r, "", -1)
	writeJSON(w, map[string]bool{"ok": true})
}

// --- uploads --------------------------------------------------------------

const (
	webQuotaMessage        = "spazio di archiviazione esaurito: quota chunk raggiunta"
	webStoreGenericMessage = "store chunk non disponibile"
	webUploadGenericError  = "caricamento non riuscito"
)

func logWebError(op string, err error) {
	fmt.Fprintf(os.Stderr, "web: %s: %v\n", op, err)
}

// armWebUploadDeadline gives the whole upload request an absolute server-side
// deadline, so a client trickling bytes cannot hold an upload slot forever.
// ResponseRecorder in tests does not implement deadlines; the error is
// intentionally ignored there.
func armWebUploadDeadline(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(webUploadDeadline)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
}

func (c *Context) acquireUploadSlot(r *http.Request, sem chan struct{}) (func(), bool) {
	timer := time.NewTimer(webUploadDeadline)
	defer timer.Stop()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, true
	case <-r.Context().Done():
		return nil, false
	case <-timer.C:
		return nil, false
	}
}

func (c *Context) withUploadSlot(w http.ResponseWriter, r *http.Request) (func(), bool) {
	release, ok := c.acquireUploadSlot(r, c.webRuntime().uploadSem)
	if !ok {
		writeJSONError(w, http.StatusRequestTimeout, "caricamento annullato")
	}
	return release, ok
}

func (c *Context) withShareUploadSlot(w http.ResponseWriter, r *http.Request) (func(), bool) {
	release, ok := c.acquireUploadSlot(r, c.webRuntime().shareUploadSem)
	if !ok {
		c.shareErrorPage(w, r, http.StatusRequestTimeout, "Invio annullato", "La richiesta è stata annullata.")
	}
	return release, ok
}

// handleWebUpload dispatches raw streaming uploads (PUT /api/upload?path=<dir>&name=<file>)
// and the legacy multipart form upload (POST /api/upload?path=<dir>).
func (c *Context) handleWebUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		methodNotAllowed(w, "PUT, POST")
		return
	}
	if !c.webWritable() {
		http.Error(w, "caricamento disabilitato: imposta WEB_PASSWORD in server.conf", http.StatusForbidden)
		return
	}
	armWebUploadDeadline(w)
	release, ok := c.withUploadSlot(w, r)
	if !ok {
		return
	}
	defer release()
	if r.Method == http.MethodPut {
		c.handleWebUploadRaw(w, r)
		return
	}
	c.handleWebUploadMultipart(w, r)
}

// cleanUploadName returns a safe single path component or "".
func cleanUploadName(raw string) string {
	name := filepath.Base(strings.ReplaceAll(raw, "\\", "/"))
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return ""
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	if !validRelative(name) {
		return ""
	}
	return name
}

// uniqueName avoids overwriting: "foto.jpg" becomes "foto (1).jpg" when taken.
func uniqueName(dir, name string, taken map[string]bool) (string, error) {
	candidate := name
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 1; ; n++ {
		if len(candidate) > 255 {
			return "", fmt.Errorf("nome file troppo lungo: %s", name)
		}
		if !taken[candidate] {
			_, err := os.Lstat(filepath.Join(dir, candidate))
			if err == nil {
				// exists: try the next numbered name
			} else if os.IsNotExist(err) {
				return candidate, nil
			} else {
				return "", err
			}
		}
		candidate = fmt.Sprintf("%s (%d)%s", base, n, ext)
	}
}

type uploadedFile struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

func (c *Context) resolveUploadDir(dirRel string) (string, error) {
	if dirRel == "" {
		return c.ShareRoot, nil
	}
	if !validRelative(dirRel) {
		return "", errInvalidPath
	}
	dirAbs, err := resolveRelativeNoSymlinks(c.ShareRoot, dirRel)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(dirAbs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", os.ErrNotExist
	}
	return dirAbs, nil
}

func normalizeUploadDir(raw string) (string, error) {
	dirRel := strings.Trim(raw, "/")
	if dirRel == "" {
		return "", nil
	}
	if !validRelative(dirRel) {
		return "", errInvalidPath
	}
	return dirRel, nil
}

// webQuotaMu serializes quota reservation and chunk ingestion across all web
// upload paths (admin raw/multipart and public share uploads). Holding it
// from the quota check through StoreFile/SaveFileMeta makes the
// check-then-ingest atomic across concurrent requests.
var webQuotaMu sync.Mutex

func webChunkQuotaRemaining(store *ChunkStore, limit int64) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	current, err := chunkQuotaCurrent(store, limit)
	if err != nil {
		return 0, err
	}
	return limit - current, nil
}

func webChunkQuotaCheckLocked(store *ChunkStore, limit, add int64) error {
	if limit <= 0 {
		return nil
	}
	current, err := chunkQuotaCurrent(store, limit)
	if err != nil {
		return err
	}
	if chunkQuotaExceeded(current, add, limit) {
		return errChunkQuotaExceeded
	}
	return nil
}

type stagedUpload struct {
	name string
	tmp  string
	size int64
}

type ingestedUpload struct {
	name        string
	digest      string
	size        int64
	chunks      []string
	addedChunks []string
	metaWasNew  bool
}

func webRemoveChunkObjects(store *ChunkStore, digests []string) {
	for _, digest := range digests {
		if !digest64.MatchString(digest) {
			continue
		}
		_ = os.Remove(store.objectPath(digest))
	}
}

// rollback removes the chunk objects and file metadata newly created by a
// failed upload, so an un-published upload does not keep quota occupied.
func (item ingestedUpload) rollback(store *ChunkStore) {
	if item.metaWasNew {
		_ = os.Remove(store.fileMetaPath(item.digest))
	}
	webRemoveChunkObjects(store, item.addedChunks)
}

// webStoreFileTracked is StoreFile with tracking of newly created chunk
// objects so they can be rolled back on a later failure. The caller must hold
// webQuotaMu.
func webStoreFileTracked(store *ChunkStore, path string, chunkSize int) (ingestedUpload, error) {
	var result ingestedUpload
	if chunkSize <= 0 {
		chunkSize = 1024 * 1024
	}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer file.Close()
	whole := sha256.New()
	chunks := []string{}
	added := []string{}
	buffer := make([]byte, chunkSize)
	cleanup := func() { webRemoveChunkObjects(store, added) }
	for {
		n, err := io.ReadFull(file, buffer)
		if n > 0 {
			sum := sha256.Sum256(buffer[:n])
			digest := hex.EncodeToString(sum[:])
			if !store.Has(digest) {
				created, putErr := store.PutWithDigest(digest, buffer[:n])
				if putErr != nil {
					cleanup()
					return result, putErr
				}
				if created {
					added = append(added, digest)
				}
			}
			chunks = append(chunks, digest)
			if _, err := whole.Write(buffer[:n]); err != nil {
				cleanup()
				return result, err
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			cleanup()
			return result, err
		}
	}
	info, err := file.Stat()
	if err != nil {
		cleanup()
		return result, err
	}
	result.digest = hex.EncodeToString(whole.Sum(nil))
	result.size = info.Size()
	result.chunks = chunks
	result.addedChunks = added
	return result, nil
}

// webIngestStaged checks the chunk quota for the total staged size and stores
// every file atomically with respect to other web uploads. On any failure all
// chunks/metadata created by this batch are rolled back.
func (c *Context) webIngestStaged(store *ChunkStore, quotaLimit int64, files []stagedUpload) ([]ingestedUpload, error) {
	webQuotaMu.Lock()
	defer webQuotaMu.Unlock()
	var total int64
	for _, file := range files {
		total += file.size
	}
	if err := webChunkQuotaCheckLocked(store, quotaLimit, total); err != nil {
		return nil, err
	}
	results := make([]ingestedUpload, 0, len(files))
	cleanup := func() {
		for i := len(results) - 1; i >= 0; i-- {
			results[i].rollback(store)
		}
	}
	for _, file := range files {
		item, err := webStoreFileTracked(store, file.tmp, c.ChunkSize())
		if err != nil {
			cleanup()
			return nil, err
		}
		item.name = file.name
		if _, statErr := os.Stat(store.fileMetaPath(item.digest)); statErr == nil {
			item.metaWasNew = false
		} else {
			item.metaWasNew = os.IsNotExist(statErr)
		}
		if err := store.SaveFileMeta(item.digest, item.chunks); err != nil {
			item.rollback(store)
			cleanup()
			return nil, err
		}
		results = append(results, item)
	}
	return results, nil
}

// handleWebUploadRaw streams a single request body into a temp file under
// state/chunks/tmp, then publishes it through the chunk store under the global
// web lease. Content-Length is required so oversized bodies and quota
// violations are refused before staging; WEB_MAX_UPLOAD_MB is enforced per
// file and CHUNK_MAX_MB is checked before staging and reserved atomically
// before ingestion.
func (c *Context) handleWebUploadRaw(w http.ResponseWriter, r *http.Request) {
	dirRel, err := normalizeUploadDir(r.URL.Query().Get("path"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "percorso non valido")
		return
	}
	if _, err := c.resolveUploadDir(dirRel); err != nil {
		if errors.Is(err, errInvalidPath) {
			writeJSONError(w, http.StatusBadRequest, "percorso non valido")
		} else {
			writeJSONError(w, http.StatusNotFound, "cartella non trovata")
		}
		return
	}
	rawName := r.URL.Query().Get("name")
	name := cleanUploadName(rawName)
	if name == "" || name != rawName {
		writeJSONError(w, http.StatusBadRequest, "nome file non valido")
		return
	}
	maxBytes := c.webMaxUploadBytes()
	if r.ContentLength < 0 {
		writeJSONError(w, http.StatusLengthRequired, "Content-Length richiesto")
		return
	}
	if r.ContentLength > maxBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("file troppo grande: massimo %d MB", maxBytes/(1024*1024)))
		return
	}
	store, err := c.chunkStore()
	if err != nil {
		logWebError("upload raw: store", err)
		writeJSONError(w, http.StatusInternalServerError, webStoreGenericMessage)
		return
	}
	quotaLimit := c.chunkQuotaLimitBytes()
	if quotaLimit > 0 {
		remaining, err := webChunkQuotaRemaining(store, quotaLimit)
		if err != nil {
			if errors.Is(err, errChunkQuotaExceeded) {
				writeJSONError(w, http.StatusInsufficientStorage, webQuotaMessage)
			} else {
				logWebError("upload raw: quota", err)
				writeJSONError(w, http.StatusInternalServerError, webStoreGenericMessage)
			}
			return
		}
		if r.ContentLength > remaining {
			writeJSONError(w, http.StatusInsufficientStorage, webQuotaMessage)
			return
		}
	}
	tmpDir := filepath.Join(c.StateDir, "chunks", "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		logWebError("upload raw: tmp dir", err)
		writeJSONError(w, http.StatusInternalServerError, "caricamento non disponibile")
		return
	}
	tmp, err := os.CreateTemp(tmpDir, "web-put-*")
	if err != nil {
		logWebError("upload raw: temp file", err)
		writeJSONError(w, http.StatusInternalServerError, "caricamento non disponibile")
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	body := http.MaxBytesReader(w, r.Body, maxBytes)
	buf := make([]byte, 32*1024)
	written, copyErr := io.CopyBuffer(tmp, body, buf)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		var tooBig *http.MaxBytesError
		if errors.As(copyErr, &tooBig) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("file troppo grande: massimo %d MB", maxBytes/(1024*1024)))
			return
		}
		if copyErr != nil {
			logWebError("upload raw: body", copyErr)
		} else {
			logWebError("upload raw: close", closeErr)
		}
		writeJSONError(w, http.StatusBadRequest, "caricamento interrotto")
		return
	}
	if written != r.ContentLength {
		writeJSONError(w, http.StatusBadRequest, "caricamento incompleto")
		return
	}
	items, err := c.webIngestStaged(store, quotaLimit, []stagedUpload{{name: name, tmp: tmpName, size: written}})
	if err != nil {
		if errors.Is(err, errChunkQuotaExceeded) {
			writeJSONError(w, http.StatusInsufficientStorage, webQuotaMessage)
		} else {
			logWebError("upload raw: ingest", err)
			writeJSONError(w, http.StatusInternalServerError, webUploadGenericError)
		}
		return
	}
	item := items[0]
	digest, size, chunks := item.digest, item.size, item.chunks
	saved := []uploadedFile{}
	err = c.withWebLease(webLeaseTimeout, func() error {
		// Re-resolve the destination under the lease: an ancestor could have
		// been replaced by a symlink while the body was streaming in.
		dirAbs, err := c.resolveUploadDir(dirRel)
		if err != nil {
			if errors.Is(err, errInvalidPath) {
				return errInvalidPath
			}
			return errWebNotFound
		}
		finalName, err := uniqueName(dirAbs, name, map[string]bool{})
		if err != nil {
			return err
		}
		rel := finalName
		if dirRel != "" {
			rel = dirRel + "/" + finalName
		}
		record := publishRecord{
			path: rel, digest: digest, size: strconv.FormatInt(size, 10),
			mtime: strconv.FormatInt(time.Now().UnixNano(), 10), causal: webDevice + ":1", chunks: chunks,
		}
		if err := c.publishChunkRecords(webDevice, webTxID(), webRunTS(), "create", []publishRecord{record}); err != nil {
			return err
		}
		saved = append(saved, uploadedFile{Name: finalName, Path: rel, Size: size})
		return nil
	})
	if errors.Is(err, errWebBusy) {
		item.rollback(store)
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if errors.Is(err, errInvalidPath) {
		item.rollback(store)
		writeJSONError(w, http.StatusBadRequest, "percorso non valido")
		return
	}
	if errors.Is(err, errWebNotFound) {
		item.rollback(store)
		writeJSONError(w, http.StatusNotFound, "cartella non trovata")
		return
	}
	if err != nil {
		item.rollback(store)
		logWebError("upload raw: publish", err)
		writeJSONError(w, http.StatusInternalServerError, "pubblicazione non riuscita")
		return
	}
	writeJSON(w, map[string]any{"saved": saved})
}

// handleWebUploadMultipart keeps the original multipart POST endpoint working
// for compatibility. A single request may stage at most WEB_MAX_UPLOAD_MB in
// total (bounded staging), each part is limited to WEB_MAX_UPLOAD_MB, and the
// chunk quota is enforced while staging and atomically before ingestion.
func (c *Context) handleWebUploadMultipart(w http.ResponseWriter, r *http.Request) {
	dirRel, err := normalizeUploadDir(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, "percorso non valido", http.StatusBadRequest)
		return
	}
	if _, err := c.resolveUploadDir(dirRel); err != nil {
		if errors.Is(err, errInvalidPath) {
			http.Error(w, "percorso non valido", http.StatusBadRequest)
		} else {
			http.Error(w, "cartella non trovata", http.StatusNotFound)
		}
		return
	}
	maxBytes := c.webMaxUploadBytes()
	totalLimit := maxBytes
	if r.ContentLength > totalLimit {
		http.Error(w, fmt.Sprintf("caricamento troppo grande: massimo %d MB per richiesta", totalLimit/(1024*1024)), http.StatusRequestEntityTooLarge)
		return
	}
	store, err := c.chunkStore()
	if err != nil {
		logWebError("upload multipart: store", err)
		http.Error(w, webStoreGenericMessage, http.StatusInternalServerError)
		return
	}
	quotaLimit := c.chunkQuotaLimitBytes()
	var quotaRemaining int64
	if quotaLimit > 0 {
		quotaRemaining, err = webChunkQuotaRemaining(store, quotaLimit)
		if err != nil {
			if errors.Is(err, errChunkQuotaExceeded) {
				http.Error(w, webQuotaMessage, http.StatusInsufficientStorage)
			} else {
				logWebError("upload multipart: quota", err)
				http.Error(w, webStoreGenericMessage, http.StatusInternalServerError)
			}
			return
		}
	}
	tmpDir := filepath.Join(c.StateDir, "chunks", "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		logWebError("upload multipart: tmp dir", err)
		http.Error(w, "caricamento non disponibile", http.StatusInternalServerError)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, totalLimit)
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "richiesta multipart non valida", http.StatusBadRequest)
		return
	}
	files := []stagedUpload{}
	defer func() {
		for _, item := range files {
			_ = os.Remove(item.tmp)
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
			http.Error(w, "caricamento interrotto o troppo grande", status)
			return
		}
		if part.FileName() == "" {
			continue
		}
		name := cleanUploadName(part.FileName())
		if name == "" {
			http.Error(w, "nome file non valido", http.StatusBadRequest)
			return
		}
		if len(files) >= webMaxUploadFiles {
			http.Error(w, "troppi file in una richiesta", http.StatusBadRequest)
			return
		}
		limitForPart := int64(maxBytes)
		if remainingTotal := totalLimit - stagedBytes; remainingTotal < limitForPart {
			limitForPart = remainingTotal
		}
		if quotaLimit > 0 {
			qrem := quotaRemaining - stagedBytes
			if qrem <= 0 {
				http.Error(w, webQuotaMessage, http.StatusInsufficientStorage)
				return
			}
			if qrem < limitForPart {
				limitForPart = qrem
			}
		}
		if limitForPart <= 0 {
			http.Error(w, "caricamento troppo grande", http.StatusRequestEntityTooLarge)
			return
		}
		tmp, err := os.CreateTemp(tmpDir, "web-upload-*")
		if err != nil {
			logWebError("upload multipart: temp file", err)
			http.Error(w, "caricamento non disponibile", http.StatusInternalServerError)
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
				logWebError("upload multipart: body", copyErr)
			} else {
				logWebError("upload multipart: close", closeErr)
			}
			http.Error(w, "caricamento interrotto o troppo grande", status)
			return
		}
		if written > maxBytes || stagedBytes+written > totalLimit {
			http.Error(w, "file o richiesta troppo grande", http.StatusRequestEntityTooLarge)
			return
		}
		if quotaLimit > 0 && stagedBytes+written > quotaRemaining {
			http.Error(w, webQuotaMessage, http.StatusInsufficientStorage)
			return
		}
		files[len(files)-1].size = written
		stagedBytes += written
	}
	if len(files) == 0 {
		http.Error(w, "nessun file ricevuto", http.StatusBadRequest)
		return
	}
	items, err := c.webIngestStaged(store, quotaLimit, files)
	if err != nil {
		if errors.Is(err, errChunkQuotaExceeded) {
			http.Error(w, webQuotaMessage, http.StatusInsufficientStorage)
		} else {
			logWebError("upload multipart: ingest", err)
			http.Error(w, webUploadGenericError, http.StatusInternalServerError)
		}
		return
	}
	rollbackItems := func() {
		for i := range items {
			items[i].rollback(store)
		}
	}
	saved := make([]uploadedFile, 0, len(items))
	err = c.withWebLease(webLeaseTimeout, func() error {
		dirAbs, err := c.resolveUploadDir(dirRel)
		if err != nil {
			if errors.Is(err, errInvalidPath) {
				return errInvalidPath
			}
			return errWebNotFound
		}
		taken := map[string]bool{}
		records := make([]publishRecord, 0, len(items))
		saved = saved[:0]
		now := time.Now().UnixNano()
		for _, item := range items {
			name, err := uniqueName(dirAbs, item.name, taken)
			if err != nil {
				return err
			}
			taken[name] = true
			rel := name
			if dirRel != "" {
				rel = dirRel + "/" + name
			}
			records = append(records, publishRecord{
				path: rel, digest: item.digest, size: strconv.FormatInt(item.size, 10),
				mtime: strconv.FormatInt(now, 10), causal: webDevice + ":1", chunks: item.chunks,
			})
			saved = append(saved, uploadedFile{Name: name, Path: rel, Size: item.size})
		}
		return c.publishChunkRecords(webDevice, webTxID(), webRunTS(), "create", records)
	})
	if errors.Is(err, errWebBusy) {
		rollbackItems()
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if errors.Is(err, errInvalidPath) {
		rollbackItems()
		http.Error(w, "percorso non valido", http.StatusBadRequest)
		return
	}
	if errors.Is(err, errWebNotFound) {
		rollbackItems()
		http.Error(w, "cartella non trovata", http.StatusNotFound)
		return
	}
	if err != nil {
		rollbackItems()
		logWebError("upload multipart: publish", err)
		http.Error(w, "pubblicazione non riuscita", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"saved": saved})
}

// withWebLease takes the global transfer lock for the web "device", the same
// way a client's lease does, so uploads never interleave with a sync.
func (c *Context) withWebLease(timeout time.Duration, fn func() error) error {
	if err := c.validateShareRoot(); err != nil {
		return err
	}
	p := c.paths()
	lock, err := os.OpenFile(p.Lock, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			return err
		}
		if time.Now().After(deadline) {
			return errWebBusy
		}
		time.Sleep(250 * time.Millisecond)
	}
	defer func() {
		_ = os.Remove(p.Owner)
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	}()
	if err := c.writeOwner(webDevice, "web", "", 0, 0); err != nil {
		return err
	}
	// A web mutation also waits for an interrupted publish/delete/rename to be
	// resolved. It holds the lease now, so it is the recovery owner.
	if err := c.withJournalLock(func() error {
		if err := c.recoverTxIntentsLocked(webDevice, nil); err != nil {
			return err
		}
		return c.recoverMutationIntentsLocked(webDevice)
	}); err != nil {
		return err
	}
	return fn()
}

var errWebBusy = errors.New("NAS occupato da un'altra sincronizzazione, riprova tra poco")

func webRunTS() string {
	now := time.Now().UTC()
	return now.Format("2006-01-02--15-04-05-") + fmt.Sprintf("%06d", now.Nanosecond()/1000) + "Z"
}

func webTxID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return "web-" + hex.EncodeToString(buf)
}

// --- search ---------------------------------------------------------------

type searchHit struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

func (c *Context) handleWebSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	needle := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len([]rune(needle)) < 2 {
		writeJSON(w, map[string]any{"hits": []searchHit{}, "truncated": false})
		return
	}
	rt := c.webRuntime()
	select {
	case rt.searchSem <- struct{}{}:
		defer func() { <-rt.searchSem }()
	case <-r.Context().Done():
		return
	}
	deadline := time.Now().Add(webSearchBudget)
	hits := []searchHit{}
	truncated := false
	errStop := errors.New("stop")
	_ = filepath.WalkDir(c.ShareRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if r.Context().Err() != nil {
			truncated = true
			return errStop
		}
		if path == c.ShareRoot {
			return nil
		}
		name := entry.Name()
		if internalNames[name] || name == ".sync-trash" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if time.Now().After(deadline) || len(hits) >= webSearchMaxResult {
			truncated = true
			return errStop
		}
		if !strings.Contains(strings.ToLower(name), needle) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(c.ShareRoot, path)
		if err != nil {
			return nil
		}
		hit := searchHit{Path: filepath.ToSlash(rel), Name: name, Kind: "FILE", MTime: info.ModTime().Unix()}
		if entry.IsDir() {
			hit.Kind = "DIR"
		} else if info.Mode().IsRegular() {
			hit.Size = info.Size()
		} else {
			return nil
		}
		hits = append(hits, hit)
		return nil
	})
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Kind != hits[j].Kind {
			return hits[i].Kind == "DIR"
		}
		return strings.ToLower(hits[i].Path) < strings.ToLower(hits[j].Path)
	})
	writeJSON(w, map[string]any{"hits": hits, "truncated": truncated})
}

// --- versions -------------------------------------------------------------

type fileVersion struct {
	Path   string `json:"path"`
	Suffix string `json:"suffix"`
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime"`
}

// handleWebVersions lists the previous versions of one file kept in
// .sync-trash (history) so they can be downloaded or restored.
func (c *Context) handleWebVersions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	relative := r.URL.Query().Get("path")
	if !validRelative(relative) {
		http.Error(w, "percorso non valido", http.StatusBadRequest)
		return
	}
	dir, base := filepath.Split(filepath.FromSlash(relative))
	trashBase := filepath.Join(c.ShareRoot, ".sync-trash")
	versions := []fileVersion{}
	trashInfo, err := os.Lstat(trashBase)
	if err == nil && trashInfo.IsDir() && trashInfo.Mode()&os.ModeSymlink == 0 {
		trashDir := trashBase
		if dir != "" && dir != "." {
			resolved, err := resolveRelativeNoSymlinks(c.ShareRoot, ".sync-trash/"+filepath.ToSlash(strings.TrimSuffix(dir, string(os.PathSeparator))))
			if err == nil {
				trashDir = resolved
			} else {
				trashDir = ""
			}
		}
		if trashDir != "" {
			entries, err := os.ReadDir(trashDir)
			if err == nil {
				for _, entry := range entries {
					name := entry.Name()
					match := historySuffix.FindStringSubmatch(name)
					if match == nil || strings.TrimSuffix(name, "-"+match[1]+match[2]) != base {
						continue
					}
					info, err := entry.Info()
					if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
						continue
					}
					versions = append(versions, fileVersion{
						Path:   filepath.ToSlash(filepath.Join(".sync-trash", dir, name)),
						Suffix: match[1] + match[2], Size: info.Size(), MTime: info.ModTime().Unix(),
					})
				}
			}
		}
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i].Suffix > versions[j].Suffix })
	writeJSON(w, versions)
}

// inlineTypes lists what the browser may display in the page. Everything else
// is always downloaded: serving user HTML/SVG inline would allow stored XSS.
var inlineTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif",
	".webp": "image/webp", ".pdf": "application/pdf", ".mp4": "video/mp4", ".webm": "video/webm",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".m4a": "audio/mp4", ".flac": "audio/flac",
	".wav": "audio/wav", ".txt": "text/plain; charset=utf-8", ".md": "text/plain; charset=utf-8",
}

// setDownloadHeaders chooses attachment or (for whitelisted types and only on
// request) inline display.
func setDownloadHeaders(w http.ResponseWriter, name string, inline bool) {
	disposition := "attachment"
	contentType := "application/octet-stream"
	if kind, ok := inlineTypes[strings.ToLower(filepath.Ext(name))]; ok && inline {
		disposition, contentType = "inline", kind
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
}
