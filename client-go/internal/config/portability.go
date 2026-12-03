package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const configBundleSchema = 1

type configBundle struct {
	SchemaVersion int            `json:"schema_version"`
	App           string         `json:"app"`
	ExportedAt    string         `json:"exported_at"`
	Config        map[string]any `json:"config"`
}

// Runtime state is deliberately not portable: it belongs to the local SQLite
// database, the current SSH lease or the last server probe.
var runtimeConfigKeys = map[string]bool{
	"effective_transfer_backend":       true,
	"journal_error":                    true,
	"last_integrity_check_ts":          true,
	"last_integrity_error":             true,
	"last_integrity_files":             true,
	"last_integrity_mismatches":        true,
	"last_manifest_repository":         true,
	"last_manifest_revision":           true,
	"pause_until":                      true,
	"paused":                           true,
	"remote_chunk_transfer_available":  true,
	"remote_causal_versions_available": true,
	"remote_change_feed_available":     true,
	"remote_journal_ready":             true,
	"remote_repository_ready":          true,
	"server_lock_age_seconds":          true,
	"server_lock_held":                 true,
	"server_lock_owner_host":           true,
	"server_lock_owner_id":             true,
	"server_lock_owner_pid":            true,
	"server_lock_started_at":           true,
	"server_state_dir_remote":          true,
	"server_version":                   true,
	"nas_capabilities":                 true,
	"nas_cpu_count":                    true,
	"nas_mem_total_mb":                 true,
	"nas_disk_rotational":              true,
	"nas_rsync_path":                   true,
	"nas_rsync_version":                true,
	"nas_rsync_system_version":         true,
	"nas_fs_type":                      true,
	"nas_file_states_parallelism":      true,
}

func portableConfigKey(key string) bool {
	if runtimeConfigKeys[key] {
		return false
	}
	lower := strings.ToLower(key)
	for _, token := range []string{"password", "private_key", "secret", "token"} {
		if strings.Contains(lower, token) {
			return false
		}
	}
	return true
}

// ExportConfig returns a versioned JSON bundle with all user settings. Private
// keys, passwords and runtime state are never included.
func ExportConfig(cfg *Config) ([]byte, error) {
	if cfg == nil {
		return nil, fmt.Errorf("configurazione non disponibile")
	}
	cfg.mu.RLock()
	values := make(map[string]any, len(cfg.Data))
	for key, value := range cfg.Data {
		if portableConfigKey(key) {
			values[key] = value
		}
	}
	cfg.mu.RUnlock()
	bundle := configBundle{
		SchemaVersion: configBundleSchema,
		App:           "NASBox",
		ExportedAt:    time.Now().UTC().Format(time.RFC3339),
		Config:        values,
	}
	return json.MarshalIndent(bundle, "", "  ")
}

// ReadConfigBundle accepts both a NASBox export bundle and a plain client.json
// object. It validates the portable subset before any file is written.
func ReadConfigBundle(data []byte) (map[string]any, error) {
	var envelope map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&envelope); err != nil {
		return nil, fmt.Errorf("file di configurazione non valido: %w", err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("file di configurazione vuoto")
	}
	values := envelope
	if rawSchema, ok := envelope["schema_version"]; ok {
		schema, err := bundleInt(rawSchema)
		if err != nil || schema != configBundleSchema {
			return nil, fmt.Errorf("versione bundle non supportata: %v", rawSchema)
		}
		rawConfig, ok := envelope["config"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("bundle senza oggetto config")
		}
		values = rawConfig
	}
	return sanitizePortableConfig(values)
}

func sanitizePortableConfig(values map[string]any) (map[string]any, error) {
	clean := make(map[string]any, len(values))
	for key, value := range values {
		if portableConfigKey(key) {
			clean[key] = value
		}
	}
	for _, key := range []string{
		"local_root", "nas_lan", "nas_wan", "nas_user", "jump_host", "jump_user",
		"remote_prefix", "remote_server_script", "ssh_known_hosts", "repository_id",
		"transfer_backend", "sync_mode", "conflict_policy", "mode", "language",
	} {
		if value, ok := clean[key]; ok {
			text, ok := value.(string)
			if !ok || strings.ContainsRune(text, 0) {
				return nil, fmt.Errorf("valore non valido per %s", key)
			}
		}
	}
	for _, key := range []string{
		"ssh_port", "jump_port", "poll_interval", "change_feed_wait_seconds",
		"debounce_seconds", "full_pull_interval_seconds", "metrics_refresh_seconds",
		"max_delete_files", "max_delete_files_per_window", "delete_safety_window_seconds",
		"delete_confirmation_seconds", "delete_dir_guard_min_files", "retention_days_local",
		"retention_days_remote", "tombstone_ttl_days", "integrity_check_interval_seconds", "integrity_check_sample_size",
		"integrity_audit_interval_days", "integrity_audit_batch_size",
	} {
		if value, ok := clean[key]; ok {
			n, err := bundleInt(value)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("valore non valido per %s", key)
			}
		}
	}
	for _, key := range []string{"ssh_port", "jump_port"} {
		if value, ok := clean[key]; ok {
			n, _ := bundleInt(value)
			if n < 1 || n > 65535 {
				return nil, fmt.Errorf("porta non valida per %s", key)
			}
		}
	}
	for _, key := range []string{
		"delete_enabled", "delete_guard_classify", "integrity_audit_enabled",
		"desktop_notifications", "notify_sync_completion", "animate_sync_icon", "ssh_multiplexing",
		"ssh_host_key_pinned", "ssh_jump_key_pinned", "pause_schedule_enabled",
	} {
		if value, ok := clean[key]; ok {
			if _, ok := value.(bool); !ok {
				return nil, fmt.Errorf("valore non valido per %s", key)
			}
		}
	}
	for _, key := range []string{"exclude_patterns", "selective_sync_excludes", "mirrors", "pause_schedule"} {
		if value, ok := clean[key]; ok {
			if _, ok := value.([]any); !ok {
				return nil, fmt.Errorf("elenco non valido per %s", key)
			}
		}
	}
	if value, ok := clean["device_labels"]; ok {
		if _, ok := value.(map[string]any); !ok {
			return nil, fmt.Errorf("mappa non valida per device_labels")
		}
	}
	if root, _ := clean["local_root"].(string); root != "" {
		cleanRoot := filepath.Clean(root)
		if cleanRoot == "." || cleanRoot == string(os.PathSeparator) {
			return nil, fmt.Errorf("cartella locale non valida: %s", root)
		}
	}
	if mode, _ := clean["sync_mode"].(string); mode != "" {
		switch mode {
		case "bidirectional", "pull_only", "push_only", "archive":
		default:
			return nil, fmt.Errorf("modalita' sync non valida: %s", mode)
		}
	}
	if policy, _ := clean["conflict_policy"].(string); policy != "" && policy != "newest" && policy != "manual" {
		return nil, fmt.Errorf("politica conflitti non valida: %s", policy)
	}
	if backend, _ := clean["transfer_backend"].(string); backend != "" && backend != "chunks" && backend != "rsync" {
		return nil, fmt.Errorf("backend transfer non valido: %s", backend)
	}
	if mode, _ := clean["mode"].(string); mode != "" && mode != "normal" && mode != "ghost" {
		return nil, fmt.Errorf("modalita' client non valida: %s", mode)
	}
	return clean, nil
}

func bundleInt(value any) (int, error) {
	switch number := value.(type) {
	case json.Number:
		n, err := strconv.Atoi(string(number))
		return n, err
	case float64:
		if number != float64(int(number)) {
			return 0, fmt.Errorf("numero intero richiesto")
		}
		return int(number), nil
	case int:
		return number, nil
	default:
		return 0, fmt.Errorf("numero intero richiesto")
	}
}

// ImportConfig validates the bundle, keeps a timestamped backup of the current
// client.json and atomically replaces the configuration. It returns the backup
// path, or an empty string when there was no previous file.
func ImportConfig(cfg *Config, data []byte) (string, error) {
	if cfg == nil || cfg.Path == "" {
		return "", fmt.Errorf("percorso configurazione non disponibile")
	}
	values, err := ReadConfigBundle(data)
	if err != nil {
		return "", err
	}
	if root, _ := values["local_root"].(string); root != "" {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return "", fmt.Errorf("creazione cartella locale %s: %w", root, err)
		}
	}
	backup := ""
	if current, err := os.ReadFile(cfg.Path); err == nil {
		stamp := strings.Replace(time.Now().UTC().Format("20060102-150405.000000"), ".", "-", 1)
		backup = cfg.Path + ".pre-import-" + stamp
		if err := writeConfigBackup(backup, current); err != nil {
			return "", fmt.Errorf("backup configurazione non riuscito: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("lettura configurazione corrente: %w", err)
	}
	if err := cfg.ReplaceAll(values); err != nil {
		return backup, err
	}
	return backup, nil
}

func writeConfigBackup(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

// ConfigBackupPath returns the directory containing import backups for the UI.
func ConfigBackupPath(cfg *Config) string {
	if cfg == nil || cfg.Path == "" {
		return ""
	}
	return filepath.Dir(cfg.Path)
}
