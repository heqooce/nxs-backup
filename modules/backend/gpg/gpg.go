package gpg

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var environmentName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

var fullFingerprint = regexp.MustCompile(`^([A-F0-9]{40}|[A-F0-9]{64})$`)

type Encryptor struct {
	binary        string
	publicKey     string
	fingerprint   string
	passphraseEnv string
	passphrase    string
}

func New(publicKey, fingerprint string) (*Encryptor, error) {
	fingerprint = strings.ToUpper(strings.TrimSpace(fingerprint))
	if !fullFingerprint.MatchString(fingerprint) {
		return nil, fmt.Errorf("GPG requires a full recipient fingerprint")
	}
	if publicKey == "" {
		return nil, fmt.Errorf("GPG public key file is required")
	}
	keyPath, err := filepath.Abs(publicKey)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read GPG public key file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("GPG public key file must be a regular file")
	}
	binary, err := exec.LookPath("gpg")
	if err != nil {
		return nil, fmt.Errorf("find GPG executable: %w", err)
	}
	return &Encryptor{binary: binary, publicKey: keyPath, fingerprint: fingerprint}, nil
}

// NewSymmetric configures a passphrase supplied by the process environment.
func NewSymmetric(passphraseEnv string) (*Encryptor, error) {
	if !environmentName.MatchString(passphraseEnv) {
		return nil, fmt.Errorf("invalid GPG passphrase environment variable name")
	}
	if _, err := readPassphrase(passphraseEnv); err != nil {
		return nil, err
	}
	binary, err := exec.LookPath("gpg")
	if err != nil {
		return nil, fmt.Errorf("find GPG executable: %w", err)
	}
	return &Encryptor{binary: binary, passphraseEnv: passphraseEnv}, nil
}

// NewSymmetricPassphrase configures a passphrase supplied directly by the job.
func NewSymmetricPassphrase(passphrase string) (*Encryptor, error) {
	if !validPassphrase(passphrase) {
		return nil, fmt.Errorf("GPG passphrase must be non-empty and contain no line breaks or NUL bytes")
	}
	binary, err := exec.LookPath("gpg")
	if err != nil {
		return nil, fmt.Errorf("find GPG executable: %w", err)
	}
	return &Encryptor{binary: binary, passphrase: passphrase}, nil
}

func validPassphrase(passphrase string) bool {
	return passphrase != "" && !strings.ContainsAny(passphrase, "\r\n\x00")
}

func readPassphrase(name string) (string, error) {
	passphrase := os.Getenv(name)
	if !validPassphrase(passphrase) {
		return "", fmt.Errorf("GPG environment variable %q must contain a non-empty single-line passphrase", name)
	}
	return passphrase, nil
}

// Encrypt creates dst in a private directory supplied by the caller.
func (e *Encryptor) Encrypt(src, dst string) error {
	home, err := os.MkdirTemp("", "nxs-gpg-keyring-")
	if err != nil {
		return fmt.Errorf("create GPG keyring: %w", err)
	}
	defer os.RemoveAll(home)

	if e.passphraseEnv != "" || e.passphrase != "" {
		if err := e.run(home, "--pinentry-mode", "loopback", "--passphrase-fd", "0", "--no-symkey-cache",
			"--compress-algo", "none", "--output", dst, "--symmetric", "--", src); err != nil {
			return fmt.Errorf("encrypt prepared backup symmetrically: %w", err)
		}
	} else {
		if err := e.run(home, "--no-autostart", "--import", "--", e.publicKey); err != nil {
			return fmt.Errorf("import GPG public key: %w", err)
		}
		if err := e.run(home, "--no-autostart", "--trust-model", "always", "--compress-algo", "none",
			"--recipient", e.fingerprint, "--output", dst, "--encrypt", "--", src); err != nil {
			return fmt.Errorf("encrypt prepared backup: %w", err)
		}
	}
	if err := os.Chmod(dst, 0600); err != nil {
		return fmt.Errorf("set encrypted backup permissions: %w", err)
	}
	return nil
}

func (e *Encryptor) run(home string, args ...string) error {
	flags := []string{"--no-options", "--homedir", home, "--batch", "--no-tty", "--no-auto-key-locate"}
	cmd := exec.Command(e.binary, append(flags, args...)...)
	passphrase := e.passphrase
	if e.passphraseEnv != "" {
		var err error
		passphrase, err = readPassphrase(e.passphraseEnv)
		if err != nil {
			return err
		}
		inherited := cmd.Environ()
		cmd.Env = make([]string, 0, len(inherited))
		for _, entry := range inherited {
			if !strings.HasPrefix(entry, e.passphraseEnv+"=") {
				cmd.Env = append(cmd.Env, entry)
			}
		}
	}
	if passphrase != "" {
		cmd.Stdin = strings.NewReader(passphrase + "\n")
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
