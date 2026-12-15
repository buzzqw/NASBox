//go:build !linux

package virtualfs

import "fmt"

// Mount is unsupported off Linux in phase 1 (go-fuse binding is Linux-only
// here by design; the index/cache core stays portable).
func (f *FS) Mount(mountpoint string) (MountHandle, error) {
	return nil, fmt.Errorf("mount virtuale non supportato su questo sistema operativo")
}
