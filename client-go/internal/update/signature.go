package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"nasbox-go/internal/config"
)

// The update manifest is authenticated with a detached Ed25519 signature:
// manifest-go.json.sig contains the base64 signature over the exact bytes of
// manifest-go.json. The private key never lives on the NAS *share*: it sits in
// /volume1/Varie/nasbox-signing/ (outside /volume1/NASBox) next to the small
// signer binary, because the NAS is the one machine that is always on. Only
// these public keys are embedded in the client.
//
// The key used up to 1.31.0 (6fd3d5b1…) was lost together with its private
// half, so 1.31.1 introduced the current one. Clients older than 1.31.1 cannot
// verify a manifest signed with it and need one manual install; from then on
// the NAS signs every release. Keep this a list: the next rotation can accept
// both halves for a transition instead of stranding every client again.
var updatePublicKeysHex = []string{
	"0c87d0c0d00140639d0e699989c4425fffa8a6660df5ef6d50d58950a77d8ba7",
}

var updatePublicKeys = mustUpdatePublicKeys(updatePublicKeysHex)

func mustUpdatePublicKeys(values []string) []ed25519.PublicKey {
	keys := make([]ed25519.PublicKey, 0, len(values))
	for _, value := range values {
		keys = append(keys, mustUpdatePublicKey(value))
	}
	return keys
}

func mustUpdatePublicKey(value string) ed25519.PublicKey {
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		panic("chiave pubblica update non valida")
	}
	return ed25519.PublicKey(raw)
}

// ManifestSignaturePath is the detached signature next to the manifest.
func ManifestSignaturePath(cfg *config.Config) string {
	return strings.TrimSuffix(remoteDir(cfg), "/") + "/manifest-go.json.sig"
}

func decodeManifestSignature(raw []byte) ([]byte, error) {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil, errors.New("firma update assente")
	}
	signature, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, fmt.Errorf("firma update non valida: %w", err)
	}
	if len(signature) != ed25519.SignatureSize {
		return nil, fmt.Errorf("firma update di dimensione errata: %d", len(signature))
	}
	return signature, nil
}

func verifyManifestSignature(manifest, encoded []byte) error {
	signature, err := decodeManifestSignature(encoded)
	if err != nil {
		return err
	}
	for _, key := range updatePublicKeys {
		if ed25519.Verify(key, manifest, signature) {
			return nil
		}
	}
	return errors.New("firma del manifest update non valida")
}
