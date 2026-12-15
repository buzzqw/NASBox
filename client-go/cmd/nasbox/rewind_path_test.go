package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRewindRelativePath(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{".", ".", false},
		{"a.txt", "a.txt", false},
		{filepath.Join("dir", "a.txt"), "dir/a.txt", false},
		{"./dir/a.txt", "dir/a.txt", false},
		{filepath.Join(root, "dir", "a.txt"), "dir/a.txt", false},
		{filepath.Join(root, "a.txt"), "a.txt", false},
		{root, ".", false},
		{filepath.Join(t.TempDir(), "a.txt"), "", true},
		{"/nonexistent-outside-root/a.txt", "", true},
	}
	for _, tc := range cases {
		got, err := rewindRelativePath(root, tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("rewindRelativePath(%q) = %q, want error", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("rewindRelativePath(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	// An absolute path without a configured root cannot be converted.
	if _, err := rewindRelativePath("", filepath.Join(root, "a.txt")); err == nil {
		t.Fatal("absolute path with empty root must fail")
	}
	// A relative path does not need the root.
	if got, err := rewindRelativePath("", "dir/a.txt"); err != nil || got != "dir/a.txt" {
		t.Fatalf("relative path with empty root: %q, %v", got, err)
	}
}
