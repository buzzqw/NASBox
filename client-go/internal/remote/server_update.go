package remote

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

// Server self-update, as in the Python client: a new server is published on
// the NAS as sync-daemon-server-<version>.sh next to the active script; the
// client copies it over the active one, restarts the daemon and verifies the
// running version.

var (
	serverUpdateName = regexp.MustCompile(`^sync-daemon-server-(\d+\.\d+\.\d+)\.sh$`)
	goUpdateLine     = regexp.MustCompile(`Aggiornamento server disponibile: (\d+\.\d+\.\d+)`)
)

// ServerUpdate is a versioned server script found beside the active one.
type ServerUpdate struct {
	Path    string
	Version string
	Native  bool // demone Go: usa --server-update-check/install
}

// FindServerUpdate returns the newest versioned script strictly newer than
// current, or nil when there is none.
func (c *Client) FindServerUpdate(current string) (*ServerUpdate, error) {
	active := c.script()
	if active == "" {
		return nil, fmt.Errorf("script server non configurato")
	}
	dir := path.Dir(active)
	listing := fmt.Sprintf(`for candidate in %s/sync-daemon-server-*.sh; do [ -f "$candidate" ] && printf '%%s\n' "$candidate"; done; true`,
		shellQuote(dir))
	output, err := c.Run([]string{"sh", "-c", listing}, nil, 20*time.Second)
	if err != nil {
		return nil, err
	}
	return newestServerUpdate(string(output), dir, current), nil
}

// FindAnyServerUpdate supports both the legacy bash daemon and the current Go
// daemon. The Go binary exposes native update verbs and publishes versioned
// nasbox-server-X.Y.Z artifacts next to itself.
func (c *Client) FindAnyServerUpdate(current string) (*ServerUpdate, error) {
	if update, err := c.FindServerUpdate(current); err != nil {
		return nil, err
	} else if update != nil {
		return update, nil
	}
	output, err := c.Run([]string{c.script(), "--server-update-check"}, nil, 30*time.Second)
	if err != nil {
		// The legacy bash daemon has no native update verbs. Keep its existing
		// behavior instead of turning a supported "no update" into an SSH error.
		if strings.Contains(path.Base(c.script()), "sync-daemon-server") {
			return nil, nil
		}
		return nil, err
	}
	return parseGoServerUpdate(string(output), current), nil
}

func parseGoServerUpdate(output, current string) *ServerUpdate {
	match := goUpdateLine.FindStringSubmatch(output)
	if match == nil || !versionLess(current, match[1]) {
		return nil
	}
	return &ServerUpdate{Version: match[1], Native: true}
}

func newestServerUpdate(listing, dir, current string) *ServerUpdate {
	var best *ServerUpdate
	for _, line := range strings.Split(listing, "\n") {
		candidate := strings.TrimSpace(line)
		if candidate == "" || path.Dir(candidate) != dir {
			continue
		}
		match := serverUpdateName.FindStringSubmatch(path.Base(candidate))
		if match == nil || !versionLess(current, match[1]) {
			continue
		}
		if best == nil || versionLess(best.Version, match[1]) {
			best = &ServerUpdate{Path: candidate, Version: match[1]}
		}
	}
	return best
}

// InstallServerUpdate replaces the active script with update, restarts the
// daemon and checks that the expected version is running. The previous
// script is kept as <script>.prev for a manual rollback. Like the Go daemon
// path, the versioned script must carry a detached SHA-256 sidecar
// (<script>.sha256) and the install refuses to proceed without a match
// (fail-closed).
func (c *Client) InstallServerUpdate(update ServerUpdate) error {
	if update.Native {
		return c.installGoServerUpdate(update.Version)
	}
	active := c.script()
	match := serverUpdateName.FindStringSubmatch(path.Base(update.Path))
	if active == "" || path.Dir(update.Path) != path.Dir(active) || match == nil || match[1] != update.Version {
		return fmt.Errorf("percorso dello script server versionato non valido")
	}
	quotedActive, quotedSource := shellQuote(active), shellQuote(update.Path)
	quotedSidecar := shellQuote(update.Path + ".sha256")
	install := fmt.Sprintf(
		"test -f %[1]s && test \"$(sha256sum %[2]s | cut -d' ' -f1)\" = \"$(cut -d' ' -f1 < %[1]s)\" && "+
			"cp -f %[3]s %[3]s.prev && cp -f %[2]s %[3]s.new && chmod +x %[3]s.new && mv -f %[3]s.new %[3]s && %[3]s --restart >/dev/null && %[3]s --print-config",
		quotedSidecar, quotedSource, quotedActive)
	output, err := c.Run([]string{"sh", "-c", install}, nil, 2*time.Minute)
	if err != nil {
		return err
	}
	values := parseKeyValues(string(output))
	if values["VERSION"] != update.Version || strings.ToLower(values["RUNNING"]) != "true" {
		return fmt.Errorf("verifica server fallita: VERSION=%s RUNNING=%s", values["VERSION"], values["RUNNING"])
	}
	return nil
}

func (c *Client) installGoServerUpdate(version string) error {
	if _, err := c.Run([]string{c.script(), "--server-update-install", version}, nil, 2*time.Minute); err != nil {
		return err
	}
	values, err := c.PrintConfig()
	if err != nil {
		return err
	}
	if values["VERSION"] != version || strings.ToLower(values["RUNNING"]) != "true" {
		return fmt.Errorf("verifica server fallita: VERSION=%s RUNNING=%s", values["VERSION"], values["RUNNING"])
	}
	return nil
}

func parseKeyValues(output string) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[key] = value
		}
	}
	return values
}
