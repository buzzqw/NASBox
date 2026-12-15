package serverd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func parseSearchOutput(t *testing.T, data string) []manifestSearchEntry {
	t.Helper()
	lines := strings.Split(strings.TrimRight(data, "\n"), "\n")
	if len(lines) == 0 || lines[0] != "NASBOX_SEARCH_V1" {
		t.Fatalf("missing search header: %q", data)
	}
	entries := make([]manifestSearchEntry, 0)
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "TOTAL=") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 5 || fields[0] != "ROW" {
			t.Fatalf("unexpected row: %q", line)
		}
		size, _ := strconv.ParseInt(fields[3], 10, 64)
		mtime, _ := strconv.ParseInt(fields[4], 10, 64)
		entries = append(entries, manifestSearchEntry{
			Path: decodeField(fields[1]), Digest: fields[2], Size: size, MTimeNS: mtime,
		})
	}
	return entries
}

func TestParseSearchArgs(t *testing.T) {
	query, prefix, limit, err := parseSearchArgs([]string{"preventivo vecchio", "--limit", "25", "--path", "Documenti/Progetti"})
	if err != nil || query != "preventivo vecchio" || prefix != "Documenti/Progetti" || limit != 25 {
		t.Fatalf("args = %q %q %d %v", query, prefix, limit, err)
	}
	query, prefix, limit, err = parseSearchArgs([]string{"--limit=1500", "--path=Documenti", "preventivo"})
	if err != nil || query != "preventivo" || prefix != "Documenti" || limit != maxSearchLimit {
		t.Fatalf("flags before query: %q %q %d %v", query, prefix, limit, err)
	}
	query, prefix, limit, err = parseSearchArgs([]string{"preventivo"})
	if err != nil || query != "preventivo" || prefix != "" || limit != defaultSearchLimit {
		t.Fatalf("defaults: %q %q %d %v", query, prefix, limit, err)
	}
	query, _, _, err = parseSearchArgs([]string{"--", "--strano nome"})
	if err != nil || query != "--strano nome" {
		t.Fatalf("terminator: %q %v", query, err)
	}
	for _, tc := range []struct {
		args  []string
		query string
		pref  string
		lim   int
	}{
		{[]string{"--", "--foo"}, "--foo", "", defaultSearchLimit},
		{[]string{"--", "--"}, "--", "", defaultSearchLimit},
		{[]string{"--", "-x"}, "-x", "", defaultSearchLimit},
		{[]string{"--path", "Documenti", "--limit", "25", "--", "--foo bar"}, "--foo bar", "Documenti", 25},
	} {
		gotQuery, gotPrefix, gotLimit, err := parseSearchArgs(tc.args)
		if err != nil || gotQuery != tc.query || gotPrefix != tc.pref || gotLimit != tc.lim {
			t.Fatalf("parseSearchArgs(%q) = %q %q %d %v", tc.args, gotQuery, gotPrefix, gotLimit, err)
		}
	}
	for _, bad := range [][]string{
		{},
		{"   "},
		{"a", "b"},
		{"q", "--limit"},
		{"q", "--limit", "0"},
		{"q", "--limit", "-2"},
		{"q", "--limit", "abc"},
		{"q", "--path"},
		{"q", "--path="},
		{"q", "--path", "/etc"},
		{"q", "--path", ".."},
		{"q", "--path", "a/../b"},
		{"q", "--path", "a//b"},
		{"q", "--path", ".sync-trash"},
		{"q", "--path", "a/@eaDir/b"},
		{"q", "--unknown"},
	} {
		if _, _, _, err := parseSearchArgs(bad); err == nil {
			t.Errorf("args %q must be rejected", bad)
		}
	}
}

func TestManifestSearchFilteringRankingAndWire(t *testing.T) {
	ctx, _ := newTestContext(t)
	digestA := strings.Repeat("a", 64)
	digestB := strings.Repeat("b", 64)
	digestC := strings.Repeat("c", 64)
	digestD := strings.Repeat("d", 64)
	digestE := strings.Repeat("e", 64)
	digestF := strings.Repeat("f", 64)
	digestG := strings.Repeat("1", 64)
	manifest := "NASBOX_MANIFEST_V1\n" +
		"Documenti/preventivo.txt\t" + digestA + "\t100\t500\tdev\t100\n" +
		"Documenti/preventivo-old.txt\t" + digestB + "\t50\t400\tdev\t101\n" +
		"Archivio/Preventivo/nota.txt\t" + digestC + "\t30\t800\tdev\t102\n" +
		"Documenti/Perché si fa.txt\t" + digestD + "\t20\t900\tdev\t103\n" +
		"RPG/.sync-trash/x\t" + digestE + "\t1\t900\tdev\t104\n" +
		"Documenti/gone.txt\t\t0\t0\tdev\t105\n" +
		"Documenti/old-live.txt\t" + digestG + "\t7\t1\tdev\t1\n"
	writeMetadataFixture(t, ctx, manifest, "NASBOX_JOURNAL_V1\n", 10)
	if err := ctx.appendTransaction("tx1", "dev", []string{
		journalRowPUT("Documenti/preventivo-nuovo.txt", digestF, "60", "600", "dev", "200", "dev:1"),
	}); err != nil {
		t.Fatal(err)
	}
	ctx.Config["TOMBSTONE_TTL_DAYS"] = "1"

	var out bytes.Buffer
	if err := runManifestSearch(ctx, []string{"preventivo"}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "\nTOTAL=4\n") {
		t.Fatalf("TOTAL wrong: %s", text)
	}
	entries := parseSearchOutput(t, text)
	wantPaths := []string{
		"Documenti/preventivo-nuovo.txt",
		"Documenti/preventivo.txt",
		"Documenti/preventivo-old.txt",
		"Archivio/Preventivo/nota.txt",
	}
	if len(entries) != len(wantPaths) {
		t.Fatalf("entries = %+v", entries)
	}
	for i, want := range wantPaths {
		if entries[i].Path != want {
			t.Fatalf("order[%d] = %q, want %q (all=%+v)", i, entries[i].Path, want, entries)
		}
	}
	if entries[0].Digest != digestF || entries[0].Size != 60 || entries[0].MTimeNS != 600 {
		t.Fatalf("row fields = %+v", entries[0])
	}
	if strings.Contains(text, "gone.txt") || strings.Contains(text, ".sync-trash") {
		t.Fatalf("tombstone or internal path leaked: %s", text)
	}

	// Live entries are unaffected by the tombstone cutoff even when old.
	out.Reset()
	if err := runManifestSearch(ctx, []string{"old-live"}, &out); err != nil {
		t.Fatal(err)
	}
	if entries := parseSearchOutput(t, out.String()); len(entries) != 1 || entries[0].Path != "Documenti/old-live.txt" {
		t.Fatalf("old live file missing: %s", out.String())
	}

	// Accent folding and multi-word AND.
	out.Reset()
	if err := runManifestSearch(ctx, []string{"perche si"}, &out); err != nil {
		t.Fatal(err)
	}
	if entries := parseSearchOutput(t, out.String()); len(entries) != 1 || entries[0].Path != "Documenti/Perché si fa.txt" {
		t.Fatalf("accent match: %s", out.String())
	}

	// Prefix is component-aware and equality matches a single file.
	out.Reset()
	if err := runManifestSearch(ctx, []string{"preventivo", "--path", "Documenti"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, entry := range parseSearchOutput(t, out.String()) {
		if !strings.HasPrefix(entry.Path, "Documenti/") {
			t.Fatalf("prefix filter leaked %q", entry.Path)
		}
	}
	out.Reset()
	if err := runManifestSearch(ctx, []string{"preventivo", "--path", "Documenti/preventivo.txt"}, &out); err != nil {
		t.Fatal(err)
	}
	if entries := parseSearchOutput(t, out.String()); len(entries) != 1 || entries[0].Path != "Documenti/preventivo.txt" {
		t.Fatalf("exact prefix match: %s", out.String())
	}
	out.Reset()
	if err := runManifestSearch(ctx, []string{"preventivo", "--path", "Doc"}, &out); err != nil {
		t.Fatal(err)
	}
	if entries := parseSearchOutput(t, out.String()); len(entries) != 0 {
		t.Fatalf("partial component prefix must not match: %+v", entries)
	}
	out.Reset()
	if err := runManifestSearch(ctx, []string{"preventivo", "--path", "Documenti2"}, &out); err != nil {
		t.Fatal(err)
	}
	if entries := parseSearchOutput(t, out.String()); len(entries) != 0 {
		t.Fatalf("sibling prefix must not match: %+v", entries)
	}
	if err := runManifestSearch(ctx, []string{"preventivo", "--path", "Documenti/../etc"}, &out); err == nil {
		t.Fatal("invalid prefix must error")
	}
}

func TestManifestSearchLimitAndTieBreak(t *testing.T) {
	ctx, _ := newTestContext(t)
	digest := strings.Repeat("a", 64)
	manifest := "NASBOX_MANIFEST_V1\n" +
		"a/preventivo.txt\t" + digest + "\t1\t100\tdev\t100\n" +
		"b/preventivo.txt\t" + digest + "\t1\t100\tdev\t100\n" +
		"c/preventivo.txt\t" + digest + "\t1\t200\tdev\t100\n" +
		"Documenti/preventivo\t" + digest + "\t1\t50\tdev\t100\n"
	writeMetadataFixture(t, ctx, manifest, "NASBOX_JOURNAL_V1\n", 1)

	var out bytes.Buffer
	if err := runManifestSearch(ctx, []string{"preventivo", "--limit", "2"}, &out); err != nil {
		t.Fatal(err)
	}
	entries := parseSearchOutput(t, out.String())
	if len(entries) != 2 || entries[0].Path != "Documenti/preventivo" || entries[1].Path != "c/preventivo.txt" {
		t.Fatalf("limit/rank = %+v", entries)
	}
	if !strings.Contains(out.String(), "TOTAL=2\n") {
		t.Fatalf("TOTAL must be returned rows: %s", out.String())
	}
	out.Reset()
	if err := runManifestSearch(ctx, []string{"preventivo"}, &out); err != nil {
		t.Fatal(err)
	}
	entries = parseSearchOutput(t, out.String())
	got := make([]string, len(entries))
	for i, entry := range entries {
		got[i] = entry.Path
	}
	want := []string{"Documenti/preventivo", "c/preventivo.txt", "a/preventivo.txt", "b/preventivo.txt"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("tie order = %v, want %v", got, want)
	}
}

func TestManifestSearchEscapesPathFields(t *testing.T) {
	ctx, _ := newTestContext(t)
	original := "Documenti/strano%tab\tnewline\nfine.txt"
	encoded := encodeField(original)
	digest := strings.Repeat("a", 64)
	manifest := "NASBOX_MANIFEST_V1\n" + encoded + "\t" + digest + "\t12\t345\tdev\t100\n"
	writeMetadataFixture(t, ctx, manifest, "NASBOX_JOURNAL_V1\n", 1)

	var out bytes.Buffer
	if err := runManifestSearch(ctx, []string{"strano"}, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[1], "ROW\t"+encoded+"\t") {
		t.Fatalf("wire must encode path safely: %q", out.String())
	}
	entries := parseSearchOutput(t, out.String())
	if len(entries) != 1 || entries[0].Path != original {
		t.Fatalf("roundtrip = %+v, want %q", entries, original)
	}
}

func TestManifestSearchFallsBackWithoutIndex(t *testing.T) {
	ctx, _ := newTestContext(t)
	digest := strings.Repeat("a", 64)
	original := "Documenti/strano%09x\t.txt"
	manifest := "NASBOX_MANIFEST_V1\n" +
		encodeField(original) + "\t" + digest + "\t12\t345\tdev\t100\n" +
		"Documenti/gone.txt\t\t0\t0\tdev\t100\n" +
		"Documenti/.sync-trash/hidden.txt\t" + digest + "\t1\t1\tdev\t100\n"
	writeMetadataFixture(t, ctx, manifest, "NASBOX_JOURNAL_V1\n", 1)
	// Make the derived SQLite path unusable so the command must use the
	// legacy text renderer.
	if err := os.MkdirAll(filepath.Join(ctx.StateDir, metadataDBName), 0o700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runManifestSearch(ctx, []string{"strano"}, &out); err != nil {
		t.Fatal(err)
	}
	entries := parseSearchOutput(t, out.String())
	if len(entries) != 1 || entries[0].Path != original || entries[0].Digest != digest {
		t.Fatalf("fallback result = %+v (%s)", entries, out.String())
	}
	out.Reset()
	if err := runManifestSearch(ctx, []string{"hidden"}, &out); err != nil {
		t.Fatal(err)
	}
	if entries := parseSearchOutput(t, out.String()); len(entries) != 0 {
		t.Fatalf("internal path leaked in fallback: %+v", entries)
	}
}

func TestDispatchSearchWritesProtocol(t *testing.T) {
	ctx, _ := newTestContext(t)
	digest := strings.Repeat("a", 64)
	manifest := "NASBOX_MANIFEST_V1\nDocumenti/preventivo.txt\t" + digest + "\t5\t10\tdev\t100\n"
	writeMetadataFixture(t, ctx, manifest, "NASBOX_JOURNAL_V1\n", 1)
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	dispatchErr := Dispatch(ctx, "--search", []string{"preventivo"})
	_ = w.Close()
	os.Stdout = old
	data, readErr := io.ReadAll(r)
	_ = r.Close()
	if dispatchErr != nil || readErr != nil {
		t.Fatalf("dispatch err=%v read=%v", dispatchErr, readErr)
	}
	if !strings.HasPrefix(string(data), "NASBOX_SEARCH_V1\nROW\tDocumenti/preventivo.txt\t"+digest) {
		t.Fatalf("dispatch output: %q", data)
	}
}

func TestManifestSearchCapabilityDeclared(t *testing.T) {
	ctx, _ := newTestContext(t)
	found := false
	for _, line := range capabilityValues(ctx) {
		if strings.HasPrefix(line, "CAPABILITIES=") {
			for _, cap := range strings.Split(strings.TrimPrefix(line, "CAPABILITIES="), ",") {
				if cap == "manifest_search_v1" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("manifest_search_v1 capability missing")
	}
}
