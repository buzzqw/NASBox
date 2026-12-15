package engine

import (
	"testing"

	"nasbox-go/internal/config"
)

// A big download stages ".<name>.nasbox-chunks" + ".resume" inside the
// destination folder. A scan that runs while the transfer is in flight must
// treat them as the client's own files: uploading them was refused by the NAS
// and the failure came back as a retry that never cleared.
func TestChunkTransferTemporariesAreInternal(t *testing.T) {
	cfg := config.New("")
	cfg.Set("local_root", t.TempDir(), false)

	internal := []string{
		"nasbox-update-1.31.1/.nasbox-go-1.31.1.nasbox-chunks",
		"nasbox-update-1.31.1/.nasbox-go-1.31.1.nasbox-chunks.resume",
		"Foto/2026/.IMG_2044.jpg.nasbox-restore",
		".nasbox-write-probe",
		"Documenti/.preventivo.docx.nasbox-chunks",
		"Documenti/.preventivo.docx.nasbox-ghost-1796034000000000000",
		"Musica/.nasbox-resume-1234567890",
	}
	for _, path := range internal {
		if !excluded(cfg, path) {
			t.Errorf("%q deve essere interno al client, non sincronizzato", path)
		}
	}

	userContent := []string{
		"nasbox-update-1.31.1/nasbox-go-1.31.1",
		"Documenti/relazione.nasbox-chunks", // senza il punto iniziale: file utente
		"Documenti/nasbox-chunks.txt",
		"Documenti/.preventivo.docx",
	}
	for _, path := range userContent {
		if excluded(cfg, path) {
			t.Errorf("%q e' contenuto utente e deve sincronizzare", path)
		}
	}
}
