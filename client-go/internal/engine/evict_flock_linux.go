//go:build linux

package engine

import (
	"errors"
	"os"
	"syscall"
)

// lockBackingForEvict takes an exclusive non-blocking advisory flock on the
// backing file. An open handle served by the mount holds a shared lock, so
// LOCK_EX fails with EWOULDBLOCK and eviction skips the file. The returned
// file must stay open (releasing the lock) until the backing path has been
// removed or the candidate abandoned. Filesystems without flock support are
// ignored: eviction still proceeds.
func lockBackingForEvict(path string) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, errBackingBusy
		}
		return nil, nil
	}
	return file, nil
}
