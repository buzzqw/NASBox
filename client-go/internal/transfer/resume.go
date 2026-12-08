package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"nasbox-go/internal/filelock"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nasbox-go/internal/remote"
)

type downloadResume struct {
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	MTimeNS   int64  `json:"mtime_ns"`
	Completed int    `json:"completed"`
	Bytes     int64  `json:"bytes"`
}

func loadDownloadResume(path string, info remote.FileChunks) (downloadResume, bool) {
	file, err := openFileNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return downloadResume{}, false
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return downloadResume{}, false
	}
	var state downloadResume
	if err := json.Unmarshal(data, &state); err != nil {
		return downloadResume{}, false
	}
	if state.Digest != info.Digest || state.Size != info.Size || state.MTimeNS != info.MTimeNS ||
		state.Completed < 0 || state.Completed > len(info.Chunks) || state.Bytes < 0 || state.Bytes > info.Size {
		return downloadResume{}, false
	}
	return state, true
}

func saveDownloadResume(path string, state downloadResume) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".nasbox-resume-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func removeDownloadResume(temporary, resume string) {
	_ = os.Remove(temporary)
	_ = os.Remove(resume)
	_ = os.Remove(resume + ".tmp")
}

func localFileMatches(path string, info remote.FileChunks) (bool, error) {
	stat, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !stat.Mode().IsRegular() || stat.Mode()&os.ModeSymlink != 0 || stat.Size() != info.Size {
		return false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	digest, err := hashReader(file)
	if err != nil {
		return false, err
	}
	return digest == info.Digest, nil
}

func hashReader(file *os.File) (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func downloadLockDir() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "sync-daemon", "download-locks"), nil
}

func acquireDownloadLock(ctx context.Context, local string) (*os.File, error) {
	dir, err := downloadLockDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(local))
	file, err := os.OpenFile(filepath.Join(dir, hex.EncodeToString(sum[:])+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := filelock.Lock(file, true, true)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, filelock.ErrLocked) {
			file.Close()
			return nil, err
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			file.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func releaseDownloadLock(file *os.File) {
	if file == nil {
		return
	}
	filelock.Unlock(file)
	_ = file.Close()
}

// PruneStaleDownloadLocks removes download lock files older than maxAge that
// nobody holds. A crashed or killed download left an empty lock behind for
// every path it ever touched; the lock itself is advisory, so an unlocked file
// is safe to delete. Locks still held by another process are left alone.
func PruneStaleDownloadLocks(maxAge time.Duration) (int, error) {
	dir, err := downloadLockDir()
	if err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lock") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		file, err := os.OpenFile(path, os.O_RDWR, 0o600)
		if err != nil {
			continue
		}
		if err := filelock.Lock(file, true, true); err != nil {
			_ = file.Close()
			continue
		}
		filelock.Unlock(file)
		_ = file.Close()
		if err := os.Remove(path); err == nil {
			removed++
		}
	}
	return removed, nil
}
