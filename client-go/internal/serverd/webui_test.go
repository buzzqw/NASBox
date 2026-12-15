package serverd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebEmbeddedAssetsStrictCSPAndCaching(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	handler := ctx.webHandler()

	index := httptest.NewRecorder()
	handler.ServeHTTP(index, httptest.NewRequest(http.MethodGet, "/", nil))
	if index.Code != http.StatusOK {
		t.Fatalf("index: %d", index.Code)
	}
	headers := index.Header()
	if got := headers.Get("Content-Security-Policy"); got != webCSP || strings.Contains(got, "unsafe-inline") {
		t.Fatalf("CSP inattesa: %q", got)
	}
	if headers.Get("X-Content-Type-Options") != "nosniff" || headers.Get("Referrer-Policy") != "no-referrer" || headers.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("security headers mancanti: %v", headers)
	}
	if headers.Get("Cache-Control") != "no-cache" {
		t.Fatalf("cache-control index: %q", headers.Get("Cache-Control"))
	}
	if strings.Contains(headers.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("index non deve chiedere Basic")
	}
	body := index.Body.String()
	for _, forbidden := range []string{"style=", "onclick=", "onerror=", "javascript:", "<script>"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("index contiene markup non consentito %q", forbidden)
		}
	}
	jsURL := webAssetURL("app.js")
	cssURL := webAssetURL("app.css")
	if !strings.Contains(jsURL, "?v=") || !strings.Contains(cssURL, "?v=") {
		t.Fatalf("asset URL non versionati: %q %q", jsURL, cssURL)
	}
	if !strings.Contains(body, `src="`+jsURL+`"`) || !strings.Contains(body, `href="`+cssURL+`"`) {
		t.Fatalf("index non carica gli asset embedded versionati")
	}

	// Versioned assets: ETag, immutable cache, revalidation 304.
	asset := httptest.NewRecorder()
	handler.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, jsURL, nil))
	if asset.Code != http.StatusOK {
		t.Fatalf("app.js: %d", asset.Code)
	}
	etag := asset.Header().Get("ETag")
	if etag == "" || asset.Header().Get("Cache-Control") != webAssetCacheControl {
		t.Fatalf("cache/etag asset: %v", asset.Header())
	}
	if ct := asset.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("content-type app.js: %q", ct)
	}
	if strings.Contains(asset.Body.String(), "innerHTML") {
		t.Fatalf("app.js non deve usare innerHTML")
	}
	// Unversioned or stale-version requests must revalidate via ETag.
	for _, staleURL := range []string{"/assets/app.js", "/assets/app.js?v=stale"} {
		stale := httptest.NewRecorder()
		handler.ServeHTTP(stale, httptest.NewRequest(http.MethodGet, staleURL, nil))
		if stale.Code != http.StatusOK || stale.Header().Get("Cache-Control") == webAssetCacheControl || stale.Header().Get("ETag") == "" {
			t.Fatalf("asset non versionato %q: %d cache=%q etag=%q", staleURL, stale.Code, stale.Header().Get("Cache-Control"), stale.Header().Get("ETag"))
		}
	}
	notModified := httptest.NewRequest(http.MethodGet, jsURL, nil)
	notModified.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, notModified)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("revalidation: %d body=%q", rec.Code, rec.Body.String())
	}
	if rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil)); rec.Code != http.StatusNotFound {
		t.Fatalf("asset inesistente: %d", rec.Code)
	}
	if rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, "/assets/..%2Fapp.js", nil)); rec.Code != http.StatusNotFound && rec.Code != http.StatusMovedPermanently && rec.Code != http.StatusBadRequest {
		t.Fatalf("traversal asset: %d", rec.Code)
	}
	if rec := doWeb(ctx, httptest.NewRequest(http.MethodHead, "/", nil)); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD index: %d len=%d", rec.Code, rec.Body.Len())
	}
}

func TestWebInvalidMethodsReturn405(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	handler := ctx.webHandler()

	// Public routes: no auth needed.
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPost, "/", "GET, HEAD"},
		{http.MethodDelete, "/", "GET, HEAD"},
		{http.MethodPut, "/assets/app.js", "GET, HEAD"},
		{http.MethodPost, "/api/session", "GET, HEAD"},
		{http.MethodGet, "/api/login", "POST"},
		{http.MethodDelete, "/api/login", "POST"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
			t.Fatalf("%s %s: %d Allow=%q", tc.method, tc.path, rec.Code, rec.Header().Get("Allow"))
		}
	}

	// Authenticated routes.
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPost, "/api/info", "GET, HEAD"},
		{http.MethodPost, "/api/browse", "GET, HEAD"},
		{http.MethodPost, "/api/download", "GET, HEAD"},
		{http.MethodPost, "/api/history", "GET, HEAD"},
		{http.MethodPost, "/api/recent", "GET, HEAD"},
		{http.MethodPost, "/api/entry", "GET, HEAD"},
		{http.MethodPost, "/api/search", "GET, HEAD"},
		{http.MethodPost, "/api/versions", "GET, HEAD"},
		{http.MethodPost, "/api/status", "GET, HEAD"},
		{http.MethodPost, "/api/metrics", "GET, HEAD"},
		{http.MethodPost, "/api/chunks", "GET, HEAD"},
		{http.MethodGet, "/api/delete", "POST"},
		{http.MethodGet, "/api/rename", "POST"},
		{http.MethodGet, "/api/mkdir", "POST"},
		{http.MethodGet, "/api/restore", "POST"},
		{http.MethodGet, "/api/logout", "POST"},
		{http.MethodPut, "/api/share", "GET, POST, DELETE"},
		{http.MethodDelete, "/api/upload", "PUT, POST"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.SetBasicAuth("andrea", "segreta")
		req.Header.Set("X-NASBox-Web", "1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
			t.Fatalf("%s %s: %d Allow=%q body=%q", tc.method, tc.path, rec.Code, rec.Header().Get("Allow"), rec.Body.String())
		}
	}
}

func TestWebSharePagesUseStrictCSP(t *testing.T) {
	ctx, _ := newWebTestContext(t, "")
	for _, path := range []string{"/s/abcdefghijklmnopqrstuvwxyz012345"} {
		rec := doWeb(ctx, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("token inesistente: %d", rec.Code)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if csp != webCSP || strings.Contains(csp, "unsafe-inline") {
			t.Fatalf("CSP share: %q", csp)
		}
		if !strings.Contains(rec.Body.String(), `href="`+webAssetURL("app.css")+`"`) || strings.Contains(rec.Body.String(), "style=") {
			t.Fatalf("pagina errore share non conforme: %q", rec.Body.String())
		}
	}
}

func TestWebPreviewWhitelistMatchesServerInlineTypes(t *testing.T) {
	script := string(webAssets["app.js"].data)
	for _, want := range []string{
		`image: new Set(["jpg", "jpeg", "png", "gif", "webp"])`,
		`audio: new Set(["mp3", "ogg", "m4a", "flac", "wav"])`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("app.js lista anteprima non allineata al server: manca %q", want)
		}
	}
	for _, forbidden := range []string{`"bmp"`, `"heic"`, `"aac"`} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("app.js anteprima include estensione non supportata dal server: %s", forbidden)
		}
	}
	for ext := range map[string]bool{"jpg": true, "jpeg": true, "png": true, "gif": true, "webp": true, "mp3": true, "ogg": true, "m4a": true, "flac": true, "wav": true} {
		if _, ok := inlineTypes["."+ext]; !ok {
			t.Fatalf("inlineTypes server senza estensione di anteprima .%s", ext)
		}
	}
}
