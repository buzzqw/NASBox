package remote

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestParseSearchEntries(t *testing.T) {
	digest := strings.Repeat("a", 64)
	output := []byte("NASBOX_SEARCH_V1\n" +
		"ROW\tDocumenti/preventivo.txt\t" + digest + "\t100\t500\n" +
		"ROW\tDocumenti/strano%25%09tab%0A.txt\t" + digest + "\t20\t600\n" +
		"ROW\tbad\t" + digest + "\tx\t700\n" +
		"ROW\ttoo-short\n" +
		"UNKNOWN\tignored\n" +
		"TOTAL=2\n")
	entries, err := parseSearchEntries(output)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0] != (SearchEntry{Path: "Documenti/preventivo.txt", Digest: digest, Size: 100, MTimeNS: 500}) {
		t.Fatalf("first = %+v", entries[0])
	}
	if entries[1].Path != "Documenti/strano%\ttab\n.txt" || entries[1].Size != 20 || entries[1].MTimeNS != 600 {
		t.Fatalf("decoded path row = %+v", entries[1])
	}
	for _, bad := range [][]byte{
		nil,
		[]byte("ROW\tpath\t" + digest + "\t1\t2\n"),
		[]byte("NASBOX_SEARCH_V2\nTOTAL=0\n"),
	} {
		if _, err := parseSearchEntries(bad); err == nil {
			t.Fatalf("missing/invalid header must error: %q", bad)
		}
	}
	empty, err := parseSearchEntries([]byte("NASBOX_SEARCH_V1\nTOTAL=0\n"))
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty result = %+v, err=%v", empty, err)
	}
}

func TestSearchViaFakeRun(t *testing.T) {
	cfg := testConfig()
	cfg.Set("nas_capabilities", "manifest_search_v1", false)
	client := NewWithConnection(cfg, Connection{Host: cfg.String("nas_lan")})
	var captured string
	digest := strings.Repeat("b", 64)
	fakeRunCommand(t, func(_ context.Context, _ []byte, name string, args ...string) ([]byte, []byte, error) {
		captured = name + " " + strings.Join(args, " ")
		return []byte("NASBOX_SEARCH_V1\nROW\tDocumenti/preventivo.txt\t" + digest + "\t100\t500\nTOTAL=1\n"), nil, nil
	})
	entries, err := client.Search("preventivo vecchio", "Documenti", 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != "Documenti/preventivo.txt" || entries[0].Digest != digest ||
		entries[0].Size != 100 || entries[0].MTimeNS != 500 {
		t.Fatalf("entries = %+v", entries)
	}
	for _, want := range []string{"--search", "preventivo vecchio", "--path", "Documenti", "--limit", "25"} {
		if !strings.Contains(captured, want) {
			t.Fatalf("command missing %q: %q", want, captured)
		}
	}

	// No prefix and no explicit limit must omit those flags.
	if _, err := client.Search("preventivo", "", 0); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(captured, "--path") || strings.Contains(captured, "--limit") {
		t.Fatalf("optional flags should be omitted: %q", captured)
	}
	if !strings.Contains(captured, "--search -- preventivo") {
		t.Fatalf("query must follow -- terminator: %q", captured)
	}
}

func TestSearchQueryStartingWithDashUsesTerminator(t *testing.T) {
	cfg := testConfig()
	cfg.Set("nas_capabilities", "manifest_search_v1", false)
	client := NewWithConnection(cfg, Connection{Host: cfg.String("nas_lan")})
	var captured string
	fakeRunCommand(t, func(_ context.Context, _ []byte, name string, args ...string) ([]byte, []byte, error) {
		captured = name + " " + strings.Join(args, " ")
		return []byte("NASBOX_SEARCH_V1\nTOTAL=0\n"), nil, nil
	})
	cases := []struct {
		query  string
		prefix string
		limit  int
		want   string
	}{
		{"--foo", "", 0, "--search -- --foo"},
		{"--", "", 0, "--search -- --"},
		{"-x", "", 0, "--search -- -x"},
		{"--foo bar", "Documenti", 25, "--search --path Documenti --limit 25 -- --foo bar"},
	}
	for _, tc := range cases {
		captured = ""
		if _, err := client.Search(tc.query, tc.prefix, tc.limit); err != nil {
			t.Fatalf("Search(%q): %v", tc.query, err)
		}
		// "bar" is part of a single quoted argv; check the prefix around it.
		if tc.query == "--foo bar" {
			if !strings.Contains(captured, "--search --path Documenti --limit 25 -- '--foo bar'") {
				t.Fatalf("argv = %q", captured)
			}
			continue
		}
		if !strings.Contains(captured, tc.want) {
			t.Fatalf("Search(%q) argv = %q, want substring %q", tc.query, captured, tc.want)
		}
	}
}

func TestSearchRequiresCapability(t *testing.T) {
	cfg := testConfig()
	cfg.Set("nas_capabilities", "rewind_v1", false)
	client := NewWithConnection(cfg, Connection{Host: cfg.String("nas_lan")})
	called := false
	fakeRunCommand(t, func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, []byte, error) {
		called = true
		return []byte("NASBOX_SEARCH_V1\nTOTAL=0\n"), nil, nil
	})
	_, err := client.Search("preventivo", "", 0)
	if !errors.Is(err, ErrSearchUnsupported) {
		t.Fatalf("want ErrSearchUnsupported, got %v", err)
	}
	if called {
		t.Fatal("runCommand must not be called without the capability")
	}
}
