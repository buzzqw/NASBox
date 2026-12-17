//go:build !windows

package mirror

import (
	"os"
	"syscall"
)

// sameDevice reports whether two existing paths live on the same filesystem,
// so hardlinks between them are possible.
func sameDevice(a, b string) bool {
	infoA, err := os.Stat(a)
	if err != nil {
		return false
	}
	infoB, err := os.Stat(b)
	if err != nil {
		return false
	}
	statA, okA := infoA.Sys().(*syscall.Stat_t)
	statB, okB := infoB.Sys().(*syscall.Stat_t)
	if !okA || !okB {
		return false
	}
	return statA.Dev == statB.Dev
}
