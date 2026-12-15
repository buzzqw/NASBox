package serverd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rawUploadRequest(t *testing.T, dir, name string, body []byte) *http.Request {
	t.Helper()
	target := "/api/upload?path=" + url.QueryEscape(dir) + "&name=" + url.QueryEscape(name)
	req := httptest.NewRequest(http.MethodPut, target, bytes.NewReader(body))
	req.Header.Set("X-NASBox-Web", "1")
	req.SetBasicAuth("andrea", "segreta")
	return req
}

func TestWebRawPutUploadStreamsAndPublishes(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	if err := os.MkdirAll(filepath.Join(share, "Documenti"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := doWeb(ctx, rawUploadRequest(t, "Documenti", "nuovo.txt", []byte("ciao dal PUT")))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT upload: %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Saved []uploadedFile `json:"saved"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Saved) != 1 || payload.Saved[0].Name != "nuovo.txt" || payload.Saved[0].Path != "Documenti/nuovo.txt" || payload.Saved[0].Size != int64(len("ciao dal PUT")) {
		t.Fatalf("saved inatteso: %+v", payload.Saved)
	}
	if data, err := os.ReadFile(filepath.Join(share, "Documenti", "nuovo.txt")); err != nil || string(data) != "ciao dal PUT" {
		t.Fatalf("contenuto: %q %v", data, err)
	}
	row, ok, err := ctx.lookupManifest("Documenti/nuovo.txt")
	if err != nil || !ok || !strings.HasPrefix(row, "Documenti/nuovo.txt\t") {
		t.Fatalf("manifest: %q ok=%v err=%v", row, ok, err)
	}
	journal := readString(ctx.paths().Journal)
	if !strings.Contains(journal, "PUT\tDocumenti/nuovo.txt") || !strings.Contains(journal, "COMMIT") {
		t.Fatalf("journal senza pubblicazione del file: %q", journal)
	}
	if _, err := os.Stat(ctx.paths().Owner); err == nil {
		t.Fatal("lease non rilasciato")
	}
	// No temp file left behind.
	if leftovers, _ := filepath.Glob(filepath.Join(ctx.StateDir, "chunks", "tmp", "web-put-*")); len(leftovers) != 0 {
		t.Fatalf("file temporanei residui: %v", leftovers)
	}
	// Root upload also works.
	if rec := doWeb(ctx, rawUploadRequest(t, "", "radice.txt", []byte("r"))); rec.Code != http.StatusOK {
		t.Fatalf("PUT root: %d %s", rec.Code, rec.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(share, "radice.txt")); err != nil || string(data) != "r" {
		t.Fatalf("file radice: %q %v", data, err)
	}
}

func TestWebRawPutUploadNeverOverwrites(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	if err := os.MkdirAll(filepath.Join(share, "Documenti"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "Documenti", "nota.txt"), []byte("originale"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := doWeb(ctx, rawUploadRequest(t, "Documenti", "nota.txt", []byte("dal web")))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT upload: %d %s", rec.Code, rec.Body.String())
	}
	if data, _ := os.ReadFile(filepath.Join(share, "Documenti", "nota.txt")); string(data) != "originale" {
		t.Fatalf("file originale sovrascritto: %q", data)
	}
	if data, err := os.ReadFile(filepath.Join(share, "Documenti", "nota (1).txt")); err != nil || string(data) != "dal web" {
		t.Fatalf("nome univoco mancante: %q %v", data, err)
	}
	var payload struct {
		Saved []uploadedFile `json:"saved"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Saved) != 1 || payload.Saved[0].Name != "nota (1).txt" {
		t.Fatalf("saved: %+v", payload.Saved)
	}
}

func TestWebRawPutUploadLimitsAndValidation(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	ctx.Config["WEB_MAX_UPLOAD_MB"] = "1"
	if err := os.MkdirAll(filepath.Join(share, "Documenti"), 0o700); err != nil {
		t.Fatal(err)
	}
	tooBig := bytes.Repeat([]byte("x"), 1<<20+1)
	rec := doWeb(ctx, rawUploadRequest(t, "Documenti", "grande.bin", tooBig))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("troppo grande: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(share, "Documenti", "grande.bin")); !os.IsNotExist(err) {
		t.Fatal("file troppo grande non deve essere creato")
	}
	// Missing Content-Length (chunked) is refused with 411.
	chunked := rawUploadRequest(t, "Documenti", "chunked.bin", []byte("x"))
	chunked.ContentLength = -1
	if rec := doWeb(ctx, chunked); rec.Code != http.StatusLengthRequired {
		t.Fatalf("senza Content-Length: %d %s", rec.Code, rec.Body.String())
	}
	// Exactly at the limit is accepted.
	exact := bytes.Repeat([]byte("y"), 1<<20)
	if rec := doWeb(ctx, rawUploadRequest(t, "Documenti", "limite.bin", exact)); rec.Code != http.StatusOK {
		t.Fatalf("al limite: %d %s", rec.Code, rec.Body.String())
	}

	// Unsafe names and targets.
	for _, name := range []string{"../evil.txt", "a/b.txt", ".sync-trash", "@eaDir", ".nasbox-root", "", "a\tb.txt"} {
		rec := doWeb(ctx, rawUploadRequest(t, "", name, []byte("x")))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("nome %q: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	for _, dir := range []string{"../fuori", ".sync-trash", ".nasbox-staging", "@eaDir"} {
		rec := doWeb(ctx, rawUploadRequest(t, dir, "a.txt", []byte("x")))
		if rec.Code == http.StatusOK {
			t.Fatalf("cartella %q accettata", dir)
		}
	}
	if rec := doWeb(ctx, rawUploadRequest(t, "inesistente", "a.txt", []byte("x"))); rec.Code != http.StatusNotFound {
		t.Fatalf("cartella inesistente: %d", rec.Code)
	}

	// Symlinked destination folder is refused and nothing lands outside.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(share, "link")); err != nil {
		t.Fatal(err)
	}
	rec = doWeb(ctx, rawUploadRequest(t, "link", "fuori.txt", []byte("no")))
	if rec.Code == http.StatusOK {
		t.Fatalf("upload attraverso symlink accettato: %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(outside, "fuori.txt")); err == nil {
		t.Fatal("file scritto fuori dalla share")
	}
}

func TestWebUploadSemaphoreAndMultipartPerFileLimit(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	if cap(ctx.webRuntime().uploadSem) != webUploadConcurrency {
		t.Fatalf("semaforo upload: cap %d", cap(ctx.webRuntime().uploadSem))
	}
	if err := os.MkdirAll(filepath.Join(share, "Documenti"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Multipart compatibility still works.
	rec := doWeb(ctx, uploadRequest(t, "Documenti", map[string]string{"multi.txt": "multipart"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("multipart: %d %s", rec.Code, rec.Body.String())
	}
	// Per-file limit applies to each part of a multipart request too.
	ctx.Config["WEB_MAX_UPLOAD_MB"] = "1"
	body, contentType := multipartBody(t, map[string]string{"grande.bin": strings.Repeat("x", 1<<20+5)})
	req := httptest.NewRequest(http.MethodPost, "/api/upload?path=Documenti", body)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-NASBox-Web", "1")
	req.SetBasicAuth("andrea", "segreta")
	rec = doWeb(ctx, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("multipart troppo grande: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(share, "Documenti", "grande.bin")); !os.IsNotExist(err) {
		t.Fatal("file multipart oltre limite creato")
	}
}

func TestWebRawPutUploadRequiresAuthAndCSRF(t *testing.T) {
	ctx, _ := newWebTestContext(t, "segreta")
	noAuth := rawUploadRequest(t, "", "a.txt", []byte("x"))
	noAuth.Header.Del("Authorization")
	if rec := doWeb(ctx, noAuth); rec.Code != http.StatusUnauthorized {
		t.Fatalf("senza credenziali: %d", rec.Code)
	}
	noHeader := rawUploadRequest(t, "", "a.txt", []byte("x"))
	noHeader.Header.Del("X-NASBox-Web")
	if rec := doWeb(ctx, noHeader); rec.Code != http.StatusForbidden {
		t.Fatalf("senza X-NASBox-Web: %d", rec.Code)
	}
	cookie, csrf, rec := loginWebSession(t, ctx, "", "andrea", "segreta")
	if cookie == nil {
		t.Fatalf("login: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/upload?path=&name=sess.txt", bytes.NewReader([]byte("s")))
	req.Header.Set("Origin", "http://"+req.Host)
	req.AddCookie(cookie)
	// Missing CSRF for cookie session.
	if rec := doWeb(ctx, req); rec.Code != http.StatusForbidden {
		t.Fatalf("upload cookie senza csrf: %d %s", rec.Code, rec.Body.String())
	}
	req2 := httptest.NewRequest(http.MethodPut, "/api/upload?path=&name=sess.txt", bytes.NewReader([]byte("s")))
	req2.Header.Set("Origin", "http://"+req2.Host)
	req2.Header.Set("X-CSRF-Token", csrf)
	req2.AddCookie(cookie)
	if rec := doWeb(ctx, req2); rec.Code != http.StatusOK {
		t.Fatalf("upload cookie con csrf: %d %s", rec.Code, rec.Body.String())
	}
}
