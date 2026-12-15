package remote

import (
	"context"
	"strings"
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

func TestParseRewindDates(t *testing.T) {
	options, err := parseRewindDates([]byte("REWIND_DATES_V1\nDATE\t2500\t4\t2\nSOMETHING_ELSE\tignored\nDATE\t1500\t2\t1\nTOTAL_COMMITS=4\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []RewindDateOption{
		{Unix: 2500, Touched: 2, Commit: 4},
		{Unix: 1500, Touched: 1, Commit: 2},
	}
	if len(options) != len(want) {
		t.Fatalf("options=%+v, want %+v", options, want)
	}
	for i := range want {
		if options[i] != want[i] {
			t.Fatalf("options=%+v, want %+v", options, want)
		}
	}
	// Missing header (stale server): must error, not silently return empty.
	if _, err := parseRewindDates([]byte("DATE\t2500\t4\t2\nTOTAL_COMMITS=4\n")); err == nil {
		t.Fatal("missing REWIND_DATES_V1 header must be an error")
	}
	// Header with no dates is valid.
	options, err = parseRewindDates([]byte("REWIND_DATES_V1\nTOTAL_COMMITS=0\n"))
	if err != nil || len(options) != 0 {
		t.Fatalf("empty dates: options=%+v err=%v", options, err)
	}
}

func TestRewindDatesViaFakeRun(t *testing.T) {
	cfg := testConfig()
	cfg.Set("nas_capabilities", "rewind_v1,rewind_path_v1,rewind_dates_v1", false)
	client := NewWithConnection(cfg, Connection{Host: cfg.String("nas_lan")})
	var captured string
	fakeRunCommand(t, func(_ context.Context, _ []byte, name string, args ...string) ([]byte, []byte, error) {
		captured = name + " " + strings.Join(args, " ")
		return []byte("REWIND_DATES_V1\nDATE\t2500\t4\t2\nDATE\t1000\t1\t1\nTOTAL_COMMITS=4\n"), nil, nil
	})

	options, err := client.RewindDates("")
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 2 || options[0] != (RewindDateOption{Unix: 2500, Touched: 2, Commit: 4}) || options[1] != (RewindDateOption{Unix: 1000, Touched: 1, Commit: 1}) {
		t.Fatalf("options=%+v", options)
	}
	if !strings.Contains(captured, "--rewind-dates") {
		t.Fatalf("command must call --rewind-dates: %q", captured)
	}
	if strings.Contains(captured, "a.txt") {
		t.Fatalf("whole-tree call must not pass a path: %q", captured)
	}

	options, err = client.RewindDates("dir/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 2 {
		t.Fatalf("options=%+v", options)
	}
	if !strings.Contains(captured, "--rewind-dates") || !strings.Contains(captured, "dir/a.txt") {
		t.Fatalf("scoped call must pass the path: %q", captured)
	}

	// "." also means whole tree: no path argument.
	if _, err := client.RewindDates("."); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(captured, " .") || strings.Contains(captured, " . ") {
		t.Fatalf("'.' must not be passed as a path: %q", captured)
	}
}

func TestRewindDatesRequiresCapability(t *testing.T) {
	cfg := testConfig()
	cfg.Set("nas_capabilities", "rewind_v1,rewind_path_v1", false)
	client := NewWithConnection(cfg, Connection{Host: cfg.String("nas_lan")})
	called := false
	fakeRunCommand(t, func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, []byte, error) {
		called = true
		return []byte("REWIND_DATES_V1\nTOTAL_COMMITS=0\n"), nil, nil
	})
	_, err := client.RewindDates("")
	if err == nil || !strings.Contains(err.Error(), "rewind_dates_v1") {
		t.Fatalf("missing capability must error mentioning rewind_dates_v1: %v", err)
	}
	if called {
		t.Fatal("runCommand must not be called without the capability")
	}
}
