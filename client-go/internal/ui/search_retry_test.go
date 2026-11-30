package ui

import (
	"testing"
	"time"
)

func TestSearchRetryDelayGrowsAndCaps(t *testing.T) {
	cases := []struct {
		failures int
		want     time.Duration
	}{
		{1, time.Second},
		{2, 5 * time.Second},
		{3, 15 * time.Second},
		{4, time.Minute},
		{20, time.Minute},
	}
	for _, tc := range cases {
		if got := searchRetryDelay(tc.failures); got != tc.want {
			t.Fatalf("failures=%d: got %v, want %v", tc.failures, got, tc.want)
		}
	}
}
