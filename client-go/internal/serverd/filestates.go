package serverd

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var digest64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

type manifestEntry struct {
	Digest  string
	Size    string
	MTimeNS string
	Causal  string
	Epoch   string
}

func (c *Context) rawManifest() map[string]manifestEntry {
	entries := map[string]manifestEntry{}
	lines, _ := readLines(c.paths().Manifest)
	for _, line := range lines {
		if line == "NASBOX_MANIFEST_V1" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 6 {
			continue
		}
		entries[f[0]] = manifestEntry{
			Digest: f[1], Size: f[2], MTimeNS: f[3], Epoch: f[5],
			Causal: fieldOr(f, 6, ""),
		}
	}
	return entries
}

func pathHasSymlinkAncestor(root, relative string) bool {
	current := root
	for _, component := range strings.Split(relative, "/") {
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// cmdFileStates implements --file-states-current (the read-only variant the
// client uses). --file-states also compacts the journal and is not part of
// milestone 0.
func (c *Context) cmdFileStates(current bool) error {
	if !current {
		return fmt.Errorf("--file-states (con compattazione) non ancora implementato")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxNULFieldsBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxNULFieldsBytes {
		return exitCode(1)
	}
	fields := strings.Split(string(data), "\x00")
	if len(fields) < 2 {
		return exitCode(1)
	}
	protocol := fields[0]
	if protocol != "FILE_STATES_V1" && protocol != "FILE_STATES_V2" {
		return exitCode(1)
	}
	count, err := strconv.Atoi(fields[1])
	if err != nil || count < 0 || count > 100000 || len(fields) < count+2 {
		return exitCode(1)
	}
	return c.fileStates(protocol, fields[2:count+2], os.Stdout)
}

// symlinkChecker memoises the directories already proven free of symlinks.
// A batch of paths in the same folder used to Lstat each ancestor again, once
// per path: O(paths × depth) syscalls on the client hot path.
type symlinkChecker struct {
	root    string
	checked map[string]bool
}

func (s *symlinkChecker) hasAncestor(relative string) bool {
	parts := strings.Split(relative, "/")
	if len(parts) < 2 {
		return false
	}
	current := s.root
	for _, part := range parts[:len(parts)-1] {
		if part == "" || part == "." || part == ".." {
			return true
		}
		current = filepath.Join(current, part)
		if safe, known := s.checked[current]; known {
			if !safe {
				return true
			}
			continue
		}
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				// Nothing below this point exists yet: the client is asking
				// about a file inside a folder it is about to create (a plain
				// upload into a new directory did this). A missing ancestor is
				// not a symlink risk, and the final Lstat already reports the
				// path as ABSENT. Treating it as unsafe aborted the whole batch
				// with exit 1 and the client said "stato NAS non leggibile".
				s.checked[current] = true
				continue
			}
			s.checked[current] = false
			return true
		}
		safe := info.Mode()&os.ModeSymlink == 0
		s.checked[current] = safe
		if !safe {
			return true
		}
	}
	return false
}

type fileStateResult struct {
	path, kind, digest, size, mtime, causal string
}

func hashFileForStates(path string, buffer []byte) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, err = io.CopyBuffer(hash, file, buffer)
	file.Close()
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (c *Context) fileStates(protocol string, want []string, out io.Writer) error {
	if err := c.validateShareRoot(); err != nil {
		return err
	}
	count := len(want)
	manifest, err := c.lookupManifestMany(want)
	if err != nil {
		return err
	}
	results := make([]fileStateResult, count)
	checker := &symlinkChecker{root: c.ShareRoot, checked: make(map[string]bool)}
	type hashJob struct {
		index int
		full  string
	}
	pending := []hashJob{}
	for index, path := range want {
		if !validRelative(path) || checker.hasAncestor(path) {
			return exitCode(1)
		}
		full := filepath.Join(c.ShareRoot, path)
		entry, known := manifest[path]
		info, statErr := os.Lstat(full) // final component is stat'd exactly once
		if statErr != nil {
			if !os.IsNotExist(statErr) {
				return statErr
			}
			if !known {
				results[index] = fileStateResult{path: path, kind: "ABSENT", size: "0", mtime: "0"}
				continue
			}
			epoch, _ := strconv.ParseInt(entry.Epoch, 10, 64)
			results[index] = fileStateResult{
				path: path, kind: "TOMBSTONE", size: "0",
				mtime: strconv.FormatInt(epoch*1_000_000_000, 10), causal: entry.Causal,
			}
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			results[index] = fileStateResult{path: path, kind: "OTHER", size: "0", mtime: "0"}
			continue
		}
		size := strconv.FormatInt(info.Size(), 10)
		mtime := strconv.FormatInt(info.ModTime().UnixNano(), 10)
		if known && digest64.MatchString(entry.Digest) && entry.Size == size && entry.MTimeNS == mtime {
			results[index] = fileStateResult{
				path: path, kind: "FILE", digest: entry.Digest, size: size, mtime: mtime, causal: entry.Causal,
			}
		} else {
			results[index] = fileStateResult{path: path, kind: "FILE", size: size, mtime: mtime}
			pending = append(pending, hashJob{index: index, full: full})
		}
	}
	if len(pending) > 0 {
		// FILE_STATES_PARALLELISM was already configured but only the audit
		// used it. Hashing changed files is now a bounded worker pool.
		workers := int(parseConfigInt(c.Config["FILE_STATES_PARALLELISM"], 4))
		if workers < 1 {
			workers = 1
		}
		if workers > len(pending) {
			workers = len(pending)
		}
		jobs := make(chan int)
		var wg sync.WaitGroup
		var hashErr error
		var errMu sync.Mutex
		for worker := 0; worker < workers; worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				buffer := make([]byte, 256*1024)
				for job := range jobs {
					digest, err := hashFileForStates(pending[job].full, buffer)
					if err != nil {
						errMu.Lock()
						if hashErr == nil {
							hashErr = err
						}
						errMu.Unlock()
						continue
					}
					results[pending[job].index].digest = digest
				}
			}()
		}
		for index := range pending {
			jobs <- index
		}
		close(jobs)
		wg.Wait()
		if hashErr != nil {
			return exitCode(1)
		}
	}
	writer := bufio.NewWriter(out)
	defer writer.Flush()
	fmt.Fprintf(writer, "%s\x00%d\x00", protocol, count)
	for _, entry := range results {
		fmt.Fprintf(writer, "%s\x00%s\x00%s\x00%s\x00%s\x00", entry.path, entry.kind, entry.digest, entry.size, entry.mtime)
		if protocol == "FILE_STATES_V2" {
			fmt.Fprintf(writer, "%s\x00", entry.causal)
		}
	}
	return nil
}
