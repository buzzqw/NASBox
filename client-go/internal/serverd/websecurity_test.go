package serverd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func webJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("JSON non valido: %v body=%q", err, rec.Body.String())
	}
	return out
}

func loginWebSession(t *testing.T, ctx *Context, remote, user, password string) (*http.Cookie, string, *httptest.ResponseRecorder) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"user": user, "password": password})
	req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if remote != "" {
		req.RemoteAddr = remote
	}
	rec := doWeb(ctx, req)
	if rec.Code != http.StatusOK {
		return nil, "", rec
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("payload login: %v", err)
	}
	csrf, _ := payload["csrf"].(string)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == webSessionCookie {
			return cookie, csrf, rec
		}
	}
	t.Fatalf("cookie %s mancante", webSessionCookie)
	return nil, "", rec
}

func sessionRequest(method, target string, cookie *http.Cookie, csrf string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Origin", "http://"+req.Host)
	req.Header.Set("X-NASBox-Web", "1")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	return req
}

func TestWebLoginSessionCookieCSRFAndLogout(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	handler := ctx.webHandler()

	anon := httptest.NewRecorder()
	handler.ServeHTTP(anon, httptest.NewRequest(http.MethodGet, "/api/session", nil))
	if anon.Code != http.StatusOK {
		t.Fatalf("session anonima: %d", anon.Code)
	}
	payload := webJSON(t, anon)
	if payload["auth_required"] != true || payload["authenticated"] != false || payload["writable"] != true || payload["csrf"] != "" {
		t.Fatalf("session anonima inattesa: %v", payload)
	}
	if payload["version"] == nil || payload["max_upload_bytes"] == nil || payload["can_share"] != true {
		t.Fatalf("campi sessione mancanti: %v", payload)
	}

	// Wrong password: 401 JSON, no native Basic prompt, no session cookie.
	badBody, _ := json.Marshal(map[string]string{"user": "andrea", "password": "sbagliata"})
	badReq := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(badBody))
	bad := httptest.NewRecorder()
	handler.ServeHTTP(bad, badReq)
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("login errato: %d", bad.Code)
	}
	if bad.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("/api/login non deve inviare WWW-Authenticate")
	}
	if len(bad.Result().Cookies()) != 0 {
		t.Fatalf("login errato non deve creare cookie")
	}

	cookie, csrf, rec := loginWebSession(t, ctx, "", "andrea", "segreta")
	if cookie == nil {
		t.Fatalf("login fallito: %d %s", rec.Code, rec.Body.String())
	}
	if csrf == "" || len(csrf) < 32 {
		t.Fatalf("csrf debole: %q", csrf)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Secure || cookie.MaxAge != int(webSessionAbsTTL/time.Second) {
		t.Fatalf("attributi cookie: %+v", cookie)
	}
	if len(cookie.Value) < 40 {
		t.Fatalf("session id troppo corto: %d", len(cookie.Value))
	}
	loginPayload := webJSON(t, rec)
	if loginPayload["authenticated"] != true || loginPayload["csrf"] != csrf {
		t.Fatalf("payload login: %v", loginPayload)
	}

	// Cookie alone authenticates /api/session and /api/*.
	withCookie := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	withCookie.AddCookie(cookie)
	sessRec := httptest.NewRecorder()
	handler.ServeHTTP(sessRec, withCookie)
	sess := webJSON(t, sessRec)
	if sess["authenticated"] != true || sess["csrf"] != csrf {
		t.Fatalf("sessione con cookie: %v", sess)
	}
	browse := httptest.NewRequest(http.MethodGet, "/api/browse", nil)
	browse.AddCookie(cookie)
	if rec := doWeb(ctx, browse); rec.Code != http.StatusOK {
		t.Fatalf("browse con sessione: %d %s", rec.Code, rec.Body.String())
	}

	// Mutations need the session-bound CSRF token and a same-origin/header check.
	okReq := sessionRequest(http.MethodPost, "/api/mkdir?path=&name=ConSessione", cookie, csrf)
	if rec := doWeb(ctx, okReq); rec.Code != http.StatusOK {
		t.Fatalf("mkdir con sessione+csrf: %d %s", rec.Code, rec.Body.String())
	}
	if info, err := os.Stat(filepath.Join(share, "ConSessione")); err != nil || !info.IsDir() {
		t.Fatalf("cartella non creata: %v", err)
	}
	noCSRF := sessionRequest(http.MethodPost, "/api/mkdir?path=&name=SenzaCSRF", cookie, "")
	noCSRF.Header.Del("X-CSRF-Token")
	if rec := doWeb(ctx, noCSRF); rec.Code != http.StatusForbidden {
		t.Fatalf("senza csrf: %d %s", rec.Code, rec.Body.String())
	}
	wrongCSRF := sessionRequest(http.MethodPost, "/api/mkdir?path=&name=CsrfSbagliato", cookie, "non-valido")
	if rec := doWeb(ctx, wrongCSRF); rec.Code != http.StatusForbidden {
		t.Fatalf("csrf errato: %d", rec.Code)
	}
	crossOrigin := sessionRequest(http.MethodPost, "/api/mkdir?path=&name=CrossOrigin", cookie, csrf)
	crossOrigin.Header.Set("Origin", "https://sito-malevolo.example")
	if rec := doWeb(ctx, crossOrigin); rec.Code != http.StatusForbidden {
		t.Fatalf("origin diverso: %d", rec.Code)
	}
	noOriginNoHeader := sessionRequest(http.MethodPost, "/api/mkdir?path=&name=NoOrigin", cookie, csrf)
	noOriginNoHeader.Header.Del("Origin")
	noOriginNoHeader.Header.Del("X-NASBox-Web")
	if rec := doWeb(ctx, noOriginNoHeader); rec.Code != http.StatusForbidden {
		t.Fatalf("senza Origin né X-NASBox-Web: %d", rec.Code)
	}
	noOriginWithHeader := sessionRequest(http.MethodPost, "/api/mkdir?path=&name=NoOriginOk", cookie, csrf)
	noOriginWithHeader.Header.Del("Origin")
	if rec := doWeb(ctx, noOriginWithHeader); rec.Code != http.StatusOK {
		t.Fatalf("senza Origin con X-NASBox-Web: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(share, "SenzaCSRF")); err == nil {
		t.Fatal("mkd ir senza csrf non deve creare nulla")
	}

	// Logout requires CSRF for the cookie session, revokes it and clears the cookie.
	logoutNoCSRF := sessionRequest(http.MethodPost, "/api/logout", cookie, "")
	if rec := doWeb(ctx, logoutNoCSRF); rec.Code != http.StatusForbidden {
		t.Fatalf("logout senza csrf: %d", rec.Code)
	}
	logoutReq := sessionRequest(http.MethodPost, "/api/logout", cookie, csrf)
	logout := doWeb(ctx, logoutReq)
	if logout.Code != http.StatusOK {
		t.Fatalf("logout: %d %s", logout.Code, logout.Body.String())
	}
	cleared := false
	for _, c := range logout.Result().Cookies() {
		if c.Name == webSessionCookie && c.Value == "" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("cookie di logout non cancellato: %v", logout.Result().Cookies())
	}
	afterSess := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	afterSess.AddCookie(cookie)
	after := httptest.NewRecorder()
	handler.ServeHTTP(after, afterSess)
	if webJSON(t, after)["authenticated"] != false {
		t.Fatalf("sessione ancora valida dopo logout")
	}
	afterInfo := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	afterInfo.AddCookie(cookie)
	if rec := doWeb(ctx, afterInfo); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie revocato accettato: %d", rec.Code)
	}
}

func TestWebSessionCookieSecure(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	// TLS request.
	body, _ := json.Marshal(map[string]string{"user": "andrea", "password": "segreta"})
	tlsReq := httptest.NewRequest(http.MethodPost, "https://nas.example.com/api/login", bytes.NewReader(body))
	if tlsReq.TLS == nil {
		t.Fatal("richiesta https senza TLS")
	}
	tlsRec := doWeb(ctx, tlsReq)
	if tlsRec.Code != http.StatusOK {
		t.Fatalf("login tls: %d %s", tlsRec.Code, tlsRec.Body.String())
	}
	found := false
	for _, c := range tlsRec.Result().Cookies() {
		if c.Name == webSessionCookie {
			found = true
			if !c.Secure {
				t.Fatalf("cookie TLS senza Secure: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("cookie TLS mancante")
	}
	// WEB_PUBLIC_URL https forces Secure even behind a TLS-terminating proxy.
	ctx.Config["WEB_PUBLIC_URL"] = "https://nas.example.com"
	_, _, rec := loginWebSession(t, ctx, "", "andrea", "segreta")
	if rec.Code != http.StatusOK {
		t.Fatalf("login public url: %d", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == webSessionCookie && !c.Secure {
			t.Fatalf("cookie con WEB_PUBLIC_URL https senza Secure: %+v", c)
		}
	}
}

func TestWebBasicAuthRemainsCompatible(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	index := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/", nil))
	if index.Code != http.StatusOK || strings.Contains(index.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("index non deve richiedere Basic: %d %q", index.Code, index.Header().Get("WWW-Authenticate"))
	}
	req := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	req.SetBasicAuth("andrea", "segreta")
	if rec := doWeb(ctx, req); rec.Code != http.StatusOK {
		t.Fatalf("Basic GET: %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.SetBasicAuth("andrea", "segreta")
	sess := webJSON(t, doWeb(ctx, req))
	if sess["authenticated"] != true || sess["csrf"] != "" {
		t.Fatalf("session Basic: %v", sess)
	}
	// Basic mutations keep working with X-NASBox-Web: 1 (no CSRF token needed).
	rec := doWeb(ctx, webMutationRequest(t, http.MethodPost, "/api/mkdir", map[string][]string{"path": {""}, "name": {"DaBasic"}}))
	if rec.Code != http.StatusOK {
		t.Fatalf("mkdir Basic: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(share, "DaBasic")); err != nil {
		t.Fatalf("cartella non creata: %v", err)
	}
	// No credentials: 401 without native Basic challenge.
	noAuth := httptest.NewRecorder()
	ctx.webHandler().ServeHTTP(noAuth, httptest.NewRequest(http.MethodGet, "/api/browse", nil))
	if noAuth.Code != http.StatusUnauthorized {
		t.Fatalf("senza credenziali: %d", noAuth.Code)
	}
}

func TestWebReadOnlyModeWithoutPassword(t *testing.T) {
	ctx, share := newWebTestContext(t, "")
	writeWebTestFile(t, share, "nota.txt", "x")
	handler := ctx.webHandler()
	sess := httptest.NewRecorder()
	handler.ServeHTTP(sess, httptest.NewRequest(http.MethodGet, "/api/session", nil))
	if sess.Code != http.StatusOK {
		t.Fatalf("session: %d", sess.Code)
	}
	payload := webJSON(t, sess)
	if payload["auth_required"] != false || payload["authenticated"] != true || payload["writable"] != false || payload["can_share"] != false || payload["csrf"] != "" {
		t.Fatalf("session sola lettura: %v", payload)
	}
	if rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/api/browse", nil)); rec.Code != http.StatusOK {
		t.Fatalf("lettura in sola lettura: %d", rec.Code)
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/login"},
		{http.MethodPost, "/api/logout"},
		{http.MethodPost, "/api/mkdir?path=&name=X"},
		{http.MethodPost, "/api/rename?path=nota.txt&name=b.txt"},
		{http.MethodPost, "/api/delete?path=nota.txt&confirm=1"},
		{http.MethodPost, "/api/restore?path=nota.txt&version=latest"},
		{http.MethodPost, "/api/share?path=nota.txt&days=7"},
		{http.MethodDelete, "/api/share?token=x"},
		{http.MethodPut, "/api/upload?path=&name=x.txt"},
		{http.MethodPost, "/api/upload?path="},
	} {
		rec := doWeb(ctx, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s in sola lettura: %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/api/share", nil)); rec.Code != http.StatusForbidden {
		t.Fatalf("lista share in sola lettura: %d", rec.Code)
	}
	if data, err := os.ReadFile(filepath.Join(share, "nota.txt")); err != nil || string(data) != "x" {
		t.Fatalf("file modificato in sola lettura: %q %v", data, err)
	}
}

func TestWebLoginRateLimitAndTrustProxy(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	attempt := func(remote, forwarded, password string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"user": "andrea", "password": password})
		req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
		req.RemoteAddr = remote
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		return doWeb(ctx, req)
	}
	for i := 0; i < webMaxFailures; i++ {
		if rec := attempt("203.0.113.5:1111", "", "no"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("tentativo %d: %d", i, rec.Code)
		}
	}
	blocked := attempt("203.0.113.5:2222", "", "segreta")
	if blocked.Code != http.StatusTooManyRequests || blocked.Header().Get("Retry-After") == "" {
		t.Fatalf("dopo 5 errori: %d Retry-After=%q", blocked.Code, blocked.Header().Get("Retry-After"))
	}
	if rec := attempt("203.0.113.6:1111", "", "segreta"); rec.Code != http.StatusOK {
		t.Fatalf("altro IP deve poter accedere: %d", rec.Code)
	}

	// Without WEB_TRUST_PROXY, X-Forwarded-For is ignored (all attempts share RemoteAddr).
	untrusted, _ := newWebTestContext(t, "segreta")
	// With WEB_TRUST_PROXY=true the left-most X-Forwarded-For is used.
	trusted, _ := newWebTestContext(t, "segreta")
	trusted.Config["WEB_TRUST_PROXY"] = "true"
	proxyAttempt := func(c *Context, forwarded, password string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"user": "andrea", "password": password})
		req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
		req.RemoteAddr = "10.0.0.2:4444"
		req.Header.Set("X-Forwarded-For", forwarded+", 10.0.0.9")
		return doWeb(c, req)
	}
	for i := 0; i < webMaxFailures; i++ {
		if rec := proxyAttempt(untrusted, fmt.Sprintf("198.51.100.%d", i+1), "no"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("untrusted %d: %d", i, rec.Code)
		}
	}
	if rec := proxyAttempt(untrusted, "198.51.100.200", "segreta"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("senza WEB_TRUST_PROXY deve contare il peer: %d", rec.Code)
	}
	for i := 0; i < webMaxFailures; i++ {
		if rec := proxyAttempt(trusted, "198.51.100.50", "no"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("trusted %d: %d", i, rec.Code)
		}
	}
	if rec := proxyAttempt(trusted, "198.51.100.50", "segreta"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("stesso XFF deve essere bloccato: %d", rec.Code)
	}
	if rec := proxyAttempt(trusted, "198.51.100.51", "segreta"); rec.Code != http.StatusOK {
		t.Fatalf("XFF diverso deve poter accedere: %d", rec.Code)
	}
}

func TestWebSessionCapTTLAndEpochInvalidation(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	rt := ctx.webRuntime()
	var cookies []*http.Cookie
	for i := 0; i < webSessionMax+6; i++ {
		cookie, _, rec := loginWebSession(t, ctx, "", "andrea", "segreta")
		if cookie == nil {
			t.Fatalf("login %d: %d %s", i, rec.Code, rec.Body.String())
		}
		cookies = append(cookies, cookie)
	}
	if got := rt.sessions.count(); got != webSessionMax {
		t.Fatalf("sessioni: %d, atteso %d", got, webSessionMax)
	}
	oldReq := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	oldReq.AddCookie(cookies[0])
	if rec := doWeb(ctx, oldReq); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sessione più vecchia non eliminata: %d", rec.Code)
	}
	newest := cookies[len(cookies)-1]
	newReq := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	newReq.AddCookie(newest)
	if rec := doWeb(ctx, newReq); rec.Code != http.StatusOK {
		t.Fatalf("sessione più recente non valida: %d", rec.Code)
	}

	// Idle TTL: lastSeen older than 12h invalidates the session.
	key := sha256Key(newest.Value)
	rt.sessions.mu.Lock()
	rt.sessions.sessions[key].lastSeen = time.Now().Add(-webSessionIdleTTL - time.Minute)
	rt.sessions.mu.Unlock()
	if rec := doWeb(ctx, newReq); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sessione idle non scaduta: %d", rec.Code)
	}

	// Absolute TTL: created older than 7d invalidates even with recent activity.
	cookie2, csrf2, rec2 := loginWebSession(t, ctx, "", "andrea", "segreta")
	if cookie2 == nil {
		t.Fatalf("login2: %d", rec2.Code)
	}
	key2 := sha256Key(cookie2.Value)
	rt.sessions.mu.Lock()
	rt.sessions.sessions[key2].created = time.Now().Add(-webSessionAbsTTL - time.Minute)
	rt.sessions.mu.Unlock()
	req2 := sessionRequest(http.MethodPost, "/api/mkdir?path=&name=DopoTTL", cookie2, csrf2)
	if rec := doWeb(ctx, req2); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sessione oltre TTL assoluto: %d", rec.Code)
	}

	// Epoch invalidation on password change.
	liveCookie, liveCSRF, rec3 := loginWebSession(t, ctx, "", "andrea", "segreta")
	if liveCookie == nil {
		t.Fatalf("login3: %d", rec3.Code)
	}
	ctx.Config["WEB_PASSWORD"] = "nuova-password"
	liveReq := sessionRequest(http.MethodPost, "/api/mkdir?path=&name=VecchiaSessione", liveCookie, liveCSRF)
	if rec := doWeb(ctx, liveReq); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sessione non invalidata dopo cambio password: %d", rec.Code)
	}
	if rt.sessions.count() != 0 {
		t.Fatalf("sessioni residue dopo cambio password: %d", rt.sessions.count())
	}
	if _, _, rec := loginWebSession(t, ctx, "", "andrea", "segreta"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("vecchia password ancora accettata: %d", rec.Code)
	}
	if c, _, rec := loginWebSession(t, ctx, "", "andrea", "nuova-password"); c == nil {
		t.Fatalf("nuova password rifiutata: %d %s", rec.Code, rec.Body.String())
	}
	// User change also invalidates.
	curCookie, _, _ := loginWebSession(t, ctx, "", "andrea", "nuova-password")
	ctx.Config["WEB_USER"] = "altro"
	reqUser := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	reqUser.AddCookie(curCookie)
	if rec := doWeb(ctx, reqUser); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sessione non invalidata dopo cambio utente: %d", rec.Code)
	}
}

func sha256Key(token string) [32]byte {
	return sha256.Sum256([]byte(token))
}

func TestWebGuardIsBoundedAndSweeps(t *testing.T) {
	g := &webGuard{}
	now := time.Now()
	for i := 0; i < webGuardMaxEntries+2500; i++ {
		g.fail(fmt.Sprintf("198.51.%d.%d", (i/250)%250, i%250), now)
	}
	g.mu.Lock()
	size := len(g.fails)
	g.mu.Unlock()
	if size > webGuardMaxEntries {
		t.Fatalf("guard non limitato: %d voci", size)
	}
	// Expired failures do not block.
	g2 := &webGuard{}
	old := now.Add(-webFailureWindow - time.Minute)
	for i := 0; i < webMaxFailures; i++ {
		g2.fail("203.0.113.77", old)
	}
	if g2.blocked("203.0.113.77", now) {
		t.Fatal("failure scadute non devono bloccare")
	}
	if g2.blocked("203.0.113.77", now) {
		t.Fatal("guard ancora bloccato")
	}
}
