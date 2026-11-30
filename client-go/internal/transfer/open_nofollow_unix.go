//go:build !windows

package transfer

import (
	"os"
	"syscall"
)

// openFileNoFollow refuses a symlink at the final path component. Intermediate
// components are validated by paths.SafeDestination before this helper is used.
func openFileNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag|syscall.O_NOFOLLOW, perm)
}
