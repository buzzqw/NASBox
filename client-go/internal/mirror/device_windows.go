//go:build windows

package mirror

// sameDevice is not implemented on Windows: the virtual-folder mode is
// Linux-only, so the hardlink path of the mirror is never selected there.
func sameDevice(a, b string) bool { return false }
