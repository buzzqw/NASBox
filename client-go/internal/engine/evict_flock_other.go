//go:build !linux

package engine

import "os"

// lockBackingForEvict has no portable flock equivalent; eviction proceeds
// without the open-handle guard on non-Linux systems.
func lockBackingForEvict(path string) (*os.File, error) {
	return nil, nil
}
