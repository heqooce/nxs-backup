package gpg

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryptAndDecrypt(t *testing.T) {
	binary, err := exec.LookPath("gpg")
	if err != nil {
		t.Skip("gpg executable is unavailable")
	}
	home := t.TempDir()
	run := func(args ...string) []byte {
		t.Helper()
		flags := []string{"--no-options", "--homedir", home, "--batch", "--no-tty",
			"--pinentry-mode", "loopback", "--passphrase", ""}
		var stderr bytes.Buffer
		cmd := exec.Command(binary, append(flags, args...)...)
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("gpg %s: %v\n%s", args[0], err, stderr.String())
		}
		return out
	}

	identity := "Synthetic Backup <backup@example.invalid>"
	run("--quick-generate-key", identity, "rsa2048", "cert", "1d")
	var fingerprint string
	for _, line := range strings.Split(string(run("--with-colons", "--list-keys", identity)), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) > 9 && fields[0] == "fpr" {
			fingerprint = fields[9]
			break
		}
	}
	if fingerprint == "" {
		t.Fatal("synthetic recipient fingerprint is missing")
	}
	run("--quick-add-key", fingerprint, "rsa2048", "encr", "1d")

	dir := t.TempDir()
	publicKey := filepath.Join(dir, "recipient.asc")
	run("--armor", "--output", publicKey, "--export", fingerprint)

	source := filepath.Join(dir, "synthetic.sql.gz")
	payload := []byte("synthetic backup artifact\n")
	if err := os.WriteFile(source, payload, 0600); err != nil {
		t.Fatal(err)
	}
	encryptor, err := New(publicKey, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	output := source + ".gpg"
	if err := encryptor.Encrypt(source, output); err != nil {
		t.Fatal(err)
	}
	if decrypted := run("--decrypt", output); !bytes.Equal(decrypted, payload) {
		t.Fatal("decrypted artifact differs from the original backup")
	}

	unknown, err := New(publicKey, strings.Repeat("0", 40))
	if err != nil {
		t.Fatal(err)
	}
	if err := unknown.Encrypt(source, filepath.Join(dir, "unknown.gpg")); err == nil {
		t.Fatal("encryption succeeded for an unknown recipient")
	}
}

func TestSymmetricEncryptAndDecrypt(t *testing.T) {
	binary, err := exec.LookPath("gpg")
	if err != nil {
		t.Skip("gpg executable is unavailable")
	}
	const env = "NXS_SYNTHETIC_GPG_PASSPHRASE"
	t.Setenv(env, "")
	if _, err := NewSymmetric(env); err == nil {
		t.Fatal("empty passphrase was accepted")
	}
	const passphrase = "synthetic test passphrase with spaces"
	t.Setenv(env, passphrase)
	if _, err := NewSymmetricPassphrase(""); err == nil {
		t.Fatal("empty configured passphrase was accepted")
	}
	sources := []struct {
		name   string
		create func() (*Encryptor, error)
	}{
		{"environment", func() (*Encryptor, error) { return NewSymmetric(env) }},
		{"configuration", func() (*Encryptor, error) { return NewSymmetricPassphrase(passphrase) }},
	}
	for _, sourceConfig := range sources {
		t.Run(sourceConfig.name, func(t *testing.T) {
			encryptor, err := sourceConfig.create()
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			source := filepath.Join(dir, "synthetic.tar.gz")
			output := source + ".gpg"
			payload := []byte("synthetic symmetric backup\n")
			if err := os.WriteFile(source, payload, 0600); err != nil {
				t.Fatal(err)
			}
			if err := encryptor.Encrypt(source, output); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd := exec.Command(binary, "--no-options", "--homedir", t.TempDir(), "--batch",
				"--pinentry-mode", "loopback", "--no-symkey-cache", "--passphrase-fd", "0", "--decrypt", output)
			cmd.Stdin = strings.NewReader(passphrase + "\n")
			cmd.Stderr = &stderr
			decrypted, err := cmd.Output()
			if err != nil {
				t.Fatalf("decrypt: %v\n%s", err, stderr.String())
			}
			if !bytes.Equal(decrypted, payload) {
				t.Fatal("decrypted artifact differs from the original backup")
			}
		})
	}
}
