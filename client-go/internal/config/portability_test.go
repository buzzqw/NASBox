package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportConfigIncludesSettingsButNotRuntimeOrSecrets(t *testing.T) {
	cfg := New("")
	_ = cfg.Set("nas_lan", "192.168.1.119", false)
	_ = cfg.Set("exclude_patterns", []any{"build", "*.tmp"}, false)
	_ = cfg.Set("server_lock_held", true, false)
	_ = cfg.Set("nas_capabilities", "chunk_transfer_v3", false)
	_ = cfg.Set("password", "non-esportare", false)
	data, err := ExportConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var bundle configBundle
	if err := json.Unmarshal(data, &bundle); err != nil {
		t.Fatal(err)
	}
	if bundle.SchemaVersion != configBundleSchema || bundle.App != "NASBox" {
		t.Fatalf("bundle non valido: %+v", bundle)
	}
	if bundle.Config["nas_lan"] != "192.168.1.119" {
		t.Fatalf("impostazione utente persa: %+v", bundle.Config)
	}
	for _, key := range []string{"server_lock_held", "nas_capabilities", "password"} {
		if _, ok := bundle.Config[key]; ok {
			t.Fatalf("chiave non portabile esportata: %s", key)
		}
	}
}

func TestImportConfigRoundTripAndBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client.json")
	source := New(path)
	_ = source.Set("nas_lan", "nas.example", true)
	_ = source.Set("sync_mode", "pull_only", true)
	_ = source.Set("local_root", filepath.Join(t.TempDir(), "NASBox"), true)
	data, err := ExportConfig(source)
	if err != nil {
		t.Fatal(err)
	}

	target := New(path)
	_ = target.Set("nas_lan", "old.example", true)
	backup, err := ImportConfig(target, data)
	if err != nil {
		t.Fatal(err)
	}
	if target.String("nas_lan") != "nas.example" || target.String("sync_mode") != "pull_only" {
		t.Fatalf("config non importata: lan=%q mode=%q", target.String("nas_lan"), target.String("sync_mode"))
	}
	if backup == "" {
		t.Fatal("backup precedente non creato")
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup mancante: %v", err)
	}
	reloaded, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.String("nas_lan") != "nas.example" {
		t.Fatalf("import non persistito: %q", reloaded.String("nas_lan"))
	}
}

func TestImportConfigRejectsInvalidBundleWithoutChangingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client.json")
	cfg := New(path)
	_ = cfg.Set("nas_lan", "keep.example", true)
	before, _ := os.ReadFile(path)
	if _, err := ImportConfig(cfg, []byte(`{"schema_version":1,"config":{"ssh_port":70000}}`)); err == nil {
		t.Fatal("porta non valida accettata")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("config cambiata nonostante import non valido")
	}
}

func TestReadConfigBundleAcceptsPlainClientJSON(t *testing.T) {
	values, err := ReadConfigBundle([]byte(`{"nas_lan":"nas.example","exclude_patterns":["build"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if values["nas_lan"] != "nas.example" {
		t.Fatalf("valore non letto: %+v", values)
	}
	if !strings.Contains(stringMustJSON(t, values), "build") {
		t.Fatal("pattern non letti")
	}
}

func stringMustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDesktopNotificationsIsPortableAndOnByDefault(t *testing.T) {
	cfg := New("")
	if !cfg.Bool("desktop_notifications") {
		t.Fatal("desktop notifications must be enabled by default")
	}
	if err := cfg.Set("desktop_notifications", false, false); err != nil {
		t.Fatal(err)
	}
	data, err := ExportConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var bundle configBundle
	if err := json.Unmarshal(data, &bundle); err != nil {
		t.Fatal(err)
	}
	value, ok := bundle.Config["desktop_notifications"]
	if !ok {
		t.Fatal("desktop_notifications missing from the exported bundle")
	}
	if value != false {
		t.Fatalf("desktop_notifications = %v, want false", value)
	}
}
