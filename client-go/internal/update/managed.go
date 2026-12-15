package update

import (
	"errors"
	"os"
	"path/filepath"

	"nasbox-go/internal/osx"
)

// repositoryMarker is the file that identifies the root of a NASBox tree
// (local folder or NAS share). Anything below it is synchronized.
const repositoryMarker = ".nasbox-root"

// ErrUnmanagedBinary means the running executable lives inside a synchronized
// NASBox tree (typically a binary started straight from the update channel).
// Such a binary must never self-update: its state and lock files would be
// created inside the synced folder and propagated to every PC.
var ErrUnmanagedBinary = errors.New(
	"questo binario si trova dentro una cartella NASBox sincronizzata: " +
		"installalo in ~/.local/bin/nasbox-go per abilitare gli aggiornamenti automatici")

// ErrPackageManaged means the executable sits in a directory this user cannot
// write, typically /usr/bin from the old .deb: the updater cannot replace it,
// and the update state/lock files cannot be created next to it.
var ErrPackageManaged = errors.New(
	"binario in una cartella non scrivibile (es. /usr/bin del vecchio .deb): " +
		"non puo' aggiornarsi da solo. Reinstallalo in ~/.local/bin con install.sh " +
		"dall'archivio nasbox-go-<versione>-linux-amd64.tar.gz della release")

// dirWritable is replaced in tests so they do not depend on file permissions
// (a test running as root can write anywhere).
var dirWritable = osx.Writable

// InsideSyncedTree reports whether path is below a directory that contains
// the NASBox repository marker.
func InsideSyncedTree(path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		resolved = path
	}
	dir := filepath.Dir(filepath.Clean(resolved))
	for {
		if info, err := os.Lstat(filepath.Join(dir, repositoryMarker)); err == nil && !info.IsDir() {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// managed is the single gate used by every entry point that reads or writes
// the update state next to the binary. Startup recovery treats both errors as
// "nothing to do"; Apply reports them.
func managed(binaryPath string) error {
	if InsideSyncedTree(binaryPath) {
		return ErrUnmanagedBinary
	}
	resolved, err := filepath.EvalSymlinks(binaryPath)
	if err != nil {
		resolved = binaryPath
	}
	if !dirWritable(filepath.Dir(filepath.Clean(resolved))) {
		return ErrPackageManaged
	}
	return nil
}
