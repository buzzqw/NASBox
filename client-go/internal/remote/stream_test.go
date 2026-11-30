package remote

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"nasbox-go/internal/config"
)

// The updater streams the client artifact through StreamRemoteFile: the old
// path read it whole with a 30 s ssh timeout, which killed the transfer of a
// 31 MB binary on a slow link ("ssh: signal: killed").
func TestStreamRemoteFileCopiesEverything(t *testing.T) {
	old := runDownloadCommand
	t.Cleanup(func() { runDownloadCommand = old })
	var called string
	runDownloadCommand = func(ctx context.Context, destination io.Writer, name string, args ...string) ([]byte, error) {
		called = name + " " + strings.Join(args, " ")
		_, err := destination.Write([]byte("binario"))
		return nil, err
	}
	var destination strings.Builder
	client := New(config.New(""))
	if err := client.StreamRemoteFile("/volume1/NASBox/.nasbox-client-update-go/nasbox-go-1.31.3", &destination); err != nil {
		t.Fatal(err)
	}
	if destination.String() != "binario" {
		t.Fatalf("contenuto = %q", destination.String())
	}
	if !strings.Contains(called, "cat ") || !strings.Contains(called, "nasbox-go-1.31.3") {
		t.Fatalf("comando inatteso: %q", called)
	}
}

func TestStreamRemoteFileReportsRemoteError(t *testing.T) {
	old := runDownloadCommand
	t.Cleanup(func() { runDownloadCommand = old })
	runDownloadCommand = func(ctx context.Context, destination io.Writer, name string, args ...string) ([]byte, error) {
		return []byte("cat: no such file\n"), errors.New("exit status 1")
	}
	client := New(config.New(""))
	err := client.StreamRemoteFile("/tmp/manca", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("errore = %v", err)
	}
}
