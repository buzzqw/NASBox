package remote

import (
	"testing"
	"time"
)

func TestParseRewindTime(t *testing.T) {
	cases := []struct {
		in   string
		want time.Time
	}{
		{"2026-12-01 15:04", time.Date(2026, 12, 1, 15, 4, 0, 0, time.Local)},
		{"2026-12-01 15:04:05", time.Date(2026, 12, 1, 15, 4, 5, 0, time.Local)},
		{"2026-12-01", time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)},
		{"2026-12-01T15:04:05+01:00", time.Date(2026, 12, 1, 15, 4, 5, 0, time.FixedZone("", 3600))},
		{"1700000000", time.Unix(1700000000, 0)},
	}
	for _, tc := range cases {
		got, err := ParseRewindTime(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if !got.Equal(tc.want) {
			t.Fatalf("%q: got %v want %v", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"", "ieri", "2026-13-40", "abc"} {
		if _, err := ParseRewindTime(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func TestParseRewindPlanAndResult(t *testing.T) {
	plan, err := ParseRewindPlan([]byte("REWIND_PLAN_V1\nTARGET_TS=500\nKEEP_COMMITS=0\nTOTAL_COMMITS=1\nRESTORE=1\nDELETE=1\nUNAVAILABLE=0\nRESTORE\tdoc%25a.txt\tabc\t12\t1700000000000000000\tdev:9\nDELETE\tgone.txt\n"))
	if err != nil {
		t.Fatal(err)
	}
	if plan.TargetTS != 500 || len(plan.Restores) != 1 || plan.Restores[0].Path != "doc%a.txt" || plan.Restores[0].Size != 12 {
		t.Fatalf("plan: %+v", plan)
	}
	if len(plan.Deletes) != 1 || plan.Deletes[0] != "gone.txt" {
		t.Fatalf("deletes: %+v", plan.Deletes)
	}
	// PATH= echoes the server-side subtree filter (field-encoded).
	plan, err = ParseRewindPlan([]byte("REWIND_PLAN_V1\nTARGET_TS=500\nPATH=dir%25a.txt\nKEEP_COMMITS=0\nTOTAL_COMMITS=1\nRESTORE=1\nRESTORE\tdir%25a.txt\tabc\t12\t1700000000000000000\tdev:9\n"))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Path != "dir%a.txt" {
		t.Fatalf("plan.Path: got %q want %q", plan.Path, "dir%a.txt")
	}
	result, err := ParseRewindResult([]byte("REWIND_DONE_V1\nRESTORED=3\nDELETED=1\nFAILED=0\nUNAVAILABLE=2\n"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Restored != 3 || result.Deleted != 1 || result.Unavailable != 2 {
		t.Fatalf("result: %+v", result)
	}
}
