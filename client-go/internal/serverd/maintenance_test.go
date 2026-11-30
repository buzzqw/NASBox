package serverd

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrashVersionTimeUsesSuffixInsteadOfOriginalMTime(t *testing.T) {
	now := time.Now().UTC()
	stamp := strings.Replace(now.Format("2006-01-02--15-04-05.000000"), ".", "-", 1) + "Z"
	path := filepath.Join("doc", "file.txt-"+stamp)
	old := now.Add(-90 * 24 * time.Hour)
	got := trashVersionTime(path, old)
	if got.Before(now.Add(-time.Second)) || got.After(now.Add(time.Second)) {
		t.Fatalf("timestamp storico non ricavato dal suffix: %v", got)
	}
	if fallback := trashVersionTime(filepath.Join("doc", "legacy.bin"), old); !fallback.Equal(old) {
		t.Fatalf("fallback mtime cambiato: %v", fallback)
	}
}
