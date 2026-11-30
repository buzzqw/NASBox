package serverd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestValidateShareRootFailsClosedWhenMissing(t *testing.T) {
	ctx, share := newTestContext(t)
	if err := os.RemoveAll(share); err != nil {
		t.Fatal(err)
	}
	if err := ctx.validateShareRoot(); err == nil {
		t.Fatal("missing ShareRoot accepted")
	}
	var out bytes.Buffer
	if err := ctx.fileStates("FILE_STATES_V1", []string{"file.txt"}, &out); err == nil {
		t.Fatal("fileStates accepted a missing ShareRoot")
	}
	if err := verifyPublishPath(share, "file.txt"); err == nil {
		t.Fatal("publish accepted a missing ShareRoot")
	}
}

func TestValidateShareRootRequiresRepositoryMarker(t *testing.T) {
	ctx, share := newTestContext(t)
	if err := os.Remove(filepath.Join(share, ".nasbox-root")); err != nil {
		t.Fatal(err)
	}
	if err := ctx.validateShareRoot(); err == nil {
		t.Fatal("missing repository marker accepted")
	}
}
