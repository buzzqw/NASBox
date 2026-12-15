package serverd

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// The web UI is a small self-contained app embedded in the daemon binary:
// no CDN, no npm, no inline script or style (strict CSP without
// 'unsafe-inline').

//go:embed webui/static
var webUIAssets embed.FS

const (
	webCSP = "default-src 'self'; script-src 'self'; style-src 'self'; " +
		"img-src 'self' data: blob:; media-src 'self'; frame-src 'self'; " +
		"object-src 'none'; base-uri 'none'; form-action 'self'"
	webIndexCacheControl           = "no-cache"
	webAssetCacheControl           = "public, max-age=31536000, immutable"
	webAssetRevalidateCacheControl = "no-cache"
)

type webAsset struct {
	data        []byte
	contentType string
	etag        string
	version     string
}

var (
	webStaticFS = mustWebStaticFS()
	webAssets   = mustLoadWebAssets()
	indexHTML   = string(webAssets["index.html"].data)
	// webPage is kept as the concatenation of the embedded page and its script
	// for compatibility with tests/assertions written for the old single-string
	// UI; the server serves the two files separately.
	webPage = indexHTML + "\n" + string(webAssets["app.js"].data)
)

func mustWebStaticFS() fs.FS {
	sub, err := fs.Sub(webUIAssets, "webui/static")
	if err != nil {
		panic("webui static assets: " + err.Error())
	}
	return sub
}

func assetContentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json; charset=utf-8"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	default:
		return "application/octet-stream"
	}
}

func mustLoadWebAssets() map[string]webAsset {
	entries, err := fs.ReadDir(webStaticFS, ".")
	if err != nil {
		panic("webui static assets: " + err.Error())
	}
	assets := make(map[string]webAsset, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		data, err := fs.ReadFile(webStaticFS, name)
		if err != nil {
			panic("webui static asset " + name + ": " + err.Error())
		}
		sum := sha256.Sum256(data)
		assets[name] = webAsset{
			data:        data,
			contentType: assetContentType(name),
			etag:        `"` + hex.EncodeToString(sum[:16]) + `"`,
			version:     hex.EncodeToString(sum[:8]),
		}
	}
	for _, required := range []string{"index.html", "app.css", "app.js"} {
		if _, ok := assets[required]; !ok {
			panic("webui static asset mancante: " + required)
		}
	}
	// Version the asset URLs in the shipped HTML with a content hash so the
	// browser can cache them immutably without going stale after an upgrade.
	page := string(assets["index.html"].data)
	page = strings.ReplaceAll(page, `href="/assets/app.css"`, `href="`+webAssetURLFor(assets, "app.css")+`"`)
	page = strings.ReplaceAll(page, `src="/assets/app.js"`, `src="`+webAssetURLFor(assets, "app.js")+`"`)
	if fav, ok := assets["favicon.svg"]; ok {
		page = strings.ReplaceAll(page, `href="/assets/favicon.svg"`, `href="/assets/favicon.svg?v=`+fav.version+`"`)
	}
	indexData := []byte(page)
	indexSum := sha256.Sum256(indexData)
	indexAsset := assets["index.html"]
	indexAsset.data = indexData
	indexAsset.etag = `"` + hex.EncodeToString(indexSum[:16]) + `"`
	indexAsset.version = hex.EncodeToString(indexSum[:8])
	assets["index.html"] = indexAsset
	return assets
}

func webAssetURLFor(assets map[string]webAsset, name string) string {
	if asset, ok := assets[name]; ok && asset.version != "" {
		return "/assets/" + name + "?v=" + asset.version
	}
	return "/assets/" + name
}

func webAssetURL(name string) string {
	return webAssetURLFor(webAssets, name)
}

func setWebSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
}

func setWebHTMLHeaders(w http.ResponseWriter) {
	setWebSecurityHeaders(w)
	w.Header().Set("Content-Security-Policy", webCSP)
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	http.Error(w, "metodo non consentito", http.StatusMethodNotAllowed)
}

func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" {
			return true
		}
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

func writeWebAssetResponse(w http.ResponseWriter, r *http.Request, asset webAsset, cacheControl string) {
	w.Header().Set("ETag", asset.etag)
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("Content-Type", asset.contentType)
	if etagMatches(r.Header.Get("If-None-Match"), asset.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(asset.data)))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(asset.data)
}

// serveWebIndex serves the embedded single-page app shell. It is public: the
// page itself asks /api/session whether a login is required.
func (c *Context) serveWebIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	setWebHTMLHeaders(w)
	writeWebAssetResponse(w, r, webAssets["index.html"], webIndexCacheControl)
}

// serveWebAsset serves the embedded CSS/JS/icon files with a strong ETag and
// immutable caching (their names are content-independent, so no-cache is
// avoided by revalidating via ETag on HTML and immutable on assets).
func (c *Context) serveWebAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	setWebSecurityHeaders(w)
	name := strings.TrimPrefix(r.URL.Path, "/assets/")
	if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		http.NotFound(w, r)
		return
	}
	asset, ok := webAssets[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	cacheControl := webAssetRevalidateCacheControl
	if v := r.URL.Query().Get("v"); v != "" && v == asset.version {
		cacheControl = webAssetCacheControl
	}
	writeWebAssetResponse(w, r, asset, cacheControl)
}

// writeWebHTML writes a complete embedded-style HTML document (used by the
// public share pages) with the strict CSP and no-store caching.
func writeWebHTML(w http.ResponseWriter, r *http.Request, status int, doc string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", webCSP)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, doc)
}

// sharePage wraps share page content in a minimal, mobile-friendly document
// that reuses the same embedded stylesheet as the admin app.
func sharePage(title, bodyClass, content string) string {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"it\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<meta name=\"color-scheme\" content=\"light dark\">")
	b.WriteString("<title>" + html.EscapeString(title) + " · NASBox</title>")
	b.WriteString("<link rel=\"icon\" href=\"" + webAssetURL("favicon.svg") + "\" type=\"image/svg+xml\">")
	b.WriteString("<link rel=\"stylesheet\" href=\"" + webAssetURL("app.css") + "\">")
	b.WriteString("</head><body class=\"" + html.EscapeString(bodyClass) + "\">")
	b.WriteString("<header class=\"share-top\"><span class=\"brand\"><span class=\"brand-mark\" aria-hidden=\"true\"></span>NASBox</span></header>")
	b.WriteString("<main class=\"share-main\">" + content + "</main>")
	b.WriteString("</body></html>")
	return b.String()
}

// shareIconSVG returns a small static inline SVG for share listings.
func shareIconSVG(dir bool) string {
	if dir {
		return `<svg class="ficon dir" viewBox="0 0 24 24" width="20" height="20" aria-hidden="true"><path fill="currentColor" d="M3 6a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6z"/></svg>`
	}
	return `<svg class="ficon file" viewBox="0 0 24 24" width="20" height="20" aria-hidden="true"><path fill="currentColor" d="M6 2h8l4 4v14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2zm7 1.5V7h3.5L13 3.5z"/></svg>`
}
