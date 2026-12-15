package serverd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shareRequest(method, query string) *http.Request {
	req := httptest.NewRequest(method, "/api/share?"+query, nil)
	req.SetBasicAuth("andrea", "segreta")
	req.Header.Set("X-NASBox-Web", "1")
	return req
}

func createShare(t *testing.T, ctx *Context, path, days string) shareView {
	t.Helper()
	rec := doWeb(ctx, shareRequest(http.MethodPost, "path="+path+"&days="+days))
	if rec.Code != http.StatusOK {
		t.Fatalf("creazione link: %d %s", rec.Code, rec.Body.String())
	}
	var view shareView
	if err := jsonDecode(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestShareLinkDownloadsWithoutPasswordThenExpiresAndRevokes(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.MkdirAll(filepath.Join(share, "Doc"), 0o700)
	_ = os.WriteFile(filepath.Join(share, "Doc", "contratto.pdf"), []byte("contenuto"), 0o600)

	view := createShare(t, ctx, "Doc/contratto.pdf", "7")
	if !strings.HasPrefix(view.URL, "http://example.com/s/") || len(view.Token) < 30 {
		t.Fatalf("link inatteso: %+v", view)
	}
	// Chiunque lo scarica, senza password, sempre come allegato.
	rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+view.Token, nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "contenuto" {
		t.Fatalf("download pubblico: %d %q", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("il link deve servire un allegato: %v", rec.Header())
	}
	// Il contatore dei download sale e l'elenco lo mostra.
	list := doWeb(ctx, shareRequest(http.MethodGet, ""))
	if !strings.Contains(list.Body.String(), `"downloads":1`) {
		t.Fatalf("elenco: %s", list.Body.String())
	}
	// Revoca: poi 404.
	if rec := doWeb(ctx, shareRequest(http.MethodDelete, "token="+view.Token)); rec.Code != http.StatusOK {
		t.Fatalf("revoca: %d", rec.Code)
	}
	if rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+view.Token, nil)); rec.Code != http.StatusNotFound {
		t.Fatalf("link revocato: %d", rec.Code)
	}
}

func TestShareLinkExpiryAndSafetyRules(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("a"), 0o600)
	_ = os.Mkdir(filepath.Join(share, "cartella"), 0o700)

	// Un link scaduto sparisce.
	store := ctx.shares()
	token, _, err := store.create("a.txt", 1, time.Now().Add(-48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+token, nil)); rec.Code != http.StatusNotFound {
		t.Fatalf("link scaduto: %d", rec.Code)
	}
	// Solo file reali, mai cartelle, mai percorsi interni o fuori dalla share.
	for query, want := range map[string]int{
		"path=cartella&days=7":        http.StatusBadRequest,
		"path=../fuori&days=7":        http.StatusBadRequest,
		"path=.sync-trash/x&days=7":   http.StatusBadRequest,
		"path=inesistente.txt&days=7": http.StatusNotFound,
		"path=a.txt&days=999":         http.StatusBadRequest,
	} {
		if rec := doWeb(ctx, shareRequest(http.MethodPost, query)); rec.Code != want {
			t.Fatalf("%s: %d, atteso %d", query, rec.Code, want)
		}
	}
	// Senza password né creazione né elenco; senza header anti-CSRF niente scrittura.
	open, openShare := newWebTestContext(t, "")
	_ = os.WriteFile(filepath.Join(openShare, "a.txt"), []byte("a"), 0o600)
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		req := httptest.NewRequest(method, "/api/share?path=a.txt&days=7", nil)
		if rec := doWeb(open, req); rec.Code != http.StatusForbidden {
			t.Fatalf("%s senza password: %d", method, rec.Code)
		}
	}
	noHeader := shareRequest(http.MethodPost, "path=a.txt&days=7")
	noHeader.Header.Del("X-NASBox-Web")
	if rec := doWeb(ctx, noHeader); rec.Code != http.StatusForbidden {
		t.Fatalf("senza header anti-CSRF: %d", rec.Code)
	}
}

func TestShareTokenGuessingIsRateLimitedAndSymlinkedFilesRefused(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	outside := filepath.Join(t.TempDir(), "segreto.txt")
	_ = os.WriteFile(outside, []byte("segreto"), 0o600)
	_ = os.WriteFile(filepath.Join(share, "reale.txt"), []byte("x"), 0o600)
	view := createShare(t, ctx, "reale.txt", "7")
	// Il file viene poi sostituito da un symlink fuori dalla share: mai servito.
	_ = os.Remove(filepath.Join(share, "reale.txt"))
	_ = os.Symlink(outside, filepath.Join(share, "reale.txt"))
	if rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+view.Token, nil)); rec.Code != http.StatusNotFound {
		t.Fatalf("symlink servito: %d %q", rec.Code, rec.Body.String())
	}
	handler := ctx.webHandler()
	for i := 0; i < webMaxFailures; i++ {
		req := httptest.NewRequest(http.MethodGet, "/s/"+strings.Repeat("x", 32), nil)
		req.RemoteAddr = "198.51.100.7:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("tentativo %d: %d", i, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/s/"+strings.Repeat("y", 32), nil)
	req.RemoteAddr = "198.51.100.7:1234"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("dopo troppi tentativi: %d", rec.Code)
	}
}

func createShareKind(t *testing.T, ctx *Context, path, kind, password string) shareView {
	t.Helper()
	query := "path=" + path + "&days=7&kind=" + kind
	var req *http.Request
	if password != "" {
		form := "password=" + password
		req = httptest.NewRequest(http.MethodPost, "/api/share?"+query, strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(http.MethodPost, "/api/share?"+query, nil)
	}
	req.SetBasicAuth("andrea", "segreta")
	req.Header.Set("X-NASBox-Web", "1")
	rec := doWeb(ctx, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("creazione link %s: %d %s", kind, rec.Code, rec.Body.String())
	}
	var view shareView
	if err := jsonDecode(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Kind != kind {
		t.Fatalf("kind = %q, want %q", view.Kind, kind)
	}
	return view
}

func TestShareFolderLinkBrowsesAndDownloadsWithin(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.MkdirAll(filepath.Join(share, "Cart", "sub"), 0o700)
	_ = os.WriteFile(filepath.Join(share, "Cart", "top.txt"), []byte("top"), 0o600)
	_ = os.WriteFile(filepath.Join(share, "Cart", "sub", "inner.txt"), []byte("inner"), 0o600)

	view := createShareKind(t, ctx, "Cart", "folder", "")
	rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+view.Token, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "top.txt") || !strings.Contains(rec.Body.String(), "sub/") {
		t.Fatalf("listing: %d %q", rec.Code, rec.Body.String())
	}
	rec = doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+view.Token+"?p=sub%2Finner.txt", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "inner" {
		t.Fatalf("inner download: %d %q", rec.Code, rec.Body.String())
	}
	// Escape from the linked folder is refused.
	rec = doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+view.Token+"?p=%2E%2E%2Ffuori.txt", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("escape must be 404, got %d", rec.Code)
	}
}

func TestSharePasswordLinkGatesAccess(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "protetto.txt"), []byte("segreto"), 0o600)

	view := createShareKind(t, ctx, "protetto.txt", "file", "apriti")
	if !view.HasPassword {
		t.Fatal("view must report has_password")
	}
	if strings.Contains(view.URL, "apriti") {
		t.Fatal("password must never appear in the URL")
	}
	rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+view.Token, nil))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("no auth must challenge: %d", rec.Code)
	}
	wrong := httptest.NewRequest(http.MethodGet, "/s/"+view.Token, nil)
	wrong.SetBasicAuth("chiunque", "sbagliata")
	if rec := doWeb(ctx, wrong); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", rec.Code)
	}
	right := httptest.NewRequest(http.MethodGet, "/s/"+view.Token, nil)
	right.SetBasicAuth("chiunque", "apriti")
	if rec := doWeb(ctx, right); rec.Code != http.StatusOK || rec.Body.String() != "segreto" {
		t.Fatalf("right password: %d %q", rec.Code, rec.Body.String())
	}
}

func TestShareUploadOnlyLinkReceivesFiles(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.MkdirAll(filepath.Join(share, "drop"), 0o700)
	view := createShareKind(t, ctx, "drop", "upload", "")

	form := httptest.NewRequest(http.MethodGet, "/s/"+view.Token, nil)
	rec := doWeb(ctx, form)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "multipart/form-data") {
		t.Fatalf("upload form: %d %q", rec.Code, rec.Body.String())
	}

	var body strings.Builder
	body.WriteString("--BOUNDARY\r\nContent-Disposition: form-data; name=\"file\"; filename=\"nota.txt\"\r\nContent-Type: text/plain\r\n\r\nciao\r\n--BOUNDARY--\r\n")
	post := httptest.NewRequest(http.MethodPost, "/s/"+view.Token, strings.NewReader(body.String()))
	post.Header.Set("Content-Type", "multipart/form-data; boundary=BOUNDARY")
	rec = doWeb(ctx, post)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "nota.txt") {
		t.Fatalf("upload post: %d %q", rec.Code, rec.Body.String())
	}
	content, err := os.ReadFile(filepath.Join(share, "drop", "nota.txt"))
	if err != nil || string(content) != "ciao" {
		t.Fatalf("file ricevuto: %q err=%v", content, err)
	}
	list := doWeb(ctx, shareRequest(http.MethodGet, ""))
	if !strings.Contains(list.Body.String(), `"uploads":1`) {
		t.Fatalf("uploads counter in list: %s", list.Body.String())
	}
	// A GET on an upload link must never download the folder contents.
	if strings.Contains(rec.Body.String(), "ciao") {
		t.Fatal("upload response must not echo file content")
	}
}

func jsonDecode(data []byte, into any) error { return json.Unmarshal(data, into) }

func listSharesAPI(t *testing.T, ctx *Context) []shareView {
	t.Helper()
	rec := doWeb(ctx, shareRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("lista share: %d %s", rec.Code, rec.Body.String())
	}
	var views []shareView
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil {
		t.Fatalf("lista share JSON: %v body=%q", err, rec.Body.String())
	}
	return views
}

func TestShareFolderHidesInternalNamesAtRootAndNested(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.MkdirAll(filepath.Join(share, "Cart", "sub"), 0o700)
	_ = os.WriteFile(filepath.Join(share, "Cart", "top.txt"), []byte("top"), 0o600)
	_ = os.WriteFile(filepath.Join(share, "Cart", "sub", "inner.txt"), []byte("inner"), 0o600)
	for _, relative := range []string{
		".sync-trash/secret.txt", ".nasbox-staging/st.txt", ".nasbox-root/root.txt",
		".sync-partial/part.txt", "@eaDir/thumb.txt",
		"sub/.sync-trash/secret2.txt", "sub/.nasbox-root/root2.txt",
	} {
		full := filepath.Join(share, "Cart", filepath.FromSlash(relative))
		_ = os.MkdirAll(filepath.Dir(full), 0o700)
		_ = os.WriteFile(full, []byte("nascosto"), 0o600)
	}
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "esterno.txt"), []byte("esterno"), 0o600)
	_ = os.Symlink(outside, filepath.Join(share, "Cart", "collegamento"))

	view := createShareKind(t, ctx, "Cart", "folder", "")
	body := func(path string, ipIndex int) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/s/"+view.Token+path, nil)
		req.RemoteAddr = fmt.Sprintf("198.51.100.%d:4321", ipIndex+1)
		rec := doWeb(ctx, req)
		return rec.Code, rec.Body.String()
	}
	code, root := body("", 0)
	if code != http.StatusOK {
		t.Fatalf("listing radice: %d", code)
	}
	for _, needed := range []string{"top.txt", "sub/", `href="` + webAssetURL("app.css") + `"`} {
		if !strings.Contains(root, needed) {
			t.Fatalf("listing radice senza %q: %q", needed, root)
		}
	}
	for _, forbidden := range []string{".sync-trash", ".nasbox-staging", ".nasbox-root", ".sync-partial", "@eaDir", "secret.txt", "esterno.txt", "collegamento"} {
		if strings.Contains(root, forbidden) {
			t.Fatalf("listing radice espone %q", forbidden)
		}
	}
	code, sub := body("?p=sub", 1)
	if code != http.StatusOK || !strings.Contains(sub, "inner.txt") {
		t.Fatalf("listing sub: %d %q", code, sub)
	}
	for _, forbidden := range []string{".sync-trash", ".nasbox-root", "secret2.txt", "root2.txt"} {
		if strings.Contains(sub, forbidden) {
			t.Fatalf("listing sub espone %q", forbidden)
		}
	}
	for i, target := range []string{
		".sync-trash/secret.txt", ".nasbox-staging/st.txt", ".nasbox-root/root.txt",
		".sync-partial/part.txt", "@eaDir/thumb.txt", "sub/.sync-trash/secret2.txt",
		"sub/.nasbox-root/root2.txt", "collegamento/esterno.txt", "..%2Ffuori.txt",
	} {
		code, body := body("?p="+url.QueryEscape(target), i+2)
		if code != http.StatusNotFound {
			t.Fatalf("sottopercorso interno %q: %d, atteso 404 (%q)", target, code, body)
		}
		if strings.Contains(body, "nascosto") || strings.Contains(body, "esterno") {
			t.Fatalf("contenuto interno servito per %q", target)
		}
	}
	// Creating links to internal paths is refused for every kind.
	for _, query := range []string{
		"path=.sync-trash&kind=folder&days=7",
		"path=.nasbox-staging&kind=upload&days=7",
		"path=.nasbox-root&kind=file&days=7",
	} {
		if rec := doWeb(ctx, shareRequest(http.MethodPost, query)); rec.Code != http.StatusBadRequest {
			t.Fatalf("link interno %q: %d %s", query, rec.Code, rec.Body.String())
		}
	}
}

func TestShareCountersIgnoreHeadRangeDedupeAndDebounce(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("contenuto-file"), 0o600)
	view := createShare(t, ctx, "a.txt", "7")
	store := ctx.shares()
	diskDownloads := func() int {
		data, err := os.ReadFile(filepath.Join(ctx.StateDir, "share-links.json"))
		if err != nil {
			t.Fatal(err)
		}
		var links map[string]shareLink
		if err := json.Unmarshal(data, &links); err != nil {
			t.Fatal(err)
		}
		return links[view.Token].Downloads
	}
	downloads := func() int {
		for _, v := range listSharesAPI(t, ctx) {
			if v.Token == view.Token {
				return v.Downloads
			}
		}
		t.Fatal("link assente")
		return 0
	}
	get := func(method, ip, rangeHeader string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/s/"+view.Token, nil)
		req.RemoteAddr = ip + ":5555"
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		return doWeb(ctx, req)
	}
	if rec := get(http.MethodHead, "203.0.113.10", ""); rec.Code != http.StatusOK {
		t.Fatalf("HEAD: %d", rec.Code)
	}
	if rec := get(http.MethodGet, "203.0.113.10", "bytes=0-2"); rec.Code != http.StatusPartialContent || rec.Body.String() != "con" {
		t.Fatalf("Range: %d %q", rec.Code, rec.Body.String())
	}
	if got := downloads(); got != 0 {
		t.Fatalf("HEAD/Range non devono contare: %d", got)
	}
	if got := diskDownloads(); got != 0 {
		t.Fatalf("contatore su disco prima del download: %d", got)
	}
	if rec := get(http.MethodGet, "203.0.113.10", ""); rec.Code != http.StatusOK || rec.Body.String() != "contenuto-file" {
		t.Fatalf("GET pieno: %d %q", rec.Code, rec.Body.String())
	}
	// Same requester, same day: not counted again.
	get(http.MethodGet, "203.0.113.10", "")
	if got := downloads(); got != 1 {
		t.Fatalf("dedupe stesso IP/giorno: %d", got)
	}
	// Different requester: counted once.
	get(http.MethodGet, "203.0.113.11", "")
	get(http.MethodGet, "203.0.113.11", "bytes=1-3")
	if got := downloads(); got != 2 {
		t.Fatalf("secondo IP: %d", got)
	}
	// Counters stay in memory (no fsync per download) until the debounced flush.
	if got := diskDownloads(); got != 0 {
		t.Fatalf("flush non differito: disco=%d", got)
	}
	store.flush()
	if got := diskDownloads(); got != 2 {
		t.Fatalf("flush contatori: %d", got)
	}
	// Daily dedupe logic across day boundary.
	now := time.Now()
	if !store.recordDownloadOnce(view.Token, "198.51.100.99", now) {
		t.Fatal("primo download del giorno non contato")
	}
	if store.recordDownloadOnce(view.Token, "198.51.100.99", now) {
		t.Fatal("stesso IP/giorno contato due volte")
	}
	if !store.recordDownloadOnce(view.Token, "198.51.100.99", now.Add(24*time.Hour)) {
		t.Fatal("giorno successivo non contato")
	}
	store.flush()
	if got := diskDownloads(); got != 4 {
		t.Fatalf("contatori dopo dedupe giornaliero: %d", got)
	}
	// Audit log: only full GETs are appended, never the token in clear.
	logData, err := os.ReadFile(filepath.Join(ctx.StateDir, "share-downloads.log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(logData)), "\n")
	if len(lines) != 3 {
		t.Fatalf("righe log download: %d %q", len(lines), string(logData))
	}
	if strings.Contains(string(logData), view.Token) {
		t.Fatal("il token non deve comparire nel log")
	}
	if info, err := os.Stat(filepath.Join(ctx.StateDir, "share-downloads.log")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("permessi log: %v %v", info, err)
	}
}

func TestSharePasswordPBKDF2AndLegacyUpgrade(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "protetto.txt"), []byte("segreto"), 0o600)
	view := createShareKind(t, ctx, "protetto.txt", "file", "apriti")
	store := ctx.shares()
	store.mu.Lock()
	link := store.links[view.Token]
	store.mu.Unlock()
	if !strings.HasPrefix(link.PassHash, "pbkdf2$120000$") || link.PassSalt != "" {
		t.Fatalf("hash non PBKDF2 versionato: salt=%q hash=%q", link.PassSalt, link.PassHash)
	}
	parts := strings.Split(link.PassHash, "$")
	if len(parts) != 4 || len(parts[2]) != 32 || len(parts[3]) != 64 {
		t.Fatalf("formato hash inatteso: %q", link.PassHash)
	}
	if !link.passwordOK("apriti") || link.passwordOK("sbagliata") || link.passwordOK("") {
		t.Fatal("verifica PBKDF2 errata")
	}
	if link.legacyPassword() {
		t.Fatal("un hash PBKDF2 non è legacy")
	}

	// Legacy salted-SHA256 link (as written by previous versions).
	legacyToken := "legacytoken1234567890abcdef"
	salt := "00112233445566778899aabbccddeeff"
	store.mu.Lock()
	store.links[legacyToken] = shareLink{
		Path: "protetto.txt", Kind: shareKindFile, Created: time.Now().Unix(),
		PassSalt: salt, PassHash: legacySharePasswordHash(salt, "vecchia"),
	}
	if err := store.saveLocked(); err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	store.mu.Unlock()

	req := func(password, ip string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/s/"+legacyToken, nil)
		r.RemoteAddr = ip + ":9999"
		if password != "" {
			r.SetBasicAuth("chiunque", password)
		}
		return doWeb(ctx, r)
	}
	wrong := req("sbagliata", "198.51.100.1")
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("password legacy sbagliata: %d", wrong.Code)
	}
	if realm := wrong.Header().Get("WWW-Authenticate"); !strings.Contains(realm, `Basic realm="NASBox Share"`) {
		t.Fatalf("realm share inatteso: %q", realm)
	}
	right := req("vecchia", "198.51.100.2")
	if right.Code != http.StatusOK || right.Body.String() != "segreto" {
		t.Fatalf("password legacy corretta: %d %q", right.Code, right.Body.String())
	}
	// Successful legacy access transparently upgrades the stored hash.
	upgraded, ok := store.peek(legacyToken, time.Now())
	if !ok || !strings.HasPrefix(upgraded.PassHash, "pbkdf2$") || upgraded.PassSalt != "" {
		t.Fatalf("hash legacy non aggiornato: %+v", upgraded)
	}
	if !upgraded.passwordOK("vecchia") || upgraded.passwordOK("sbagliata") {
		t.Fatal("verifica dopo upgrade errata")
	}
	if rec := req("vecchia", "198.51.100.3"); rec.Code != http.StatusOK || rec.Body.String() != "segreto" {
		t.Fatalf("accesso dopo upgrade: %d %q", rec.Code, rec.Body.String())
	}
	if rec := req("sbagliata", "198.51.100.4"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("password errata dopo upgrade: %d", rec.Code)
	}
	// The upgrade is persisted on disk.
	data, err := os.ReadFile(filepath.Join(ctx.StateDir, "share-links.json"))
	if err != nil {
		t.Fatal(err)
	}
	var disk map[string]shareLink
	if err := json.Unmarshal(data, &disk); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(disk[legacyToken].PassHash, "pbkdf2$") {
		t.Fatalf("upgrade non persistito: %q", disk[legacyToken].PassHash)
	}
}

func TestShareCreationValidationExpiryAndMethods(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("a"), 0o600)
	_ = os.Mkdir(filepath.Join(share, "Cart"), 0o700)

	post := func(query, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/share?"+query, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-NASBox-Web", "1")
		req.SetBasicAuth("andrea", "segreta")
		return doWeb(ctx, req)
	}
	// kind=auto detects file/folder.
	var autoFile, autoDir shareView
	if rec := post("path=a.txt&days=7&kind=auto", ""); rec.Code != http.StatusOK {
		t.Fatalf("auto file: %d %s", rec.Code, rec.Body.String())
	} else if err := json.Unmarshal(rec.Body.Bytes(), &autoFile); err != nil || autoFile.Kind != shareKindFile {
		t.Fatalf("auto file view: %v %+v", err, autoFile)
	}
	if rec := post("path=Cart&days=7&kind=auto", ""); rec.Code != http.StatusOK {
		t.Fatalf("auto cartella: %d %s", rec.Code, rec.Body.String())
	} else if err := json.Unmarshal(rec.Body.Bytes(), &autoDir); err != nil || autoDir.Kind != shareKindFolder {
		t.Fatalf("auto cartella view: %v %+v", err, autoDir)
	}
	for query, want := range map[string]int{
		"path=a.txt&days=7&kind=folder":        http.StatusBadRequest,
		"path=a.txt&days=7&kind=upload":        http.StatusBadRequest,
		"path=Cart&days=7&kind=file":           http.StatusBadRequest,
		"path=../fuori&days=7":                 http.StatusBadRequest,
		"path=a.txt&days=8":                    http.StatusBadRequest,
		"path=a.txt&expires_at=1":              http.StatusBadRequest,
		"path=a.txt&expires_at=99999999999999": http.StatusBadRequest,
		"path=inesistente&days=7":              http.StatusNotFound,
		"path=a.txt%2Fb&days=7":                http.StatusNotFound,
	} {
		if rec := post(query, ""); rec.Code != want {
			t.Fatalf("%s: %d, atteso %d (%s)", query, rec.Code, want, rec.Body.String())
		}
	}
	// Password policy: min 4 chars, only from the POST body.
	if rec := post("path=a.txt&days=7", "password=abc"); rec.Code != http.StatusBadRequest {
		t.Fatalf("password corta: %d", rec.Code)
	}
	if rec := post("path=a.txt&days=7&password=abcd", ""); rec.Code != http.StatusOK {
		t.Fatalf("password in query non deve essere accettata come password: %d", rec.Code)
	}
	var noPass shareView
	rec := post("path=a.txt&days=7", "password=abcd")
	if rec.Code != http.StatusOK {
		t.Fatalf("password valida: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &noPass)
	if !noPass.HasPassword || strings.Contains(noPass.URL, "abcd") {
		t.Fatalf("password view: %+v", noPass)
	}
	// Custom expiry timestamp.
	expiresAt := time.Now().Add(36 * time.Hour).Unix()
	rec = post(fmt.Sprintf("path=a.txt&expires_at=%d", expiresAt), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scadenza personalizzata: %d %s", rec.Code, rec.Body.String())
	}
	var custom shareView
	_ = json.Unmarshal(rec.Body.Bytes(), &custom)
	if custom.Expires != expiresAt {
		t.Fatalf("expires = %d, atteso %d", custom.Expires, expiresAt)
	}

	// Method handling and explicit webWritable guards.
	for _, method := range []string{http.MethodPatch, http.MethodPut} {
		req := httptest.NewRequest(method, "/api/share", nil)
		req.Header.Set("X-NASBox-Web", "1")
		req.SetBasicAuth("andrea", "segreta")
		rec := doWeb(ctx, req)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, POST, DELETE" {
			t.Fatalf("%s /api/share: %d Allow=%q", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	if rec := doWeb(ctx, shareRequest(http.MethodDelete, "token=inesistente")); rec.Code != http.StatusNotFound {
		t.Fatalf("revoca token inesistente: %d", rec.Code)
	}
	if rec := doWeb(ctx, shareRequest(http.MethodDelete, "token="+custom.Token)); rec.Code != http.StatusOK {
		t.Fatalf("revoca: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doWeb(ctx, shareRequest(http.MethodDelete, "token="+custom.Token)); rec.Code != http.StatusNotFound {
		t.Fatalf("doppia revoca: %d", rec.Code)
	}
	open, _ := newWebTestContext(t, "")
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPost} {
		if rec := doWeb(open, httptest.NewRequest(method, "/api/share?path=a.txt&token=x", nil)); rec.Code != http.StatusForbidden {
			t.Fatalf("%s /api/share senza password: %d", method, rec.Code)
		}
	}
}

func TestSharePublicPagesUploadGuardsAndExpiredPage(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("contenuto-file"), 0o600)
	_ = os.MkdirAll(filepath.Join(share, "Cart"), 0o700)
	_ = os.WriteFile(filepath.Join(share, "Cart", "top.txt"), []byte("top"), 0o600)
	_ = os.MkdirAll(filepath.Join(share, "drop"), 0o700)
	fileView := createShareKind(t, ctx, "a.txt", "file", "")
	folderView := createShareKind(t, ctx, "Cart", "folder", "")
	uploadView := createShareKind(t, ctx, "drop", "upload", "")

	// File link: browser navigation gets a landing page, ?download=1 gets bytes.
	pageReq := httptest.NewRequest(http.MethodGet, "/s/"+fileView.Token, nil)
	pageReq.Header.Set("Accept", "text/html,application/xhtml+xml")
	pageRec := doWeb(ctx, pageReq)
	if pageRec.Code != http.StatusOK || !strings.Contains(pageRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("landing file: %d %q", pageRec.Code, pageRec.Header().Get("Content-Type"))
	}
	page := pageRec.Body.String()
	for _, needed := range []string{"a.txt", "?download=1", `href="` + webAssetURL("app.css") + `"`, "Scarica file"} {
		if !strings.Contains(page, needed) {
			t.Fatalf("landing senza %q: %q", needed, page)
		}
	}
	for _, forbidden := range []string{"contenuto-file", "style=", "onclick="} {
		if strings.Contains(page, forbidden) {
			t.Fatalf("landing contiene %q", forbidden)
		}
	}
	if pageRec.Header().Get("Content-Security-Policy") != webCSP {
		t.Fatalf("CSP landing: %q", pageRec.Header().Get("Content-Security-Policy"))
	}
	dlReq := httptest.NewRequest(http.MethodGet, "/s/"+fileView.Token+"?download=1", nil)
	dlReq.Header.Set("Accept", "text/html")
	dlRec := doWeb(ctx, dlReq)
	if dlRec.Code != http.StatusOK || dlRec.Body.String() != "contenuto-file" || !strings.HasPrefix(dlRec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download diretto: %d %q %v", dlRec.Code, dlRec.Body.String(), dlRec.Header())
	}

	// Folder page is clean HTML with the embedded stylesheet.
	folderRec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+folderView.Token, nil))
	if folderRec.Code != http.StatusOK || !strings.Contains(folderRec.Body.String(), "top.txt") || !strings.Contains(folderRec.Body.String(), `href="`+webAssetURL("app.css")+`"`) || strings.Contains(folderRec.Body.String(), "style=") {
		t.Fatalf("pagina cartella: %d %q", folderRec.Code, folderRec.Body.String())
	}

	// Upload page + method/origin/size guards.
	upPage := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+uploadView.Token, nil))
	if upPage.Code != http.StatusOK || !strings.Contains(upPage.Body.String(), "multipart/form-data") || !strings.Contains(upPage.Body.String(), `href="`+webAssetURL("app.css")+`"`) {
		t.Fatalf("pagina upload: %d %q", upPage.Code, upPage.Body.String())
	}
	putReq := httptest.NewRequest(http.MethodPut, "/s/"+uploadView.Token, nil)
	putRec := doWeb(ctx, putReq)
	if putRec.Code != http.StatusMethodNotAllowed || putRec.Header().Get("Allow") != "GET, HEAD, POST" {
		t.Fatalf("PUT upload link: %d Allow=%q", putRec.Code, putRec.Header().Get("Allow"))
	}
	body, contentType := multipartBody(t, map[string]string{"male.txt": "x"})
	cross := httptest.NewRequest(http.MethodPost, "/s/"+uploadView.Token, body)
	cross.Header.Set("Content-Type", contentType)
	cross.Header.Set("Origin", "https://sito-malevolo.example")
	if rec := doWeb(ctx, cross); rec.Code != http.StatusForbidden {
		t.Fatalf("upload share con Origin diverso: %d", rec.Code)
	}
	okBody, okType := multipartBody(t, map[string]string{"inviato.txt": "ciao"})
	okReq := httptest.NewRequest(http.MethodPost, "/s/"+uploadView.Token, okBody)
	okReq.Header.Set("Content-Type", okType)
	okReq.Header.Set("Origin", "http://"+okReq.Host)
	okRec := doWeb(ctx, okReq)
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), "inviato.txt") {
		t.Fatalf("upload share: %d %q", okRec.Code, okRec.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(share, "drop", "inviato.txt")); err != nil || string(data) != "ciao" {
		t.Fatalf("file caricato da share: %q %v", data, err)
	}

	// Oversized share upload is refused (per-file limit).
	small, smallShare := newWebTestContext(t, "segreta")
	small.Config["WEB_MAX_UPLOAD_MB"] = "1"
	_ = os.MkdirAll(filepath.Join(smallShare, "drop"), 0o700)
	smallView := createShareKind(t, small, "drop", "upload", "")
	bigBody, bigType := multipartBody(t, map[string]string{"grande.bin": strings.Repeat("x", 1<<20+10)})
	bigReq := httptest.NewRequest(http.MethodPost, "/s/"+smallView.Token, bigBody)
	bigReq.Header.Set("Content-Type", bigType)
	if rec := doWeb(small, bigReq); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("upload share troppo grande: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(smallShare, "drop", "grande.bin")); !os.IsNotExist(err) {
		t.Fatal("file oltre limite creato da share upload")
	}

	// Expired link shows a friendly 404 page, not a stack trace or plain 404.
	expiredToken, _, err := ctx.shares().create("a.txt", 1, time.Now().Add(-48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	expiredRec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/s/"+expiredToken, nil))
	if expiredRec.Code != http.StatusNotFound || !strings.Contains(expiredRec.Body.String(), "Link non disponibile") || expiredRec.Header().Get("Content-Security-Policy") != webCSP {
		t.Fatalf("pagina link scaduto: %d %q", expiredRec.Code, expiredRec.Body.String())
	}
}
