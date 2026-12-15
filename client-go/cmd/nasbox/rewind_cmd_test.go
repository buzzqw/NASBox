package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"nasbox-go/internal/config"
)

func TestParseRewindArgsFlagPlacement(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want rewindOptions
	}{
		{
			name: "execute before date and path",
			args: []string{"--execute", "2026-12-01", "--path", "docs/a"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"docs/a"}, Execute: true},
		},
		{
			name: "date before execute and path",
			args: []string{"2026-12-01", "--execute", "--path", "docs/a"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"docs/a"}, Execute: true},
		},
		{
			name: "date path then execute",
			args: []string{"2026-12-01", "--path", "docs/a", "--execute"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"docs/a"}, Execute: true},
		},
		{
			name: "to path with space and execute",
			args: []string{"--to", "2026-12-01", "--path", "a b", "--execute"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"a b"}, Execute: true},
		},
		{
			name: "equals forms",
			args: []string{"--path=docs/a", "--to=2026-12-01", "--execute=true"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"docs/a"}, Execute: true},
		},
		{
			name: "single dash forms",
			args: []string{"-to", "2026-12-01", "-path", "docs/a", "-execute"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"docs/a"}, Execute: true},
		},
		{
			name: "path only opens dialog",
			args: []string{"--path", "docs/a"},
			want: rewindOptions{Paths: []string{"docs/a"}},
		},
		{
			name: "path then legacy date",
			args: []string{"--path", "docs/a", "2026-12-01"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"docs/a"}},
		},
		{
			// Documented legacy behavior: a non-absolute positional after
			// --path is still the date, not an extra path.
			name: "relative trailing positional stays date",
			args: []string{"--path", "docs/a", "extra"},
			want: rewindOptions{To: "extra", Paths: []string{"docs/a"}},
		},
		{
			name: "date only whole tree",
			args: []string{"2026-12-01"},
			want: rewindOptions{To: "2026-12-01"},
		},
		{
			name: "file manager multiple absolute paths",
			args: []string{"--path", "/nas/a", "/nas/b"},
			want: rewindOptions{Paths: []string{"/nas/a", "/nas/b"}},
		},
		{
			name: "to plus file manager paths",
			args: []string{"--to", "2026-12-01", "--path", "docs/a", "/nas/b", "--execute"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"docs/a", "/nas/b"}, Execute: true},
		},
		{
			name: "repeated path flag",
			args: []string{"--path", "docs/a", "--path", "docs/b", "--to", "2026-12-01"},
			want: rewindOptions{To: "2026-12-01", Paths: []string{"docs/a", "docs/b"}},
		},
		{
			name: "execute false explicit",
			args: []string{"--to", "2026-12-01", "--execute=false"},
			want: rewindOptions{To: "2026-12-01"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseRewindArgs(tc.args)
			if err != nil {
				t.Fatalf("parseRewindArgs(%q): %v", tc.args, err)
			}
			if got.To != tc.want.To || got.Execute != tc.want.Execute || !reflect.DeepEqual(got.Paths, tc.want.Paths) {
				t.Fatalf("parseRewindArgs(%q) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}
}

func TestParseRewindArgsRejectsInvalidArguments(t *testing.T) {
	cases := [][]string{
		nil,
		{},
		{"--unknown"},
		{"2026-12-01", "--unknown"},
		{"-x"},
		{"2026-12-01", "-x"},
		{"--to"},
		{"--path"},
		{"--path="},
		{"--to="},
		{"--execute=maybe", "2026-12-01"},
		{"--path", "docs/a", "--execute"},
		{"--to", "2026-12-01", "extra"},
		{"2026-12-01", "extra"},
		{"2026-12-01", "2026-12-02", "--path", "docs/a"},
	}
	for _, args := range cases {
		if got, err := parseRewindArgs(args); err == nil {
			t.Errorf("parseRewindArgs(%q) = %+v, want error", args, got)
		}
	}
}

func TestRewindRejectsRootPath(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "nas")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.New("")
	if err := cfg.Set("local_root", root, false); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{root, root + string(filepath.Separator), ".", "./", "a/.."} {
		if !rewindTargetIsRoot(cfg, raw) {
			t.Fatalf("rewindTargetIsRoot(%q) = false, want true", raw)
		}
	}
	for _, raw := range []string{"", "docs/a", filepath.Join(root, "docs")} {
		if rewindTargetIsRoot(cfg, raw) {
			t.Fatalf("rewindTargetIsRoot(%q) = true, want false", raw)
		}
	}
	if msg := rewindPathError("."); !strings.Contains(msg, "senza --path") {
		t.Fatalf("root error message = %q", msg)
	}
}

func TestRewindIPCConfigRouting(t *testing.T) {
	defaultPath := config.DefaultPath()
	other := filepath.Join(t.TempDir(), "custom.json")
	if !rewindIPCAllowed("", defaultPath) {
		t.Fatal("no --config must allow IPC")
	}
	if !rewindIPCAllowed(defaultPath, defaultPath) {
		t.Fatal("explicit default --config must allow IPC")
	}
	if rewindIPCAllowed(other, defaultPath) {
		t.Fatal("custom --config must not allow IPC")
	}
	if rewindIPCAllowed(other, "") {
		t.Fatal("custom --config with unknown default must not allow IPC")
	}

	oldSend := sendIPC
	t.Cleanup(func() { sendIPC = oldSend })
	called := false
	sendIPC = func(command, argument string) (string, error) {
		called = true
		if command != "rewind" || argument != "docs/a" {
			t.Fatalf("sendIPC(%q, %q)", command, argument)
		}
		return "ok", nil
	}
	err := rewindSendDialogAction(other, "docs/a")
	if err == nil || !strings.Contains(err.Error(), "--config") {
		t.Fatalf("custom config error = %v", err)
	}
	if called {
		t.Fatal("custom --config must not call sendIPC")
	}
	if err := rewindSendDialogAction(defaultPath, "docs/a"); err != nil {
		t.Fatalf("default config dialog action: %v", err)
	}
	if !called {
		t.Fatal("default config must call sendIPC")
	}
}
