package main

import (
	"math"
	"os"
	"runtime/debug"
	"testing"
)

// unsetEnvForTest removes key for the duration of the test: LookupEnv
// distinguishes unset from set-but-empty, and applyGUIMemoryLimit relies on
// that distinction to respect an explicit GOMEMLIMIT.
func unsetEnvForTest(t *testing.T, key string) {
	t.Helper()
	previous, had := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(key, previous)
		}
	})
}

func TestApplyGUIMemoryLimitWhenUnset(t *testing.T) {
	previous := debug.SetMemoryLimit(math.MaxInt64)
	defer debug.SetMemoryLimit(previous)

	unsetEnvForTest(t, "GOMEMLIMIT")
	if !applyGUIMemoryLimit() {
		t.Fatal("without GOMEMLIMIT, applyGUIMemoryLimit must apply the default")
	}
	applied := debug.SetMemoryLimit(math.MaxInt64)
	if applied != guiMemoryLimitBytes {
		t.Fatalf("limit = %d, want guiMemoryLimitBytes (%d)", applied, int64(guiMemoryLimitBytes))
	}
	if guiMemoryLimitBytes <= 0 || guiMemoryLimitBytes > 1<<30 {
		t.Fatalf("guiMemoryLimitBytes out of sane range: %d", guiMemoryLimitBytes)
	}
}

func TestApplyGUIMemoryLimitRespectsEnv(t *testing.T) {
	previous := debug.SetMemoryLimit(math.MaxInt64)
	defer debug.SetMemoryLimit(previous)

	// "off" is an explicit user choice: the default must not override it.
	t.Setenv("GOMEMLIMIT", "off")
	if applyGUIMemoryLimit() {
		t.Fatal("with GOMEMLIMIT set, applyGUIMemoryLimit must not apply the default")
	}
	if got := debug.SetMemoryLimit(math.MaxInt64); got != math.MaxInt64 {
		t.Fatalf("limit changed despite GOMEMLIMIT: got %d, want MaxInt64 (unset)", got)
	}
}
