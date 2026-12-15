package serverd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWebBrowseHidesInternalNamesSymlinksAndSorts(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	writeWebTestFile(t, share, "visibile.txt", "ciao")
	writeWebTestFile(t, share, "grande.txt", strings.Repeat("x", 100))
	writeWebTestFile(t, share, "medio.txt", strings.Repeat("y", 50))
	for _, internal := range []string{".sync-trash", ".nasbox-staging", ".sync-partial", ".~tmp~", "@eaDir"} {
		writeWebTestFile(t, share, internal+"/nascosto.txt", "x")
	}
	// .nasbox-root is the repository marker file created by newTestContext.
	if _, err := os.Stat(filepath.Join(share, ".nasbox-root")); err != nil {
		writeWebTestFile(t, share, ".nasbox-root", "marker")
	}
	_ = os.MkdirAll(filepath.Join(share, "Alfa"), 0o700)
	_ = os.MkdirAll(filepath.Join(share, "Zeta"), 0o700)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "segreto.txt"), []byte("segreto"), 0o600)
	_ = os.Symlink(outside, filepath.Join(share, "link-esterno"))
	_ = os.Symlink(filepath.Join(outside, "segreto.txt"), filepath.Join(share, "link-file.txt"))
	old := time.Now().Add(-48 * time.Hour)
	medioTime := time.Now().Add(-2 * time.Hour)
	recent := time.Now()
	_ = os.Chtimes(filepath.Join(share, "visibile.txt"), old, old)
	_ = os.Chtimes(filepath.Join(share, "medio.txt"), medioTime, medioTime)
	_ = os.Chtimes(filepath.Join(share, "grande.txt"), recent, recent)

	type browseResponse struct {
		Path      string           `json:"path"`
		Entries   []webBrowseEntry `json:"entries"`
		Truncated bool             `json:"truncated"`
	}
	browse := func(query string) (browseResponse, int) {
		req := httptest.NewRequest(http.MethodGet, "/api/browse"+query, nil)
		req.SetBasicAuth("andrea", "segreta")
		rec := doWeb(ctx, req)
		var out browseResponse
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("browse JSON: %v body=%q", err, rec.Body.String())
			}
		}
		return out, rec.Code
	}

	resp, code := browse("?path=&sort=name&order=asc")
	if code != http.StatusOK {
		t.Fatalf("browse: %d", code)
	}
	if resp.Path != "" || resp.Truncated {
		t.Fatalf("risposta browse: %+v", resp)
	}
	names := []string{}
	for _, entry := range resp.Entries {
		names = append(names, entry.Name)
		if strings.HasPrefix(entry.Name, ".") || strings.HasPrefix(entry.Name, "@") || strings.HasPrefix(entry.Name, "link-") {
			t.Fatalf("voce interna o symlink esposta: %q", entry.Name)
		}
		for _, field := range []string{entry.Name, entry.Path, entry.Kind} {
			if field == "" {
				t.Fatalf("campi vuoti: %+v", entry)
			}
		}
	}
	want := []string{"Alfa", "Zeta", "grande.txt", "medio.txt", "visibile.txt"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("ordine name asc: %v, atteso %v", names, want)
	}

	// Descending order reverses within kind groups, directories stay first.
	resp, _ = browse("?path=&sort=name&order=desc")
	names = names[:0]
	for _, e := range resp.Entries {
		names = append(names, e.Name)
	}
	want = []string{"Zeta", "Alfa", "visibile.txt", "medio.txt", "grande.txt"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("ordine name desc: %v, atteso %v", names, want)
	}

	resp, _ = browse("?path=&sort=size&order=desc")
	names = names[:0]
	for _, e := range resp.Entries {
		names = append(names, e.Name)
	}
	if names[2] != "grande.txt" || names[3] != "medio.txt" || names[4] != "visibile.txt" {
		t.Fatalf("ordine size desc: %v", names)
	}
	if resp.Entries[2].Size != 100 || resp.Entries[2].Kind != "FILE" || resp.Entries[0].Kind != "DIR" {
		t.Fatalf("metadati browse: %+v", resp.Entries)
	}

	resp, _ = browse("?path=&sort=mtime&order=desc")
	if resp.Entries[2].Name != "grande.txt" || resp.Entries[4].Name != "visibile.txt" {
		t.Fatalf("ordine mtime desc: %+v", resp.Entries)
	}

	// Subdirectory path is returned and validated.
	resp, _ = browse("?path=Alfa")
	if resp.Path != "Alfa" || len(resp.Entries) != 0 {
		t.Fatalf("browse sottocartella: %+v", resp)
	}
	for _, bad := range []string{"?path=../fuori", "?path=.sync-trash", "?path=.nasbox-root", "?sort=colore", "?order=su", "?path=Alfa%2F..%2FZeta"} {
		if _, code := browse(bad); code != http.StatusBadRequest {
			t.Fatalf("browse %s: %d, atteso 400", bad, code)
		}
	}
}

func TestWebDownloadBlocksInternalNames(t *testing.T) {
	ctx, share := newWebTestContext(t, "")
	for _, relative := range []string{
		".nasbox-staging/file.txt",
		".sync-partial/file.txt",
		"@eaDir/thumb.jpg",
		".sync-trash/../segreto.txt",
		"documenti/.sync-trash/file.txt",
	} {
		writeWebTestFile(t, share, strings.TrimPrefix(relative, "./"), "x")
	}
	writeWebTestFile(t, share, ".sync-trash/.nasbox-root/state.txt", "x")
	writeWebTestFile(t, share, "ok/versione.txt", "v")
	writeWebTestFile(t, share, ".sync-trash/ok/versione.txt-2026-11-26--10-00-00-000000Z", "vecchia")

	for _, relative := range []string{
		".nasbox-root/state.txt",
		".nasbox-staging/file.txt",
		".sync-partial/file.txt",
		"@eaDir/thumb.jpg",
		".sync-trash/.nasbox-root/state.txt",
		".sync-trash/../segreto.txt",
		"documenti/.sync-trash/file.txt",
		".sync-trash",
	} {
		rec := requestWebPath(ctx, "/api/download", relative)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("download %q: %d, atteso 400", relative, rec.Code)
		}
	}
	if rec := requestWebPath(ctx, "/api/download", "ok/versione.txt"); rec.Code != http.StatusOK || rec.Body.String() != "v" {
		t.Fatalf("download normale: %d %q", rec.Code, rec.Body.String())
	}
	if rec := requestWebPath(ctx, "/api/download", ".sync-trash/ok/versione.txt-2026-11-26--10-00-00-000000Z"); rec.Code != http.StatusOK || rec.Body.String() != "vecchia" {
		t.Fatalf("download versione: %d %q", rec.Code, rec.Body.String())
	}
}

func TestWebHistoryPaginationAndSorting(t *testing.T) {
	ctx, share := newWebTestContext(t, "segreta")
	writeWebTestFile(t, share, "a.txt", "aaaa")
	writeWebTestFile(t, share, "b.txt", "bb")
	writeWebTestFile(t, share, "c.txt", "c")
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		rec := doWeb(ctx, webMutationRequest(t, http.MethodPost, "/api/delete", url.Values{"path": {name}, "confirm": {"1"}}))
		if rec.Code != http.StatusOK {
			t.Fatalf("delete %s: %d %s", name, rec.Code, rec.Body.String())
		}
		time.Sleep(2 * time.Millisecond)
	}
	get := func(query string) ([]webHistoryRow, int) {
		req := httptest.NewRequest(http.MethodGet, "/api/history"+query, nil)
		req.SetBasicAuth("andrea", "segreta")
		rec := doWeb(ctx, req)
		var rows []webHistoryRow
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
				t.Fatalf("history JSON: %v body=%q", err, rec.Body.String())
			}
		}
		return rows, rec.Code
	}
	all, code := get("")
	if code != http.StatusOK || len(all) != 3 {
		t.Fatalf("history: %d %+v", code, all)
	}
	for i := 1; i < len(all); i++ {
		if all[i].MTime > all[i-1].MTime || (all[i].MTime == all[i-1].MTime && all[i].Path < all[i-1].Path) {
			t.Fatalf("history non ordinata per mtime desc: %+v", all)
		}
	}
	for _, row := range all {
		if row.Original == "" || row.Suffix == "" || row.Path == "" || row.Size == 0 || row.MTime == 0 {
			t.Fatalf("riga history incompleta: %+v", row)
		}
		if !strings.HasPrefix(row.Path, row.Original+"-"+row.Suffix) {
			t.Fatalf("path/suffix incoerenti: %+v", row)
		}
	}
	page1, _ := get("?limit=2&offset=0")
	page2, _ := get("?limit=2&index=2")
	if len(page1) != 2 || len(page2) != 1 {
		t.Fatalf("paginazione: %d + %d", len(page1), len(page2))
	}
	if page1[0].Path != all[0].Path || page2[0].Path != all[2].Path {
		t.Fatalf("paginazione incoerente: %+v %+v", page1, page2)
	}
	future, _ := get("?since=" + strconv.FormatInt(all[0].MTime+60, 10))
	if len(future) != 0 {
		t.Fatalf("since futuro deve dare 0 righe: %+v", future)
	}
	for _, bad := range []string{"?limit=0", "?limit=abc", "?offset=-1", "?since=-4"} {
		if _, code := get(bad); code != http.StatusBadRequest {
			t.Fatalf("history %s: %d, atteso 400", bad, code)
		}
	}
	capped, _ := get("?limit=9999")
	if len(capped) != 3 {
		t.Fatalf("limit oltre il cap: %d", len(capped))
	}
}

func TestWebRecentReturnsNewestFilesAndCaches(t *testing.T) {
	ctx, share := newWebTestContext(t, "")
	writeWebTestFile(t, share, "vecchio.txt", "old")
	writeWebTestFile(t, share, "nuovo.txt", "new")
	writeWebTestFile(t, share, ".sync-trash/nascosto.txt", "trash")
	writeWebTestFile(t, share, ".nasbox-staging/temp.txt", "staging")
	writeWebTestFile(t, share, "sub/recente.txt", "sub")
	old := time.Now().Add(-72 * time.Hour)
	mid := time.Now().Add(-2 * time.Hour)
	now := time.Now().Add(-time.Minute)
	_ = os.Chtimes(filepath.Join(share, "vecchio.txt"), old, old)
	_ = os.Chtimes(filepath.Join(share, "nuovo.txt"), mid, mid)
	_ = os.Chtimes(filepath.Join(share, "sub", "recente.txt"), now, now)

	get := func(query string) ([]recentEntry, int) {
		req := httptest.NewRequest(http.MethodGet, "/api/recent"+query, nil)
		req.SetBasicAuth("andrea", "segreta")
		rec := doWeb(ctx, req)
		var rows []recentEntry
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
				t.Fatalf("recent JSON: %v body=%q", err, rec.Body.String())
			}
		}
		return rows, rec.Code
	}
	rows, code := get("?limit=2")
	if code != http.StatusOK || len(rows) != 2 {
		t.Fatalf("recent: %d %+v", code, rows)
	}
	if rows[0].Path != "sub/recente.txt" || rows[1].Path != "nuovo.txt" || rows[0].Name != "recente.txt" || rows[0].Size == 0 || rows[0].MTime == 0 {
		t.Fatalf("recent ordine/campi: %+v", rows)
	}
	// Internal directories are never listed.
	for _, row := range rows {
		if strings.Contains(row.Path, ".sync-trash") || strings.Contains(row.Path, ".nasbox-staging") {
			t.Fatalf("recent espone percorso interno: %+v", row)
		}
	}
	all, _ := get("?limit=50")
	if len(all) != 3 {
		t.Fatalf("recent totale: %+v", all)
	}
	// Cached scan: a new file is not visible until the cache expires.
	writeWebTestFile(t, share, "ultimissimo.txt", "ultimo")
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(filepath.Join(share, "ultimissimo.txt"), future, future)
	cached, _ := get("?limit=50")
	for _, row := range cached {
		if row.Name == "ultimissimo.txt" {
			t.Fatal("la cache recent non è stata usata")
		}
	}
	rt := ctx.webRuntime()
	rt.recentMu.Lock()
	rt.recentAt = time.Time{}
	rt.recentMu.Unlock()
	fresh, _ := get("?limit=50")
	if len(fresh) != 4 || fresh[0].Name != "ultimissimo.txt" {
		t.Fatalf("recent dopo scadenza cache: %+v", fresh)
	}
	if _, code := get("?limit=0"); code != http.StatusBadRequest {
		t.Fatalf("limit non valido: %d", code)
	}
}
