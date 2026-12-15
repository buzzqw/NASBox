package pathsearch

import (
	"reflect"
	"testing"
)

func TestFoldAndNormalize(t *testing.T) {
	if got := Fold("Perché Città PIÙ"); got != "perche citta piu" {
		t.Fatalf("Fold = %q", got)
	}
	if got := Normalize("  perché   CITTÀ  "); !reflect.DeepEqual(got, []string{"perche", "citta"}) {
		t.Fatalf("Normalize = %#v", got)
	}
	if got := Normalize("   "); len(got) != 0 {
		t.Fatalf("empty Normalize = %#v", got)
	}
}

func TestScore(t *testing.T) {
	terms := func(q string) []string { return Normalize(q) }
	cases := []struct {
		path      string
		query     string
		wantScore int
		wantOK    bool
	}{
		{"Documenti/preventivo.txt", "preventivo", 6, true},         // basename prefix
		{"Documenti/preventivo.txt", "preventivo.txt", 16, true},    // exact basename + prefix
		{"Documenti/vecchio-preventivo.txt", "preventivo", 4, true}, // basename contains
		{"Archivio/Preventivo/nota.txt", "preventivo", 1, true},     // path contains only
		{"Documenti/Perché si fa.txt", "perche", 6, true},           // accent fold + prefix
		{"Documenti/preventivo.txt", "preventivo txt", 10, true},    // every term must match
		{"Documenti/preventivo.txt", "preventivo pdf", 0, false},    // one missing term
		{"Documenti/preventivo.txt", "   ", 0, false},               // empty query
	}
	for _, tc := range cases {
		score, ok := Score(tc.path, terms(tc.query))
		if ok != tc.wantOK || (ok && score != tc.wantScore) {
			t.Errorf("Score(%q, %q) = %d,%v want %d,%v", tc.path, tc.query, score, ok, tc.wantScore, tc.wantOK)
		}
	}
}

func TestRankOrdersTiesAndLimit(t *testing.T) {
	type item struct{ name string }
	candidates := []Candidate[item]{
		{Item: item{"folder"}, Path: "Archivio/preventivo/nota.txt", MTime: 100},
		{Item: item{"new"}, Path: "Documenti/preventivo-new.txt", MTime: 300},
		{Item: item{"old"}, Path: "Documenti/preventivo-old.txt", MTime: 100},
		{Item: item{"b"}, Path: "Documenti/preventivo-b.txt", MTime: 200},
		{Item: item{"a"}, Path: "Documenti/preventivo-a.txt", MTime: 200},
		{Item: item{"exact"}, Path: "Documenti/preventivo", MTime: 50},
		{Item: item{"other"}, Path: "Documenti/altro.txt", MTime: 999},
	}
	hits := Rank(candidates, "preventivo", 0)
	got := make([]string, 0, len(hits))
	for _, hit := range hits {
		got = append(got, hit.Item.name)
	}
	// exact has the highest score despite the oldest mtime; then prefix
	// matches by mtime desc, then path asc for equal mtime; path-only last.
	want := []string{"exact", "new", "a", "b", "old", "folder"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %#v, want %#v", got, want)
	}
	limited := Rank(candidates, "preventivo", 2)
	if len(limited) != 2 || limited[0].Item.name != "exact" || limited[1].Item.name != "new" {
		t.Fatalf("limited = %#v", limited)
	}
	if got := Rank(candidates, "   ", 0); got != nil {
		t.Fatalf("empty query = %#v", got)
	}
	if got := Rank(candidates, "inesistente", 0); got == nil || len(got) != 0 {
		t.Fatalf("no-match result must be empty non-nil: %#v", got)
	}
}
