package ui

import (
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/widget"
)

func TestExternalLinksUseHttpsAndHook(t *testing.T) {
	c := newTestClient(t)
	got := []string{}
	c.openURL = func(raw string) { got = append(got, raw) }
	c.openExternal(githubProjectURL)
	c.openExternal(paypalDonateURL)
	c.openExternal("javascript:alert(1)")
	c.openExternal("http://example.com")
	if len(got) != 2 || got[0] != githubProjectURL || got[1] != paypalDonateURL {
		t.Fatalf("link aperti = %v", got)
	}
	if !strings.Contains(paypalDonateURL, "azanzani") || !strings.Contains(githubProjectURL, "buzzqw/NASBox") {
		t.Fatalf("URL di progetto/donazione errati: %q %q", githubProjectURL, paypalDonateURL)
	}
}

func TestHomeLinksAndDonateButtonExist(t *testing.T) {
	c := newTestClient(t)
	labels := []string{}
	for _, button := range findUI[*widget.Button](c.views[sectionStatus]) {
		labels = append(labels, button.Text)
	}
	joined := strings.Join(labels, "|")
	for _, want := range []string{"Dona", "GitHub", "Manuale"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("manca il pulsante %q nella home: %v", want, labels)
		}
	}
}

func TestHomeSummaryCountsRecentSevenDays(t *testing.T) {
	c := newTestClient(t)
	now := time.Now()
	c.recent = []recentItem{
		{Path: "a", Kind: "up", At: now.Add(-time.Hour)},
		{Path: "b", Kind: "up", At: now.Add(-2 * time.Hour)},
		{Path: "c", Kind: "down", At: now.Add(-3 * time.Hour)},
		{Path: "d", Kind: "del", At: now.Add(-4 * time.Hour)},
		{Path: "e", Kind: "conflict", At: now.Add(-5 * time.Hour)},
		{Path: "old", Kind: "up", At: now.Add(-8 * 24 * time.Hour)},
	}
	c.refreshHomeSummary()
	want := []string{"2", "1", "1", "1"}
	for index, label := range c.homeSummary {
		if label == nil || label.Text != want[index] {
			t.Fatalf("riepilogo[%d] = %v, atteso %q", index, label, want[index])
		}
	}
}
