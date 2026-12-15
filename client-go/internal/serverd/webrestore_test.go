package serverd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func restoreWebRequest(t *testing.T, payload map[string]string) *http.Request {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/restore", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-NASBox-Web", "1")
	req.SetBasicAuth("andrea", "segreta")
	return req
}

func TestWebRestoreDeletedFileFromHistory(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	writeWebTestFile(t, share, "documenti/nota.txt", "contenuto originale")
	rec := doWeb(ctx, webMutationRequest(t, http.MethodPost, "/api/delete", map[string][]string{"path": {"documenti/nota.txt"}, "confirm": {"1"}}))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	// Read history through the API.
	histReq := httptest.NewRequest(http.MethodGet, "/api/history", nil)
	histReq.SetBasicAuth("andrea", "segreta")
	histRec := doWeb(ctx, histReq)
	var rows []webHistoryRow
	if err := json.Unmarshal(histRec.Body.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("history: %v %q", err, histRec.Body.String())
	}
	row := rows[0]
	if row.Original != "documenti/nota.txt" || row.Suffix == "" {
		t.Fatalf("riga history: %+v", row)
	}
	// Restore it.
	restore := doWeb(ctx, restoreWebRequest(t, map[string]string{"path": row.Original, "version": row.Suffix}))
	if restore.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", restore.Code, restore.Body.String())
	}
	var result map[string]string
	if err := json.Unmarshal(restore.Body.Bytes(), &result); err != nil || result["status"] != "RESTORED" {
		t.Fatalf("risposta restore: %v %q", err, restore.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(share, "documenti", "nota.txt")); err != nil || string(data) != "contenuto originale" {
		t.Fatalf("file ripristinato: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(share, ".sync-trash", "documenti", "nota.txt-"+row.Suffix)); !os.IsNotExist(err) {
		t.Fatalf("la copia nel cestino dovrebbe essere stata spostata: %v", err)
	}
	rowLine, ok, err := ctx.lookupManifest("documenti/nota.txt")
	if err != nil || !ok {
		t.Fatalf("manifest dopo restore: ok=%v err=%v", ok, err)
	}
	fields := strings.Split(rowLine, "\t")
	if len(fields) < 2 || fields[1] == "" {
		t.Fatalf("riga manifest senza digest dopo restore: %q", rowLine)
	}
	if _, err := os.Stat(ctx.paths().Owner); err == nil {
		t.Fatal("lease non rilasciato dopo restore")
	}

	// Missing version -> 404; invalid inputs -> 400.
	missing := doWeb(ctx, restoreWebRequest(t, map[string]string{"path": "documenti/mai-esistito.txt", "version": "2000-01-01--00-00-00-000000Z"}))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("versione assente: %d %s", missing.Code, missing.Body.String())
	}
	for _, payload := range []map[string]string{
		{"path": "../fuori", "version": "latest"},
		{"path": ".sync-trash/x", "version": "latest"},
		{"path": "documenti/nota.txt", "version": "non-valida"},
		{"path": "", "version": "latest"},
	} {
		if rec := doWeb(ctx, restoreWebRequest(t, payload)); rec.Code != http.StatusBadRequest {
			t.Fatalf("restore non valido %v: %d %s", payload, rec.Code, rec.Body.String())
		}
	}
}

func TestWebRestoreReplacesCurrentFileAndKeepsBackup(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	// v0 lives in the trash; the live file is v2.
	writeWebTestFile(t, share, "doc.txt", "versione-v2")
	version := "2026-11-20--10-00-00-000001Z"
	writeWebTestFile(t, share, ".sync-trash/doc.txt-"+version, "versione-v0")
	rec := doWeb(ctx, restoreWebRequest(t, map[string]string{"path": "doc.txt", "version": version}))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	if data, _ := os.ReadFile(filepath.Join(share, "doc.txt")); string(data) != "versione-v0" {
		t.Fatalf("file live dopo restore: %q", data)
	}
	// The previous live content is kept as a new history entry.
	backups, _ := filepath.Glob(filepath.Join(share, ".sync-trash", "doc.txt-*"))
	foundBackup := false
	for _, backup := range backups {
		if strings.HasSuffix(backup, version) {
			continue
		}
		if data, err := os.ReadFile(backup); err == nil && string(data) == "versione-v2" {
			foundBackup = true
		}
	}
	if !foundBackup {
		t.Fatalf("backup della versione corrente mancante: %v", backups)
	}
	// Versions API lists the backup.
	versionsReq := httptest.NewRequest(http.MethodGet, "/api/versions?path=doc.txt", nil)
	versionsReq.SetBasicAuth("andrea", "segreta")
	versionsRec := doWeb(ctx, versionsReq)
	var versions []fileVersion
	if err := json.Unmarshal(versionsRec.Body.Bytes(), &versions); err != nil || len(versions) != 1 {
		t.Fatalf("versions: %v %q", err, versionsRec.Body.String())
	}
	if versions[0].Suffix == "" || versions[0].Size != int64(len("versione-v2")) {
		t.Fatalf("versione inattesa: %+v", versions[0])
	}
}

func TestWebVersionsRejectsSymlinkTrash(t *testing.T) {
	ctx, share := newWebTestContext(t, "")
	writeWebTestFile(t, share, "doc.txt", "x")
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "doc.txt-"+time.Now().Format("2006-01-02--15-04-05")+"-000001Z"), []byte("segreto"), 0o600)
	if err := os.Symlink(outside, filepath.Join(share, ".sync-trash")); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/versions?path=doc.txt", nil)
	rec := doWeb(ctx, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), ".sync-trash") {
		t.Fatalf("versions attraverso symlink: %d %q", rec.Code, rec.Body.String())
	}
}
