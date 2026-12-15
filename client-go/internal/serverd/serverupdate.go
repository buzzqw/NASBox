package serverd

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var serverBinaryPattern = regexp.MustCompile(`^nasbox-server-(\d+\.\d+\.\d+)$`)

func compareVersion(left, right string) int {
	parse := func(value string) []int {
		parts := []int{}
		for _, field := range strings.Split(value, ".") {
			n, _ := strconv.Atoi(field)
			parts = append(parts, n)
		}
		return parts
	}
	a, b := parse(left), parse(right)
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}

func cmdServerUpdateCheck(ctx *Context) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Dir(binary))
	if err != nil {
		return err
	}
	best := ""
	for _, entry := range entries {
		match := serverBinaryPattern.FindStringSubmatch(entry.Name())
		if match == nil || compareVersion(match[1], version) <= 0 {
			continue
		}
		if best == "" || compareVersion(best, match[1]) < 0 {
			best = match[1]
		}
	}
	if best == "" {
		fmt.Println("Nessun aggiornamento server disponibile.")
		return nil
	}
	fmt.Printf("Aggiornamento server disponibile: %s\n", best)
	return nil
}

func cmdServerUpdateInstall(ctx *Context, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("uso: --server-update-install <versione>")
	}
	wanted := args[0]
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	if !serverBinaryPattern.MatchString("nasbox-server-" + wanted) {
		return fmt.Errorf("versione server non valida: %s", wanted)
	}
	source := filepath.Join(filepath.Dir(binary), "nasbox-server-"+wanted)
	info, err := os.Stat(source)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("binario server versionato non trovato: %s", source)
	}
	if err := verifyBinarySidecar(source); err != nil {
		return err
	}
	previousVersion := version
	if err := copyFile(binary+".prev", binary, 0o755); err != nil {
		return err
	}
	if err := copyFile(binary+".new", source, 0o755); err != nil {
		return err
	}
	if err := os.Rename(binary+".new", binary); err != nil {
		return err
	}
	if err := os.WriteFile(binary+".version", []byte(wanted+"\n"), 0o644); err != nil {
		_ = rollbackServerUpdate(ctx, binary, previousVersion)
		return err
	}
	if err := cmdRestart(ctx); err != nil {
		if rollbackErr := rollbackServerUpdate(ctx, binary, previousVersion); rollbackErr != nil {
			return fmt.Errorf("aggiornamento fallito (%v) e rollback fallito: %w", err, rollbackErr)
		}
		return fmt.Errorf("aggiornamento fallito, versione precedente ripristinata: %w", err)
	}
	if err := verifyRunningServerVersion(ctx, binary, wanted); err != nil {
		if rollbackErr := rollbackServerUpdate(ctx, binary, previousVersion); rollbackErr != nil {
			return fmt.Errorf("verifica aggiornamento fallita (%v) e rollback fallito: %w", err, rollbackErr)
		}
		return fmt.Errorf("verifica aggiornamento fallita, versione precedente ripristinata: %w", err)
	}
	fmt.Printf("server aggiornato a %s\n", wanted)
	pruneOldServerBackups(binary)
	return nil
}

// verifyBinarySidecar checks the versioned server binary against its
// detached SHA-256 sidecar (<binary>.sha256). The check is fail-closed: a
// missing or malformed sidecar refuses the install instead of trusting
// whatever binary happens to sit next to the daemon. The sidecar may be a
// bare digest or sha256sum output ("<digest>  <name>"); only the digest
// field is used. Note this is integrity against accidents and stray files,
// not authenticity: full Ed25519 signing of server binaries is the longer
// term goal (the client channel already requires it).
func verifyBinarySidecar(source string) error {
	sidecar, err := os.ReadFile(source + ".sha256")
	if err != nil {
		return fmt.Errorf("sidecar sha256 mancante per %s: installazione rifiutata (fail-closed): %w", filepath.Base(source), err)
	}
	want, err := parseSHA256Sidecar(sidecar)
	if err != nil {
		return fmt.Errorf("sidecar sha256 non valido per %s: %w", filepath.Base(source), err)
	}
	digest, err := sha256File(source)
	if err != nil {
		return err
	}
	if digest != want {
		return fmt.Errorf("sha256 del binario server non corrisponde al sidecar")
	}
	return nil
}

// parseSHA256Sidecar extracts and validates the digest from a sidecar's
// contents: the first whitespace-separated field must be 64 hex chars.
func parseSHA256Sidecar(content []byte) (string, error) {
	fields := strings.Fields(string(content))
	if len(fields) == 0 {
		return "", fmt.Errorf("sidecar vuoto")
	}
	digest := strings.ToLower(fields[0])
	raw, err := hex.DecodeString(digest)
	if err != nil || len(raw) != 32 {
		return "", fmt.Errorf("digest non valido: %q", fields[0])
	}
	return digest, nil
}

// keepServerBackups is how many versioned copies (nasbox-server.prev-*) stay
// on the volume after an update. The plain ".prev" used for the immediate
// rollback is not touched: only the older, manually named copies are pruned.
const keepServerBackups = 2

func pruneOldServerBackups(binary string) {
	matches, err := filepath.Glob(binary + ".prev-*")
	if err != nil || len(matches) <= keepServerBackups {
		return
	}
	type backup struct {
		path string
		mod  time.Time
	}
	list := make([]backup, 0, len(matches))
	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		list = append(list, backup{path: path, mod: info.ModTime()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mod.After(list[j].mod) })
	for _, old := range list[min(keepServerBackups, len(list)):] {
		_ = os.Remove(old.path)
	}
}

func verifyRunningServerVersion(ctx *Context, binary, wanted string) error {
	command := exec.Command(binary, "-c", ctx.Options.ConfigPath, "--print-config")
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("print-config dopo aggiornamento: %w", err)
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(output), "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[key] = value
		}
	}
	if values["VERSION"] != wanted || !strings.EqualFold(values["RUNNING"], "true") {
		return fmt.Errorf("versione eseguita inattesa: VERSION=%s RUNNING=%s", values["VERSION"], values["RUNNING"])
	}
	return nil
}

func rollbackServerUpdate(ctx *Context, binary, previousVersion string) error {
	if err := copyFile(binary+".rollback", binary+".prev", 0o755); err != nil {
		return err
	}
	if err := os.Rename(binary+".rollback", binary); err != nil {
		return err
	}
	if previousVersion != "" {
		if err := os.WriteFile(binary+".version", []byte(previousVersion+"\n"), 0o644); err != nil {
			return err
		}
	}
	return cmdRestart(ctx)
}

func copyFile(target, source string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
