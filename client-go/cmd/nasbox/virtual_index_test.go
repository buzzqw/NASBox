package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"nasbox-go/internal/classify"
)

func testManifest() map[string]classify.RemoteState {
	return map[string]classify.RemoteState{
		"Documenti/è un\ttab.txt": {Kind: "FILE", Digest: "aa", Size: 3, MTimeNS: 1700000000123456789, Causal: "pc:1"},
		"vecchio.txt":             {Kind: "TOMBSTONE", Causal: "pc:2"},
	}
}

func TestVirtualIndexRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "virtual-index.json.gz")
	index := newVirtualIndex(path, "repo-1")
	index.Update(testManifest(), 42)
	if err := index.Flush(); err != nil {
		t.Fatal(err)
	}
	manifest, revision, err := loadVirtualIndex(path, "repo-1")
	if err != nil {
		t.Fatal(err)
	}
	if revision != 42 || !reflect.DeepEqual(manifest, testManifest()) {
		t.Fatalf("indice diverso: rev=%d %+v", revision, manifest)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("permessi indice: %v %v", info, err)
	}
}

func TestVirtualIndexRejectsOtherRepositoryAndCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "virtual-index.json.gz")
	index := newVirtualIndex(path, "repo-1")
	index.Update(testManifest(), 42)
	if err := index.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadVirtualIndex(path, "repo-2"); err == nil {
		t.Fatal("indice di un altro repository accettato")
	}
	if _, _, err := loadVirtualIndex(path, ""); err == nil {
		t.Fatal("PC mai associato: nessun indice utilizzabile")
	}
	if err := os.WriteFile(path, []byte("rotto"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadVirtualIndex(path, "repo-1"); err == nil {
		t.Fatal("indice corrotto accettato")
	}
}

func TestVirtualIndexUpdateWritesAtMostOncePerInterval(t *testing.T) {
	path := filepath.Join(t.TempDir(), "virtual-index.json.gz")
	index := newVirtualIndex(path, "repo-1")
	index.Update(testManifest(), 1)
	index.Update(testManifest(), 2)
	if _, revision, err := loadVirtualIndex(path, "repo-1"); err != nil || revision != 1 {
		t.Fatalf("la seconda scrittura va rimandata: rev=%d err=%v", revision, err)
	}
	index.lastSave = time.Now().Add(-virtualIndexSaveInterval)
	index.Update(testManifest(), 3)
	if _, revision, err := loadVirtualIndex(path, "repo-1"); err != nil || revision != 3 {
		t.Fatalf("intervallo passato: rev=%d err=%v", revision, err)
	}
}

func TestInitialVirtualManifestFallsBackToSavedIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "virtual-index.json.gz")
	down := errors.New("rete assente")
	offline := func() (map[string]classify.RemoteState, int, error) { return nil, 0, down }
	if _, _, _, err := initialVirtualManifest(offline, path, "repo-1"); !errors.Is(err, down) {
		t.Fatalf("senza indice va riportato l'errore del NAS: %v", err)
	}
	index := newVirtualIndex(path, "repo-1")
	index.Update(testManifest(), 42)
	manifest, revision, fromCache, err := initialVirtualManifest(offline, path, "repo-1")
	if err != nil || !fromCache || revision != 42 || len(manifest) != 2 {
		t.Fatalf("fallback: n=%d rev=%d cache=%v err=%v", len(manifest), revision, fromCache, err)
	}
	online := func() (map[string]classify.RemoteState, int, error) { return testManifest(), 50, nil }
	_, revision, fromCache, err = initialVirtualManifest(online, path, "repo-1")
	if err != nil || fromCache || revision != 50 {
		t.Fatalf("con il NAS raggiungibile vale il NAS: rev=%d cache=%v err=%v", revision, fromCache, err)
	}
}
