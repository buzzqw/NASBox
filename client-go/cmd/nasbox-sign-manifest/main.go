// Command nasbox-sign-manifest signs the Go client update manifest with the
// offline Ed25519 release key.
//
// It exists because the NAS is the one machine that is always on and it has no
// Go toolchain: this binary is cross-compiled for the NAS (linux/arm64) and
// kept next to the private key, outside the synced share. The Python script
// tools/sign_update_manifest.py does the same job where `cryptography` is
// installed; this one has no dependencies at all.
//
// Usage:
//
//	nasbox-sign-manifest -generate /volume1/Varie/nasbox-signing
//	nasbox-sign-manifest -key .../ed25519-private.pem -manifest .../manifest-go.json
package main

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	keyPath := flag.String("key", "", "chiave privata Ed25519 (PEM)")
	manifestPath := flag.String("manifest", "", "manifest-go.json da firmare")
	outputPath := flag.String("output", "", "file della firma (default: <manifest>.sig)")
	generateDir := flag.String("generate", "", "crea una nuova coppia di chiavi in questa cartella")
	publicOnly := flag.Bool("print-key", false, "stampa la chiave pubblica in esadecimale e termina")
	flag.Parse()

	if *generateDir != "" {
		if err := generate(*generateDir); err != nil {
			fail(err)
		}
		return
	}
	if *keyPath == "" {
		usage()
	}
	privateKey, err := loadKey(*keyPath)
	if err != nil {
		fail(err)
	}
	public := privateKey.Public().(ed25519.PublicKey)
	if *publicOnly {
		fmt.Println("public key :", hex.EncodeToString(public))
		return
	}
	if *manifestPath == "" {
		usage()
	}
	raw, err := os.ReadFile(*manifestPath)
	if err != nil {
		fail(err)
	}
	output := *outputPath
	if output == "" {
		output = *manifestPath + ".sig"
	}
	signed, err := privateKey.Sign(rand.Reader, raw, crypto.Hash(0))
	if err != nil {
		fail(err)
	}
	signature := base64.StdEncoding.EncodeToString(signed) + "\n"
	// Atomic publish: a torn .sig (crash/power loss mid-write) would make
	// every client reject the channel until the next signing.
	if err := writeFileAtomic(output, []byte(signature), 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("public key : %s\n", hex.EncodeToString(public))
	fmt.Printf("firmato    : %s -> %s\n", *manifestPath, output)
}

// generate writes a fresh Ed25519 key pair. The private half is created with
// mode 0600 and is never printed: only the public hex goes to stdout, which is
// what the client embeds.
func generate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	keyPath := filepath.Join(dir, "ed25519-private.pem")
	if _, err := os.Stat(keyPath); err == nil {
		return fmt.Errorf("%s esiste gia: non sovrascrivo una chiave privata", keyPath)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return err
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(keyPath, block, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		return err
	}
	fmt.Println("private key:", keyPath)
	fmt.Println("public key :", hex.EncodeToString(publicKey))
	return nil
}

// writeFileAtomic writes content to a temp file in the same directory,
// fsyncs it and renames it over target, so readers only ever see the old
// complete file or the new complete file.
func writeFileAtomic(target string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, target)
}

func loadKey(path string) (ed25519.PrivateKey, error) {
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
		fmt.Fprintf(os.Stderr, "attenzione: %s e' leggibile da gruppo/altri (mode %04o); consigliato 0600\n", path, info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("chiave PEM non valida: %s", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	privateKey, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("la chiave non e' Ed25519")
	}
	return privateKey, nil
}

func usage() {
	fmt.Fprintln(os.Stderr, "uso: nasbox-sign-manifest -key <pem> -manifest <json> [-output <file>]")
	fmt.Fprintln(os.Stderr, "     nasbox-sign-manifest -generate <cartella>")
	os.Exit(2)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "errore:", err)
	os.Exit(1)
}
