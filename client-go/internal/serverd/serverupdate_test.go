package serverd

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyFileSetsExecutableModeOnExistingBackup(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(source, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(target, source, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("backup non eseguibile: %v", info.Mode())
	}
}

func writeServerBinaryWithSidecar(t *testing.T, sidecar string) string {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "nasbox-server-9.9.9")
	content := []byte("fake server binary")
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	if sidecar == "bare" {
		sidecar = digest + "\n"
	} else if sidecar == "sha256sum" {
		sidecar = digest + "  nasbox-server-9.9.9\n"
	}
	if err := os.WriteFile(source, content, 0o755); err != nil {
		t.Fatal(err)
	}
	if sidecar != "" {
		if err := os.WriteFile(source+".sha256", []byte(sidecar), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return source
}

func TestVerifyBinarySidecar(t *testing.T) {
	for _, format := range []string{"bare", "sha256sum"} {
		source := writeServerBinaryWithSidecar(t, format)
		if err := verifyBinarySidecar(source); err != nil {
			t.Fatalf("%s sidecar: %v", format, err)
		}
	}
}

func TestVerifyBinarySidecarMissingFailsClosed(t *testing.T) {
	source := writeServerBinaryWithSidecar(t, "")
	err := verifyBinarySidecar(source)
	if err == nil || !strings.Contains(err.Error(), "fail-closed") {
		t.Fatalf("missing sidecar must refuse the install, got: %v", err)
	}
}

func TestVerifyBinarySidecarMismatch(t *testing.T) {
	source := writeServerBinaryWithSidecar(t, strings.Repeat("0", 64)+"\n")
	if err := verifyBinarySidecar(source); err == nil {
		t.Fatal("mismatched digest must be rejected")
	}
}

func TestParseSHA256SidecarRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "  \n", "xyz\n", "abc123\n", strings.Repeat("g", 64)} {
		if _, err := parseSHA256Sidecar([]byte(bad)); err == nil {
			t.Fatalf("parseSHA256Sidecar(%q) must fail", bad)
		}
	}
}
