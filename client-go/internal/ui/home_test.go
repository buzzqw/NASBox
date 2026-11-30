package ui

import (
	"strings"
	"testing"

	"nasbox-go/internal/metrics"
)

func TestHomeNASCardShowsHealth(t *testing.T) {
	usage := 12.7
	total := int64(1000)
	available := int64(300)
	sample := metrics.Sample{
		CPUUsagePercent: &usage, MemTotalBytes: total, MemAvailableBytes: available,
		UptimeSeconds: 3*86400 + 5*3600, DiskUsagePercent: 70,
	}
	text := homeHealthText(sample)
	for _, want := range []string{"CPU 13%", "RAM", "Carico nella norma"} {
		if !strings.Contains(text, want) {
			t.Fatalf("riga salute NAS = %q, manca %q", text, want)
		}
	}
	// Uptime moved to the NAS page: on the half-width home card it wrapped the
	// health line onto a second row for nothing actionable.
	if strings.Contains(text, "up ") {
		t.Fatalf("la riga salute della home non deve riportare l'uptime: %q", text)
	}
	usage = 90
	text = homeHealthText(sample)
	if !strings.Contains(text, "CPU") || !strings.Contains(strings.ToLower(text), "attenzione") {
		t.Fatalf("con CPU alta la riga deve avvisare: %q", text)
	}
}
