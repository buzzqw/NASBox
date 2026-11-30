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

// The GitHub/Donate/Manual buttons used to sit in a row at the bottom of Home,
// duplicating the sidebar and Settings: they were removed to let the whole
// dashboard fit without scrolling. They must stay reachable from Settings.
func TestProjectLinksStayReachableFromSettings(t *testing.T) {
	c := newTestClient(t)
	labels := []string{}
	c.showSection(sectionSettings)
	for _, button := range findUI[*widget.Button](c.views[sectionSettings]) {
		labels = append(labels, button.Text)
	}
	joined := strings.Join(labels, "|")
	for _, want := range []string{"Dona", "GitHub", "Manuale"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("manca il pulsante %q nelle Impostazioni: %v", want, labels)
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
	// The compact line carries icon and caption too; the count is what matters.
	want := []string{"2", "1", "1", "1"}
	for index, label := range c.homeSummary {
		if label == nil || !strings.HasPrefix(label.Text, homeSummaryIcons[index]+" "+want[index]+" ") {
			t.Fatalf("riepilogo[%d] = %v, atteso inizio %q", index, label, homeSummaryIcons[index]+" "+want[index]+" ")
		}
	}
}
