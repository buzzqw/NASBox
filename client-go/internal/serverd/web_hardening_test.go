package serverd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	readDeadline  time.Time
	writeDeadline time.Time
	readCalls     int
	writeCalls    int
}

func (d *deadlineRecorder) SetReadDeadline(t time.Time) error {
	d.readDeadline = t
	d.readCalls++
	return nil
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.writeDeadline = t
	d.writeCalls++
	return nil
}

type failingBody struct {
	data      []byte
	offset    int
	failAfter int
	err       error
}

func (f *failingBody) Read(p []byte) (int, error) {
	if f.offset >= f.failAfter {
		return 0, f.err
	}
	remaining := f.failAfter - f.offset
	if len(p) > remaining {
		p = p[:remaining]
	}
	n := copy(p, f.data[f.offset:f.offset+remaining])
	f.offset += n
	return n, nil
}

func (f *failingBody) Close() error { return nil }

func chunkStoreStats(t *testing.T, ctx *Context) (int, int64) {
	t.Helper()
	store, err := ctx.chunkStore()
	if err != nil {
		t.Fatal(err)
	}
	objects, bytes, err := store.Stats()
	if err != nil {
		t.Fatal(err)
	}
	return objects, bytes
}

func assertNoTemps(t *testing.T, ctx *Context, pattern string) {
	t.Helper()
	leftovers, _ := filepath.Glob(filepath.Join(ctx.StateDir, "chunks", "tmp", pattern))
	if len(leftovers) != 0 {
		t.Fatalf("file temporanei residui %s: %v", pattern, leftovers)
	}
}

func TestWebRawPutUploadQuotaCrossingCleanupAndConcurrency(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	if err := os.MkdirAll(filepath.Join(share, "Documenti"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx.Config["CHUNK_MAX_MB"] = "1"
	ctx.Config["WEB_MAX_UPLOAD_MB"] = "4"

	// Crossing upload is rejected before staging/ingesting: no file, no
	// chunks, no temp leftovers.
	tooBig := bytes.Repeat([]byte("z"), 1<<20+10)
	rec := doWeb(ctx, rawUploadRequest(t, "Documenti", "quota1.bin", tooBig))
	if rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("upload oltre quota: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(share, "Documenti", "quota1.bin")); !os.IsNotExist(err) {
		t.Fatal("file oltre quota creato")
	}
	if objects, bytes := chunkStoreStats(t, ctx); objects != 0 || bytes != 0 {
		t.Fatalf("chunk scritti per upload rifiutato: objects=%d bytes=%d", objects, bytes)
	}
	assertNoTemps(t, ctx, "web-put-*")

	// Concurrent uploads each below the quota but together above it: only one
	// may succeed and the store must never exceed the limit.
	payloadA := bytes.Repeat([]byte("a"), 700*1024)
	payloadB := bytes.Repeat([]byte("b"), 700*1024)
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for _, item := range []struct {
		name string
		body []byte
	}{{"a.bin", payloadA}, {"b.bin", payloadB}} {
		wg.Add(1)
		go func(name string, body []byte) {
			defer wg.Done()
			rec := doWeb(ctx, rawUploadRequest(t, "Documenti", name, body))
			codes <- rec.Code
		}(item.name, item.body)
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for code := range codes {
		counts[code]++
	}
	if counts[http.StatusOK] != 1 || counts[http.StatusInsufficientStorage] != 1 {
		t.Fatalf("esiti concorrenti inattesi: %v", counts)
	}
	limit := int64(1 << 20)
	if _, bytes := chunkStoreStats(t, ctx); bytes > limit {
		t.Fatalf("store oltre quota: %d > %d", bytes, limit)
	}
	files, _ := filepath.Glob(filepath.Join(share, "Documenti", "*.bin"))
	if len(files) != 1 {
		t.Fatalf("file pubblicati dopo upload concorrenti: %v", files)
	}
	assertNoTemps(t, ctx, "web-put-*")
}

func TestWebMultipartAggregateCapQuotaAndCleanup(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	if err := os.MkdirAll(filepath.Join(share, "Documenti"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx.Config["WEB_MAX_UPLOAD_MB"] = "1"
	// Two parts each below the per-file cap but together above the request cap.
	body, contentType := multipartBody(t, map[string]string{
		"uno.bin": strings.Repeat("x", 600*1024),
		"due.bin": strings.Repeat("y", 600*1024),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/upload?path=Documenti", body)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-NASBox-Web", "1")
	req.SetBasicAuth("andrea", "segreta")
	rec := doWeb(ctx, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("aggregato multipart: %d %s", rec.Code, rec.Body.String())
	}
	if objects, bytes := chunkStoreStats(t, ctx); objects != 0 || bytes != 0 {
		t.Fatalf("chunk scritti per multipart rifiutato: %d %d", objects, bytes)
	}
	assertNoTemps(t, ctx, "web-upload-*")

	// Content-Length over the aggregate cap is rejected early.
	early := httptest.NewRequest(http.MethodPost, "/api/upload?path=Documenti", strings.NewReader("x"))
	early.Header.Set("Content-Type", "multipart/form-data; boundary=X")
	early.Header.Set("X-NASBox-Web", "1")
	early.SetBasicAuth("andrea", "segreta")
	early.ContentLength = 2 << 20
	if rec := doWeb(ctx, early); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("Content-Length oltre cap: %d %s", rec.Code, rec.Body.String())
	}
	assertNoTemps(t, ctx, "web-upload-*")

	// Quota crossing while streaming multipart is refused with 507 before ingest.
	quotaCtx, quotaShare := newWebTestContext(t, "segreta")
	if err := os.MkdirAll(filepath.Join(quotaShare, "Documenti"), 0o700); err != nil {
		t.Fatal(err)
	}
	quotaCtx.Config["CHUNK_MAX_MB"] = "1"
	quotaCtx.Config["WEB_MAX_UPLOAD_MB"] = "4"
	bigBody, bigType := multipartBody(t, map[string]string{"grande.bin": strings.Repeat("q", 1<<20+10)})
	bigReq := httptest.NewRequest(http.MethodPost, "/api/upload?path=Documenti", bigBody)
	bigReq.Header.Set("Content-Type", bigType)
	bigReq.Header.Set("X-NASBox-Web", "1")
	bigReq.SetBasicAuth("andrea", "segreta")
	if rec := doWeb(quotaCtx, bigReq); rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("multipart oltre quota: %d %s", rec.Code, rec.Body.String())
	}
	if objects, bytes := chunkStoreStats(t, quotaCtx); objects != 0 || bytes != 0 {
		t.Fatalf("chunk scritti per multipart oltre quota: %d %d", objects, bytes)
	}
	if _, err := os.Stat(filepath.Join(quotaShare, "Documenti", "grande.bin")); !os.IsNotExist(err) {
		t.Fatal("file multipart oltre quota creato")
	}
	assertNoTemps(t, quotaCtx, "web-upload-*")
}

func TestWebUploadDeadlinesAndBodyErrorCleanup(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	dr := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := rawUploadRequest(t, "", "deadline.txt", []byte("x"))
	ctx.webHandler().ServeHTTP(dr, req)
	if dr.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", dr.Code, dr.Body.String())
	}
	if dr.readCalls == 0 || dr.writeCalls == 0 {
		t.Fatalf("deadline non impostate: read=%d write=%d", dr.readCalls, dr.writeCalls)
	}
	now := time.Now()
	for _, deadline := range []time.Time{dr.readDeadline, dr.writeDeadline} {
		if deadline.Before(now.Add(webUploadDeadline-time.Minute)) || deadline.After(now.Add(webUploadDeadline+time.Minute)) {
			t.Fatalf("deadline inattesa: %v (now=%v)", deadline, now)
		}
	}

	// Body read error aborts cleanly and removes the temp file.
	badReq := rawUploadRequest(t, "", "rotto.txt", []byte("x"))
	payload := []byte(strings.Repeat("z", 1024))
	badReq.Body = &failingBody{data: payload, failAfter: 512, err: errors.New("lettura fallita")}
	badReq.ContentLength = int64(len(payload))
	if rec := doWeb(ctx, badReq); rec.Code != http.StatusBadRequest {
		t.Fatalf("body rotto: %d %s", rec.Code, rec.Body.String())
	}
	assertNoTemps(t, ctx, "web-put-*")
	if _, err := os.Stat(filepath.Join(ctx.ShareRoot, "rotto.txt")); !os.IsNotExist(err) {
		t.Fatal("file parziale pubblicato")
	}
}

func TestWebSameOriginHardening(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	cases := []struct {
		name   string
		target string
		host   string
		origin string
		trust  bool
		xfp    string
		want   bool
	}{
		{name: "match http", target: "http://example.com/api/x", origin: "http://example.com", want: true},
		{name: "case variation", target: "http://example.com/api/x", origin: "http://EXAMPLE.com", want: true},
		{name: "scheme case variation", target: "http://example.com/api/x", origin: "HTTP://example.com", want: true},
		{name: "https match", target: "https://example.com/api/x", origin: "https://example.com", want: true},
		{name: "https on http rejected", target: "http://example.com/api/x", origin: "https://example.com", want: false},
		{name: "http on https rejected", target: "https://example.com/api/x", origin: "http://example.com", want: false},
		{name: "userinfo rejected", target: "http://example.com/api/x", origin: "http://user@example.com", want: false},
		{name: "path rejected", target: "http://example.com/api/x", origin: "http://example.com/x", want: false},
		{name: "query rejected", target: "http://example.com/api/x", origin: "http://example.com?q=1", want: false},
		{name: "fragment rejected", target: "http://example.com/api/x", origin: "http://example.com#f", want: false},
		{name: "default http port origin", target: "http://example.com:80/api/x", origin: "http://example.com", want: true},
		{name: "default http port host", target: "http://example.com/api/x", host: "example.com:80", origin: "http://example.com", want: true},
		{name: "default https port", target: "https://example.com/api/x", host: "example.com:443", origin: "https://example.com", want: true},
		{name: "non default mismatch", target: "http://example.com:8080/api/x", origin: "http://example.com", want: false},
		{name: "non default match", target: "http://example.com:8080/api/x", origin: "http://example.com:8080", want: true},
		{name: "no origin", target: "http://example.com/api/x", origin: "", want: true},
		{name: "trusted proxy xfp", target: "http://nas.example.com/api/x", origin: "https://nas.example.com", trust: true, xfp: "https", want: true},
		{name: "untrusted proxy xfp ignored", target: "http://nas.example.com/api/x", origin: "https://nas.example.com", xfp: "https", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx.Config["WEB_TRUST_PROXY"] = ""
			if tc.trust {
				ctx.Config["WEB_TRUST_PROXY"] = "true"
			}
			req := httptest.NewRequest(http.MethodPost, tc.target, nil)
			if tc.host != "" {
				req.Host = tc.host
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.xfp != "" {
				req.Header.Set("X-Forwarded-Proto", tc.xfp)
			}
			if got := ctx.sameOrigin(req); got != tc.want {
				t.Fatalf("sameOrigin = %v, want %v (host=%q origin=%q)", got, tc.want, req.Host, tc.origin)
			}
		})
	}
	ctx.Config["WEB_TRUST_PROXY"] = ""
}

func TestWebPublicBaseHostAndPublicURLValidation(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("a"), 0o600)
	// Invalid Host header values are refused for both listing and creation.
	for _, badHost := range []string{"evil.com/path", "evil.com?x", "evil.com#x", "user@evil.com", "evil.com:bad"} {
		req := shareRequest(http.MethodGet, "")
		req.Host = badHost
		if rec := doWeb(ctx, req); rec.Code != http.StatusBadRequest {
			t.Fatalf("GET share host %q: %d %s", badHost, rec.Code, rec.Body.String())
		}
		create := shareRequest(http.MethodPost, "path=a.txt&days=7")
		create.Host = badHost
		if rec := doWeb(ctx, create); rec.Code != http.StatusBadRequest {
			t.Fatalf("POST share host %q: %d %s", badHost, rec.Code, rec.Body.String())
		}
		if rec := doWeb(ctx, create); strings.Contains(rec.Body.String(), badHost) {
			t.Fatalf("host non valido riflesso: %q", rec.Body.String())
		}
	}
	// Valid hosts are normalized.
	validReq := shareRequest(http.MethodPost, "path=a.txt&days=7")
	validReq.Host = "Example.COM:80"
	rec := doWeb(ctx, validReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("host valido: %d %s", rec.Code, rec.Body.String())
	}
	var view shareView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(view.URL, "http://example.com/s/") {
		t.Fatalf("URL normalizzato inatteso: %q", view.URL)
	}

	// Invalid WEB_PUBLIC_URL is ignored and falls back to the request host.
	for _, bad := range []string{
		"ftp://example.com", "javascript:alert(1)", "https://", "https://user@example.com",
		"https://example.com/path", "https://example.com?q=1", "https://example.com#frag",
	} {
		ctx.Config["WEB_PUBLIC_URL"] = bad
		req := shareRequest(http.MethodPost, "path=a.txt&days=7")
		rec := doWeb(ctx, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("WEB_PUBLIC_URL %q: %d %s", bad, rec.Code, rec.Body.String())
		}
		var v shareView
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(v.URL, "http://example.com/s/") {
			t.Fatalf("WEB_PUBLIC_URL %q non ignorato: %q", bad, v.URL)
		}
	}
	// Valid WEB_PUBLIC_URL is normalized (trailing slash, default port, case).
	for raw, wantPrefix := range map[string]string{
		"https://Pub.Example.com/": "https://pub.example.com/s/",
		"http://nas.local:80":      "http://nas.local/s/",
		"http://nas.local:8080/":   "http://nas.local:8080/s/",
	} {
		ctx.Config["WEB_PUBLIC_URL"] = raw
		rec := doWeb(ctx, shareRequest(http.MethodPost, "path=a.txt&days=7"))
		if rec.Code != http.StatusOK {
			t.Fatalf("WEB_PUBLIC_URL %q: %d %s", raw, rec.Code, rec.Body.String())
		}
		var v shareView
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(v.URL, wantPrefix) {
			t.Fatalf("WEB_PUBLIC_URL %q: URL %q, atteso prefisso %q", raw, v.URL, wantPrefix)
		}
	}
}

func TestWebLoginRevokesPreviousCookieAndSecureBehindTrustedProxy(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	first, _, rec := loginWebSession(t, ctx, "", "andrea", "segreta")
	if first == nil {
		t.Fatalf("primo login: %d", rec.Code)
	}
	body, _ := json.Marshal(map[string]string{"user": "andrea", "password": "segreta"})
	req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(first)
	secondRec := doWeb(ctx, req)
	if secondRec.Code != http.StatusOK {
		t.Fatalf("secondo login: %d %s", secondRec.Code, secondRec.Body.String())
	}
	var second *http.Cookie
	for _, c := range secondRec.Result().Cookies() {
		if c.Name == webSessionCookie {
			second = c
		}
	}
	if second == nil || second.Value == first.Value {
		t.Fatalf("cookie di sessione non ruotato")
	}
	oldReq := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	oldReq.AddCookie(first)
	if rec := doWeb(ctx, oldReq); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie precedente ancora valido: %d", rec.Code)
	}
	newReq := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	newReq.AddCookie(second)
	if rec := doWeb(ctx, newReq); rec.Code != http.StatusOK {
		t.Fatalf("cookie nuovo non valido: %d", rec.Code)
	}

	// X-Forwarded-Proto https only marks cookie Secure with WEB_TRUST_PROXY.
	proxyLogin := func() *http.Cookie {
		req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := doWeb(ctx, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("login proxy: %d %s", rec.Code, rec.Body.String())
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == webSessionCookie {
				return c
			}
		}
		return nil
	}
	if c := proxyLogin(); c == nil || c.Secure {
		t.Fatalf("cookie Secure senza WEB_TRUST_PROXY: %+v", c)
	}
	ctx.Config["WEB_TRUST_PROXY"] = "true"
	if c := proxyLogin(); c == nil || !c.Secure {
		t.Fatalf("cookie non Secure con WEB_TRUST_PROXY: %+v", c)
	}
	ctx.Config["WEB_TRUST_PROXY"] = ""
	ctx.Config["WEB_PUBLIC_URL"] = "https://example.com/bad-path"
	if c := proxyLogin(); c == nil || c.Secure {
		t.Fatalf("WEB_PUBLIC_URL non valido non deve forzare Secure: %+v", c)
	}
}

func TestWebHistoryFiltersInternalPaths(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	const suffix = "2026-11-20--10-00-00-000001Z"
	writeWebTestFile(t, share, ".sync-trash/ok/doc.txt-"+suffix, "ok")
	writeWebTestFile(t, share, ".sync-trash/.nasbox-root/secret.txt-"+suffix, "no")
	writeWebTestFile(t, share, ".sync-trash/.sync-trash/hidden.txt-"+suffix, "no")
	writeWebTestFile(t, share, ".sync-trash/@eaDir/thumb.jpg-"+suffix, "no")
	writeWebTestFile(t, share, ".sync-trash/.nasbox-root-"+suffix, "no")
	req := httptest.NewRequest(http.MethodGet, "/api/history", nil)
	req.SetBasicAuth("andrea", "segreta")
	rec := doWeb(ctx, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("history: %d %s", rec.Code, rec.Body.String())
	}
	var rows []webHistoryRow
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Original != "ok/doc.txt" || rows[0].Path != "ok/doc.txt-"+suffix {
		t.Fatalf("history non filtrata: %+v", rows)
	}
	for _, row := range rows {
		if !validRelative(row.Original) || !validRelative(row.Path) {
			t.Fatalf("history espone percorso non valido: %+v", row)
		}
	}
}

func TestShareMethodChecksAndOptionsRejected(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("a"), 0o600)
	_ = os.MkdirAll(filepath.Join(share, "Cart"), 0o700)
	_ = os.MkdirAll(filepath.Join(share, "drop"), 0o700)
	fileView := createShareKind(t, ctx, "a.txt", "file", "")
	folderView := createShareKind(t, ctx, "Cart", "folder", "")
	uploadView := createShareKind(t, ctx, "drop", "upload", "")

	cases := []struct {
		method    string
		token     string
		wantCode  int
		wantAllow string
	}{
		{http.MethodGet, fileView.Token, http.StatusOK, ""},
		{http.MethodHead, fileView.Token, http.StatusOK, ""},
		{http.MethodPost, fileView.Token, http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodOptions, fileView.Token, http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodGet, folderView.Token, http.StatusOK, ""},
		{http.MethodHead, folderView.Token, http.StatusOK, ""},
		{http.MethodPost, folderView.Token, http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodOptions, folderView.Token, http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodGet, uploadView.Token, http.StatusOK, ""},
		{http.MethodHead, uploadView.Token, http.StatusOK, ""},
		{http.MethodOptions, uploadView.Token, http.StatusMethodNotAllowed, "GET, HEAD, POST"},
		{http.MethodPut, uploadView.Token, http.StatusMethodNotAllowed, "GET, HEAD, POST"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, "/s/"+tc.token, nil)
		rec := doWeb(ctx, req)
		if rec.Code != tc.wantCode {
			t.Fatalf("%s %s: %d %s", tc.method, tc.token, rec.Code, rec.Body.String())
		}
		if tc.wantAllow != "" && rec.Header().Get("Allow") != tc.wantAllow {
			t.Fatalf("%s %s Allow=%q want=%q", tc.method, tc.token, rec.Header().Get("Allow"), tc.wantAllow)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("header CORS inatteso per %s", tc.method)
		}
	}
}

func TestShareUploadQuotaAggregateUniqueNamesInternalNamesAndCleanup(t *testing.T) {
	// Crossing quota is rejected before ingest and leaves no chunks/temps.
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.MkdirAll(filepath.Join(share, "drop"), 0o700)
	view := createShareKind(t, ctx, "drop", "upload", "")
	ctx.Config["CHUNK_MAX_MB"] = "1"
	ctx.Config["WEB_MAX_UPLOAD_MB"] = "4"
	postUpload := func(c *Context, token string, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/s/"+token, body)
		req.Header.Set("Content-Type", contentType)
		return doWeb(c, req)
	}
	bigBody, bigType := multipartBody(t, map[string]string{"big.bin": strings.Repeat("q", 1<<20+10)})
	if rec := postUpload(ctx, view.Token, bigBody, bigType); rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("share upload oltre quota: %d %s", rec.Code, rec.Body.String())
	}
	if objects, bytes := chunkStoreStats(t, ctx); objects != 0 || bytes != 0 {
		t.Fatalf("chunk scritti per share upload rifiutato: %d %d", objects, bytes)
	}
	if _, err := os.Stat(filepath.Join(share, "drop", "big.bin")); !os.IsNotExist(err) {
		t.Fatal("file share oltre quota creato")
	}
	assertNoTemps(t, ctx, "share-upload-*")

	// Aggregate cap across files (WEB_MAX_UPLOAD_MB total), early and streamed.
	capCtx, capShare := newWebTestContext(t, "segreta")
	_ = os.MkdirAll(filepath.Join(capShare, "drop"), 0o700)
	capView := createShareKind(t, capCtx, "drop", "upload", "")
	capCtx.Config["WEB_MAX_UPLOAD_MB"] = "1"
	aggBody, aggType := multipartBody(t, map[string]string{
		"a.bin": strings.Repeat("a", 600*1024),
		"b.bin": strings.Repeat("b", 600*1024),
	})
	if rec := postUpload(capCtx, capView.Token, aggBody, aggType); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("share upload aggregato: %d %s", rec.Code, rec.Body.String())
	}
	if objects, bytes := chunkStoreStats(t, capCtx); objects != 0 || bytes != 0 {
		t.Fatalf("chunk scritti per share aggregato rifiutato: %d %d", objects, bytes)
	}
	assertNoTemps(t, capCtx, "share-upload-*")
	// Streamed aggregate without a trustworthy Content-Length.
	streamedBody, streamedType := multipartBody(t, map[string]string{
		"c.bin": strings.Repeat("c", 600*1024),
		"d.bin": strings.Repeat("d", 600*1024),
	})
	streamedReq := httptest.NewRequest(http.MethodPost, "/s/"+capView.Token, streamedBody)
	streamedReq.Header.Set("Content-Type", streamedType)
	streamedReq.ContentLength = -1
	if rec := doWeb(capCtx, streamedReq); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("share upload aggregato streaming: %d %s", rec.Code, rec.Body.String())
	}
	assertNoTemps(t, capCtx, "share-upload-*")

	// Unique naming never overwrites; internal filename rejected; body failure cleanup.
	okCtx, okShare := newWebTestContext(t, "segreta")
	_ = os.MkdirAll(filepath.Join(okShare, "drop"), 0o700)
	_ = os.WriteFile(filepath.Join(okShare, "drop", "nota.txt"), []byte("originale"), 0o600)
	okView := createShareKind(t, okCtx, "drop", "upload", "")
	okBody, okType := multipartBody(t, map[string]string{"nota.txt": "nuovo"})
	rec := postUpload(okCtx, okView.Token, okBody, okType)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "nota (1).txt") {
		t.Fatalf("nome univoco share: %d %s", rec.Code, rec.Body.String())
	}
	if data, _ := os.ReadFile(filepath.Join(okShare, "drop", "nota.txt")); string(data) != "originale" {
		t.Fatalf("file esistente sovrascritto: %q", data)
	}
	if data, err := os.ReadFile(filepath.Join(okShare, "drop", "nota (1).txt")); err != nil || string(data) != "nuovo" {
		t.Fatalf("file rinominato mancante: %q %v", data, err)
	}
	for _, badName := range []string{".sync-trash", ".nasbox-root", "@eaDir", ".nasbox-staging"} {
		badBody, badType := multipartBody(t, map[string]string{badName: "x"})
		if rec := postUpload(okCtx, okView.Token, badBody, badType); rec.Code != http.StatusBadRequest {
			t.Fatalf("nome interno %q: %d %s", badName, rec.Code, rec.Body.String())
		}
	}
	// Multipart body that fails mid-read must clean up temp files.
	rawBody, rawType := multipartBody(t, map[string]string{"rotto.bin": strings.Repeat("r", 128*1024)})
	raw := rawBody.Bytes()
	failReq := httptest.NewRequest(http.MethodPost, "/s/"+okView.Token, &failingBody{data: raw, failAfter: len(raw) / 2, err: errors.New("body interrotto")})
	failReq.Header.Set("Content-Type", rawType)
	failReq.ContentLength = int64(len(raw))
	if rec := doWeb(okCtx, failReq); rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("body share interrotto: %d %s", rec.Code, rec.Body.String())
	}
	assertNoTemps(t, okCtx, "share-upload-*")

	// Share upload semaphore is independent from the admin upload semaphore.
	rt := okCtx.webRuntime()
	if cap(rt.shareUploadSem) != webShareUploadConcurrency {
		t.Fatalf("semaforo share upload: cap %d", cap(rt.shareUploadSem))
	}
	for i := 0; i < cap(rt.uploadSem); i++ {
		rt.uploadSem <- struct{}{}
	}
	adminFullBody, adminFullType := multipartBody(t, map[string]string{"mentre.bin": "ok"})
	rec = postUpload(okCtx, okView.Token, adminFullBody, adminFullType)
	for i := 0; i < cap(rt.uploadSem); i++ {
		<-rt.uploadSem
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("share upload bloccato dal semaforo admin: %d %s", rec.Code, rec.Body.String())
	}
	for i := 0; i < cap(rt.shareUploadSem); i++ {
		rt.shareUploadSem <- struct{}{}
	}
	rawReq := rawUploadRequest(t, "", "admin.txt", []byte("admin"))
	rec = doWeb(okCtx, rawReq)
	for i := 0; i < cap(rt.shareUploadSem); i++ {
		<-rt.shareUploadSem
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("upload admin bloccato dal semaforo share: %d %s", rec.Code, rec.Body.String())
	}
}

func TestShareUploadDeadlineSet(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.MkdirAll(filepath.Join(share, "drop"), 0o700)
	view := createShareKind(t, ctx, "drop", "upload", "")
	body, contentType := multipartBody(t, map[string]string{"a.txt": "ciao"})
	req := httptest.NewRequest(http.MethodPost, "/s/"+view.Token, body)
	req.Header.Set("Content-Type", contentType)
	dr := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	ctx.webHandler().ServeHTTP(dr, req)
	if dr.Code != http.StatusOK {
		t.Fatalf("share upload: %d %s", dr.Code, dr.Body.String())
	}
	if dr.readCalls == 0 || dr.writeCalls == 0 {
		t.Fatalf("deadline share upload mancanti: read=%d write=%d", dr.readCalls, dr.writeCalls)
	}
}

func TestSharePBKDF2ParserRejectsWrongHashLengths(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("a"), 0o600)
	view := createShareKind(t, ctx, "a.txt", "file", "apriti")
	store := ctx.shares()
	store.mu.Lock()
	link := store.links[view.Token]
	store.mu.Unlock()
	parts := strings.Split(link.PassHash, "$")
	if len(parts) != 4 {
		t.Fatalf("hash PBKDF2 inatteso: %q", link.PassHash)
	}
	// Short and long PBKDF2 derived keys must be rejected even if valid hex.
	for _, tampered := range []string{
		strings.Join([]string{parts[0], parts[1], parts[2], parts[3][:len(parts[3])/2]}, "$"),
		strings.Join([]string{parts[0], parts[1], parts[2], parts[3] + parts[3]}, "$"),
	} {
		if verifySharePassword(tampered, "", "apriti") {
			t.Fatalf("hash PBKDF2 manomesso accettato: %q", tampered)
		}
	}
	salt := "00112233445566778899aabbccddeeff"
	legacy := legacySharePasswordHash(salt, "vecchia")
	if !verifySharePassword(legacy, salt, "vecchia") {
		t.Fatal("hash legacy valido rifiutato")
	}
	if verifySharePassword(legacy[:len(legacy)/2], salt, "vecchia") || verifySharePassword(legacy+legacy[:2], salt, "vecchia") {
		t.Fatal("hash legacy di lunghezza errata accettato")
	}
}

func TestShareCorruptStoreIsBackedUpNotOverwritten(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("a"), 0o600)
	corrupt := []byte("{not-valid-json")
	path := filepath.Join(ctx.StateDir, "share-links.json")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	store := ctx.shares()
	store.mu.Lock()
	count := len(store.links)
	store.mu.Unlock()
	if count != 0 {
		t.Fatalf("store corrotto non vuoto: %d link", count)
	}
	backups, _ := filepath.Glob(path + ".corrupt-*")
	if len(backups) != 1 {
		t.Fatalf("backup file corrotto mancante: %v", backups)
	}
	if data, err := os.ReadFile(backups[0]); err != nil || !bytes.Equal(data, corrupt) {
		t.Fatalf("backup corrotto alterato: %q %v", data, err)
	}
	token, _, err := store.create("a.txt", 7, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), token) {
		t.Fatalf("nuovo store non salvato: %q", data)
	}
	if data, err := os.ReadFile(backups[0]); err != nil || !bytes.Equal(data, corrupt) {
		t.Fatalf("backup corrotto sovrascritto: %q %v", data, err)
	}
}

func TestShareDailyDedupeIsBoundedAndPrunesStaleTokens(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("a"), 0o600)
	store := ctx.shares()
	token, _, err := store.create("a.txt", 7, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := 0; i < shareDailyMaxEntries+150; i++ {
		ip := fmt.Sprintf("198.51.%d.%d", (i/250)%250, i%250)
		store.recordDownloadOnce(token, ip, now)
		store.mu.Lock()
		n := len(store.daily[token])
		store.mu.Unlock()
		if n > shareDailyMaxEntries {
			t.Fatalf("daily dedupe non limitata: %d voci", n)
		}
	}
	store.mu.Lock()
	if len(store.daily[token]) == 0 || len(store.daily[token]) > shareDailyMaxEntries {
		store.mu.Unlock()
		t.Fatalf("dimensione daily inattesa")
	}
	store.daily["ghost-token"] = map[string]string{"x": "2026-01-01"}
	store.mu.Unlock()
	store.recordDownloadOnce(token, "203.0.113.250", now)
	store.mu.Lock()
	_, ghost := store.daily["ghost-token"]
	store.mu.Unlock()
	if ghost {
		t.Fatal("token stale non rimosso da daily")
	}
}

func TestWebConcurrentSessionsSharesAndCounters(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	_ = os.WriteFile(filepath.Join(share, "a.txt"), []byte("a"), 0o600)
	store := ctx.shares()
	token, _, err := store.create("a.txt", 7, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"user": "andrea", "password": "segreta"})
	errs := make(chan error, 64)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = fmt.Sprintf("198.51.100.%d:1234", i+1)
			if rec := doWeb(ctx, req); rec.Code != http.StatusOK {
				errs <- fmt.Errorf("login %d: %d %s", i, rec.Code, rec.Body.String())
				return
			}
			sess := httptest.NewRequest(http.MethodGet, "/api/session", nil)
			rec := doWeb(ctx, sess)
			if rec.Code != http.StatusOK {
				errs <- fmt.Errorf("session %d: %d", i, rec.Code)
			}
		}(i)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			query := url.Values{"path": {"a.txt"}, "days": {"7"}, "kind": {"file"}}
			req := httptest.NewRequest(http.MethodPost, "/api/share?"+query.Encode(), nil)
			req.SetBasicAuth("andrea", "segreta")
			req.Header.Set("X-NASBox-Web", "1")
			if rec := doWeb(ctx, req); rec.Code != http.StatusOK {
				errs <- fmt.Errorf("share create %d: %d %s", i, rec.Code, rec.Body.String())
			}
			store.recordDownloadOnce(token, fmt.Sprintf("203.0.113.%d", i+1), time.Now())
			store.recordDownloadOnce(token, fmt.Sprintf("203.0.113.%d", i+1), time.Now())
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	store.flush()
	data, err := os.ReadFile(filepath.Join(ctx.StateDir, "share-links.json"))
	if err != nil {
		t.Fatal(err)
	}
	var disk map[string]shareLink
	if err := json.Unmarshal(data, &disk); err != nil {
		t.Fatalf("share-links.json corrotto dopo concorrenza: %v", err)
	}
	if _, ok := disk[token]; !ok {
		t.Fatal("link rimosso inaspettatamente")
	}
	// Revoke one link concurrently with reads/records.
	var revokeWG sync.WaitGroup
	revokeErrs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		revokeWG.Add(1)
		go func(i int) {
			defer revokeWG.Done()
			store.recordDownloadOnce(token, fmt.Sprintf("192.0.2.%d", i+1), time.Now())
			store.peek(token, time.Now())
		}(i)
	}
	revokeWG.Add(1)
	go func() {
		defer revokeWG.Done()
		if _, err := store.revoke(token); err != nil {
			revokeErrs <- err
		}
	}()
	revokeWG.Wait()
	close(revokeErrs)
	for err := range revokeErrs {
		t.Fatal(err)
	}
}

// Keep io imported for helper reference (failingBody satisfies io.ReadCloser).
var _ io.Reader = (*failingBody)(nil)
