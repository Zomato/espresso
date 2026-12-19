package certmanager

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// writeEncryptedPKCS8Key generates an RSA key and encrypts it with openssl,
// returning the original key and the PEM encoded encrypted key.
func writeEncryptedPKCS8Key(t *testing.T, password string) (*rsa.PrivateKey, []byte) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("failed to marshal key: %v", err)
	}

	dir := t.TempDir()
	plainPath := filepath.Join(dir, "plain.pem")
	encPath := filepath.Join(dir, "enc.pem")
	if err := os.WriteFile(plainPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatalf("failed to write key: %v", err)
	}

	cmd := exec.Command("openssl", "pkcs8", "-topk8", "-v2", "aes-256-cbc",
		"-in", plainPath, "-out", encPath, "-passout", "pass:"+password)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to encrypt key with openssl: %v, %s", err, out)
	}

	encrypted, err := os.ReadFile(encPath)
	if err != nil {
		t.Fatalf("failed to read encrypted key: %v", err)
	}
	return key, encrypted
}

func TestLoadPrivateKeyEncryptedPKCS8(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}

	key, encrypted := writeEncryptedPKCS8Key(t, "correct horse")

	signer, err := loadPrivateKey(encrypted, "correct horse")
	if err != nil {
		t.Fatalf("expected encrypted key to load, got error: %v", err)
	}
	got, ok := signer.(*rsa.PrivateKey)
	if !ok {
		t.Fatalf("expected *rsa.PrivateKey, got %T", signer)
	}
	if !got.Equal(key) {
		t.Fatal("decrypted key does not match the original key")
	}

	if _, err := loadPrivateKey(encrypted, "wrong password"); err == nil {
		t.Fatal("expected an error for a wrong password")
	}
}

// The key password must not be passed to openssl as a command-line argument,
// since the arguments of a running process are visible to all local users.
func TestParseEncryptedPKCS8PrivateKeyKeepsPasswordOffCommandLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake openssl")
	}

	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "openssl"), []byte(script), 0700); err != nil {
		t.Fatalf("failed to write fake openssl: %v", err)
	}
	t.Setenv("PATH", dir)

	const password = "s3cr3t-key-password"
	if _, err := parseEncryptedPKCS8PrivateKey([]byte("not a key"), []byte(password)); err == nil {
		t.Fatal("expected an error from the failing fake openssl")
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("fake openssl was not run: %v", err)
	}
	if strings.Contains(string(args), password) {
		t.Fatalf("password was passed on the openssl command line: %q", args)
	}
}
