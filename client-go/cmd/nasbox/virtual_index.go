package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"nasbox-go/internal/classify"
)

// virtualIndexSaveInterval bounds how often a busy NAS makes us rewrite the
// index. A slightly old index is fine: the revision is saved with it and the
// missing delta is replayed as soon as the NAS answers.
const virtualIndexSaveInterval = 5 * time.Minute

// virtualIndex keeps the last known NAS manifest on disk, so the virtual
// folder can be mounted without the NAS: the files already on this PC stay
// readable and the others are listed as online-only.
type virtualIndex struct {
	path       string
	repository string

	mu       sync.Mutex
	manifest map[string]classify.RemoteState
	revision int
	dirty    bool
	lastSave time.Time
}

type virtualIndexFile struct {
	Repository string                          `json:"repository"`
	Revision   int                             `json:"revision"`
	Manifest   map[string]classify.RemoteState `json:"manifest"`
}

func newVirtualIndex(path, repository string) *virtualIndex {
	return &virtualIndex{path: path, repository: repository}
}

// Update records a new manifest and saves it unless one was just written.
// The map must not be modified afterwards.
func (v *virtualIndex) Update(manifest map[string]classify.RemoteState, revision int) {
	v.mu.Lock()
	v.manifest, v.revision, v.dirty = manifest, revision, true
	due := time.Since(v.lastSave) >= virtualIndexSaveInterval
	v.mu.Unlock()
	if !due {
		return
	}
	if err := v.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "virtualfs: indice locale non salvato: %v\n", err)
	}
}

// Flush writes the pending manifest, if any.
func (v *virtualIndex) Flush() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.dirty || v.repository == "" {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(v.path), ".virtual-index-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	writer, err := gzip.NewWriterLevel(tmp, gzip.BestSpeed)
	if err != nil {
		return err
	}
	content := virtualIndexFile{Repository: v.repository, Revision: v.revision, Manifest: v.manifest}
	if err := json.NewEncoder(writer).Encode(content); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), v.path); err != nil {
		return err
	}
	v.dirty, v.lastSave = false, time.Now()
	return nil
}

func loadVirtualIndex(path, repository string) (map[string]classify.RemoteState, int, error) {
	if repository == "" {
		return nil, 0, fmt.Errorf("PC non ancora associato a un repository")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		return nil, 0, err
	}
	var content virtualIndexFile
	if err := json.NewDecoder(reader).Decode(&content); err != nil {
		return nil, 0, err
	}
	if content.Repository != repository {
		return nil, 0, fmt.Errorf("indice locale di un altro repository")
	}
	return content.Manifest, content.Revision, nil
}

// initialVirtualManifest asks the NAS first and falls back to the saved index.
// Without a usable index the NAS error is returned, as before.
func initialVirtualManifest(online func() (map[string]classify.RemoteState, int, error), path, repository string) (manifest map[string]classify.RemoteState, revision int, fromCache bool, err error) {
	manifest, revision, err = online()
	if err == nil {
		return manifest, revision, false, nil
	}
	cached, cachedRevision, cacheErr := loadVirtualIndex(path, repository)
	if cacheErr != nil {
		return nil, 0, false, err
	}
	fmt.Fprintf(os.Stderr, "NAS non raggiungibile, uso l'indice locale (revisione %d): %v\n", cachedRevision, err)
	return cached, cachedRevision, true, nil
}
