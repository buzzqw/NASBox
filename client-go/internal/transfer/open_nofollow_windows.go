//go:build windows

package transfer

import (
	"fmt"
	"os"
)

// Windows has no portable O_NOFOLLOW. Refuse an existing symlink before open;
// callers also use exclusive creation for newly allocated temporary files.
func openFileNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("rifiutato symlink: %s", path)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return os.OpenFile(path, flag, perm)
}
